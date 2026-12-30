package app

import (
	"context"
	"io"
	"time"
)

// sendPacer is scoped to one outbound job. It never accumulates "credits"
// while an offer waits for approval or a device is offline. A configured
// limit is per transfer (not a shared global network cap).
type sendPacer struct {
	rateKiB int
	next    time.Time
}

func (p *sendPacer) wait(ctx context.Context, n int, rateKiB int) error {
	if rateKiB <= 0 || n <= 0 {
		p.next = time.Time{}
		p.rateKiB = rateKiB
		return ctx.Err()
	}
	now := time.Now()
	if p.rateKiB != rateKiB || p.next.Before(now) {
		p.next = now
	}
	p.rateKiB = rateKiB
	d := time.Duration(int64(n) * int64(time.Second) / (int64(rateKiB) * 1024))
	p.next = p.next.Add(d)
	return sleepContext(ctx, time.Until(p.next))
}

type pacedReader struct {
	ctx  context.Context
	r    io.Reader
	rate int
	p    *sendPacer
}

func (r *pacedReader) Read(buf []byte) (int, error) {
	// At most ~125 ms of bytes per pacing step on a capped stream.
	step := r.rate * 1024 / 8
	if step > 32<<10 {
		step = 32 << 10
	}
	if step < 1 {
		step = 1
	}
	if len(buf) > step {
		buf = buf[:step]
	}
	n, err := r.r.Read(buf)
	if n > 0 {
		if e := r.p.wait(r.ctx, n, r.rate); e != nil {
			return 0, e
		}
	}
	return n, err
}
func sleepContext(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Verification time, distinct from network body timeout. Hashing a large
// accepted file may legitimately exceed 30s on phone storage.
func finishBudget(size int64) time.Duration {
	if size < 0 {
		size = 0
	}
	d := 15*time.Second + time.Second*time.Duration(size/(8<<20))
	if d < 45*time.Second {
		d = 45 * time.Second
	}
	if d > 2*time.Hour {
		d = 2 * time.Hour
	}
	return d
}
