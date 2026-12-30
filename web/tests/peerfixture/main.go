// Command peerfixture runs the actual application under an isolated loopback-only
// test identity. It is an integration-test harness, never a production launcher.
// Use two processes and two separate browser contexts to model two devices.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"offlinebridge/internal/app"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: peerfixture TEMP_ROOT DEVICE_NAME")
		os.Exit(2)
	}
	root, err := filepath.Abs(os.Args[1])
	if err != nil {
		panic(err)
	}
	// Refuse accidental reuse of an existing non-empty directory as a test profile.
	if err = os.MkdirAll(root, 0700); err != nil {
		panic(err)
	}
	state := filepath.Join(root, "profile")
	if _, err = os.Stat(state); !os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, "fixture requires unused disposable directory")
		os.Exit(2)
	}
	inbox := filepath.Join(root, "inbox")
	a, err := app.Start(app.Config{StateDir: state, Name: os.Args[2], ReceiveRoot: inbox, Platform: "linux", ListenAddr: "127.0.0.1:0", DisableDiscovery: true})
	if err != nil {
		panic(err)
	}
	defer a.Close()
	// The one-time bootstrap URL is used only in memory by the test controller.
	if err = json.NewEncoder(os.Stdout).Encode(map[string]string{"url": a.URL(), "inbox": inbox}); err != nil {
		panic(err)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}
