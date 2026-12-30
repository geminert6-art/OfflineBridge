//go:build !windows

package main

// Portable command and headless tests have explicit signal and UI Quit paths.
// No desktop-session daemon is installed or spawned.
func startTray(open func() error, active func() int, quit func()) func() { return func() {} }
