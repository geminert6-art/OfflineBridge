// Command offlinebridge starts the local desktop app. The LAN listener never
// serves its UI; only the local launcher can obtain fresh one-use UI links.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"offlinebridge/internal/app"
)

type options struct {
	stateDir, inbox, name, listen, readyFile             string
	noOpen, noDiscovery, readyJSON, version, parentLease bool
}
type readyInfo struct {
	URL         string `json:"url"`
	PeerAddress string `json:"peerAddress"`
	DeviceID    string `json:"deviceId"`
	PID         int    `json:"pid"`
	Version     string `json:"version"`
	Reopened    bool   `json:"reopened"`
}

func parse(args []string, errOut io.Writer) (options, error) {
	var o options
	f := flag.NewFlagSet("offlinebridge", flag.ContinueOnError)
	f.SetOutput(errOut)
	f.Usage = func() {
		fmt.Fprint(errOut, "OfflineBridge: private file transfers between your own devices on a LAN.\n\nRunning this command again reopens the existing instance. No account or service is required.\n")
		f.PrintDefaults()
	}
	f.StringVar(&o.stateDir, "state-dir", "", "Private folder for this device's identity, trusted peers and transfer state")
	f.StringVar(&o.inbox, "inbox", "", "Initial receive folder (default: Downloads/OfflineBridge Inbox)")
	f.StringVar(&o.name, "name", "", "Initial visible device name (default: this computer's name)")
	f.StringVar(&o.listen, "listen", "", "LAN listen address, e.g. 127.0.0.1:0 for local tests (default: an available port)")
	f.BoolVar(&o.noOpen, "no-open", false, "Run without opening a browser window")
	f.BoolVar(&o.noDiscovery, "disable-discovery", false, "Disable multicast discovery; invitations and manual connections remain available")
	f.StringVar(&o.readyFile, "ready-file", "", "Test only: atomically create a NEW private JSON file with a sensitive one-use UI launch URL")
	f.BoolVar(&o.readyJSON, "ready-json", false, "Test only: print JSON (contains a sensitive one-use UI launch URL) to stdout")
	f.BoolVar(&o.version, "version", false, "Print OfflineBridge version and exit")
	if runtime.GOOS == "darwin" {
		f.BoolVar(&o.parentLease, "parent-lease", false, "Native app only: stop this helper when its parent closes stdin")
	}
	if err := f.Parse(args); err != nil {
		return o, err
	}
	if len(f.Args()) != 0 {
		return o, errors.New("unexpected argument; use --help to see supported options")
	}
	if o.parentLease && (!o.noOpen || !o.readyJSON) {
		return o, errors.New("parent lease requires --no-open and --ready-json")
	}
	return o, nil
}
func run(ctx context.Context, o options, out io.Writer, opener func(string) error) error {
	if o.version {
		fmt.Fprintln(out, "OfflineBridge "+app.Version)
		return nil
	}
	if o.stateDir == "" || o.inbox == "" {
		s, i, err := defaults()
		if err != nil {
			return err
		}
		if o.stateDir == "" {
			o.stateDir = s
		}
		if o.inbox == "" {
			o.inbox = i
		}
	}
	var err error
	o.stateDir, err = absoluteLaunchDirectory(o.stateDir)
	if err != nil {
		return err
	}
	o.inbox, err = absoluteLaunchDirectory(o.inbox)
	if err != nil {
		return err
	}
	// A custom state path is never a grant to serve or modify other users' files.
	if err = preparePrivateDir(o.stateDir); err != nil {
		return fmt.Errorf("private state folder: %w", err)
	}
	// Validate the requested output early, before starting network listeners.
	if o.readyFile != "" {
		if err = checkReadyTarget(o.readyFile); err != nil {
			return err
		}
	}
	// Never act on a PID or unverified URL from a stale file. Reopen only after
	// the recorded TLS certificate authenticates the current loopback listener.
	if existing, e := reopen(ctx, o.stateDir); e == nil {
		return publishReady(existing, o, out, opener)
	}
	if err = checkInbox(o.stateDir, o.inbox); err != nil {
		return err
	}
	if err = dedicatedState(o.stateDir); err != nil {
		return err
	}
	a, err := app.Start(app.Config{StateDir: o.stateDir, ReceiveRoot: o.inbox, Name: o.name, ListenAddr: o.listen, DisableDiscovery: o.noDiscovery, Platform: runtime.GOOS})
	if err != nil {
		// A simultaneous first launch may hold the state lock but not yet have
		// published its control listener. Use a *bounded* retry, never steal a lock.
		if errors.Is(err, os.ErrExist) || strings.Contains(err.Error(), "already open") || strings.Contains(err.Error(), "cannot be locked") {
			until := time.Now().Add(2200 * time.Millisecond)
			for time.Now().Before(until) && ctx.Err() == nil {
				if existing, e := reopen(ctx, o.stateDir); e == nil {
					return publishReady(existing, o, out, opener)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
			}
			return errors.New("this device's state is already open, but its current window could not be reopened. Close the existing OfflineBridge app and try again")
		}
		return fmt.Errorf("start OfflineBridge: %w", err)
	}
	defer a.Close()
	newReady := func() readyInfo {
		return readyInfo{URL: a.URL(), PeerAddress: a.PeerAddress(), DeviceID: a.LocalDevice().ID, PID: os.Getpid(), Version: app.Version}
	}
	control, err := startControl(o.stateDir, newReady)
	if err != nil {
		return fmt.Errorf("start secure desktop launcher: %w", err)
	}
	defer control.close()
	trayQuit := make(chan struct{})
	var trayOnce sync.Once
	if !o.noOpen && runtime.GOOS == "windows" {
		stopTray := startTray(func() error { return opener(a.URL()) }, a.DesktopActiveTransfers, func() { trayOnce.Do(func() { close(trayQuit) }) })
		defer stopTray()
	}
	if err = publishReady(newReady(), o, out, opener); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
	case <-a.Done():
	case <-trayQuit:
	}
	return nil
}
func publishReady(ready readyInfo, o options, out io.Writer, opener func(string) error) error {
	if !validUIURL(ready.URL) {
		return errors.New("desktop UI supplied an invalid launch address")
	}
	if o.readyFile != "" {
		if err := writeReady(o.readyFile, ready); err != nil {
			return err
		}
	}
	if o.readyJSON {
		if err := json.NewEncoder(out).Encode(ready); err != nil {
			return errors.New("could not write test readiness record")
		}
	}
	if !o.noOpen {
		// Do not log a URL, request, token, or raw browser command.
		if err := opener(ready.URL); err != nil {
			return errors.New("could not open a local browser window. Install or select a default browser and reopen OfflineBridge")
		}
	}
	return nil
}
func main() {
	o, err := parse(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		showError(err, false)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if o.parentLease {
		// A pipe, not a PID: GUI crashes cannot orphan a networking service or
		// accidentally signal a successor. No commands are accepted on stdin.
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	}
	if err = run(ctx, o, os.Stdout, openUI); err != nil {
		showError(err, !o.noOpen && !o.readyJSON && o.readyFile == "")
		os.Exit(1)
	}
}
