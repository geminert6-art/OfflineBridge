//go:build !darwin || ios

package main

// The platform directory-name check covers the existing desktop targets.
func nativeInboxCheck(_, _ string, _ bool) error { return nil }
