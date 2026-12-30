package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type budgetHTTPResult struct {
	status int
	text   string
	err    error
}

func budgetGET(c *http.Client, url string) <-chan budgetHTTPResult {
	done := make(chan budgetHTTPResult, 1)
	go func() {
		r, e := c.Get(url)
		if e != nil {
			done <- budgetHTTPResult{err: e}
			return
		}
		defer r.Body.Close()
		body, e := io.ReadAll(r.Body)
		done <- budgetHTTPResult{status: r.StatusCode, text: string(body), err: e}
	}()
	return done
}

func budgetReceive(t *testing.T, c <-chan budgetHTTPResult) budgetHTTPResult {
	t.Helper()
	select {
	case r := <-c:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("local TLS request did not finish")
		return budgetHTTPResult{}
	}
}
func budgetWait(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("local TLS handler did not start or finish")
	}
}

// Clone the test TLS client, retaining the trusted test certificate. Keep
// control-client transport state independent from scoped work.
func budgetClient(s *httptest.Server, header time.Duration) *http.Client {
	c := *s.Client()
	c.Transport = s.Client().Transport.(*http.Transport).Clone()
	c.Transport.(*http.Transport).ResponseHeaderTimeout = header
	c.Timeout = 3 * time.Second
	return &c
}

func TestSyncWorkBudgetSlowHeaders(t *testing.T) {
	// Millisecond stand-in for the production two-minute work budget and
	// the generic thirty-second peer header deadline. No huge files/sleeps.
	const short = 100 * time.Millisecond
	b := syncWorkBudget{work: 2 * time.Second, responseGrace: 200 * time.Millisecond, clientGrace: 500 * time.Millisecond}
	type admission struct {
		release chan struct{}
		done    chan struct{}
	}
	entered := make(chan admission, 2)
	waitAdmission := func(result <-chan budgetHTTPResult) admission {
		t.Helper()
		select {
		case a := <-entered:
			return a
		case r := <-result:
			t.Fatalf("TLS handler failed before admission: %+v", r)
		case <-time.After(5 * time.Second):
			t.Fatal("TLS admission did not arrive")
		}
		return admission{}
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, finish := beginSyncWork(r.Context(), w, b)
		defer finish()
		a := admission{make(chan struct{}), make(chan struct{})}
		defer close(a.done)
		entered <- a
		select {
		case <-a.release:
			if ctx.Err() == nil {
				writeJSON(w, 200, map[string]string{"grantId": "authorized-test-grant"})
			}
		case <-ctx.Done():
		}
	}))
	// Model the original server-wide write deadline too; the authorized
	// route may extend only this response's write deadline.
	s.Config.WriteTimeout = short
	s.StartTLS()
	defer s.Close()

	control := budgetClient(s, short)
	defer control.CloseIdleConnections()
	original := budgetGET(control, s.URL)
	first := waitAdmission(original)
	r := budgetReceive(t, original)
	if r.err == nil {
		t.Fatal("short generic header deadline unexpectedly passed blocked request")
	}
	budgetWait(t, first.done)

	// The expensive client keeps TLS verification and the bounded total
	// wait, but now the request's valid header can arrive after the
	// generic short timer and original server write deadline.
	extended := configureSyncWorkClient(budgetClient(s, short), b)
	defer extended.CloseIdleConnections()
	if control.Transport.(*http.Transport).ResponseHeaderTimeout != short {
		t.Fatal("generic client was modified")
	}
	if extended.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify {
		t.Fatal("TLS verification unexpectedly disabled")
	}
	legitimate := budgetGET(extended, s.URL)
	second := waitAdmission(legitimate)
	timer := time.NewTimer(2 * short)
	defer timer.Stop()
	select {
	case r := <-legitimate:
		t.Fatalf("valid work timed out before release: %+v", r)
	case <-timer.C:
	}
	close(second.release)
	r = budgetReceive(t, legitimate)
	if r.err != nil || r.status != 200 || !strings.Contains(r.text, "authorized-test-grant") {
		t.Fatalf("valid slow request: %+v", r)
	}
	budgetWait(t, second.done)
}

func TestSyncWorkBudgetDeadlineReturnsTypedLimit(t *testing.T) {
	b := syncWorkBudget{work: 75 * time.Millisecond, responseGrace: 300 * time.Millisecond, clientGrace: 500 * time.Millisecond}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, finish := beginSyncWork(r.Context(), w, b)
		defer finish()
		<-ctx.Done()
		fail(w, 409, syncWorkFailure(ctx, ctx.Err()))
	}))
	s.Config.WriteTimeout = 50 * time.Millisecond
	s.StartTLS()
	defer s.Close()
	c := configureSyncWorkClient(budgetClient(s, 30*time.Millisecond), b)
	defer c.CloseIdleConnections()
	r := budgetReceive(t, budgetGET(c, s.URL))
	if r.err != nil || r.status != 409 || !strings.Contains(r.text, syncWorkTimeoutMessage) {
		t.Fatalf("work deadline should return explicit bounded time limit: %+v", r)
	}
	if !errors.Is(errSyncWorkTimeout, context.DeadlineExceeded) {
		t.Fatal("deadline sentinel lost cancellation cause")
	}
}

func TestSyncWorkBudgetGrantAndPeerWithdrawal(t *testing.T) {
	for _, name := range []string{"folder", "peer"} {
		t.Run(name, func(t *testing.T) {
			a := &App{}
			b := syncWorkBudget{work: 2 * time.Second, responseGrace: 300 * time.Millisecond, clientGrace: 500 * time.Millisecond}
			entered := make(chan struct{})
			observed := make(chan error, 1)
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				parent, endPeer, ok := a.beginPeerRequest("test-peer", w, r)
				if !ok {
					fail(w, 403, errors.New("peer closing"))
					return
				}
				defer endPeer()
				grant, endGrant, ok := a.beginProfileRequest("test-grant", false, w, r.WithContext(parent))
				if !ok {
					fail(w, 403, errors.New("grant closing"))
					return
				}
				defer endGrant()
				ctx, finish := beginSyncWork(grant, w, b)
				defer finish()
				close(entered)
				<-ctx.Done()
				observed <- ctx.Err()
				fail(w, 409, syncWorkFailure(ctx, ctx.Err()))
			}))
			defer s.Close()
			c := configureSyncWorkClient(budgetClient(s, 40*time.Millisecond), b)
			defer c.CloseIdleConnections()
			result := budgetGET(c, s.URL)
			budgetWait(t, entered)
			var finish func()
			if name == "peer" {
				finish = a.beginRevoke("test-peer")
			} else {
				finish = a.beginProfileClose("test-grant", false)
			}
			defer finish()
			select {
			case e := <-observed:
				if !errors.Is(e, context.Canceled) {
					t.Fatalf("withdrawal lost cancellation cause: %v", e)
				}
			case <-time.After(time.Second):
				t.Fatal("withdrawal did not promptly cancel scoped long operation")
			}
			r := budgetReceive(t, result)
			if r.err == nil && r.status == 200 {
				t.Fatalf("revoked operation confirmed successful: %+v", r)
			}
		})
	}
}
