//go:build windows && amd64

package main

import "unsafe"

// Match the Win64 SDK layouts exactly; fail the target build on drift.
var (
	_ [976 - unsafe.Sizeof(trayNotify{})]struct{}
	_ [unsafe.Sizeof(trayNotify{}) - 976]struct{}
	_ [80 - unsafe.Sizeof(trayClass{})]struct{}
	_ [unsafe.Sizeof(trayClass{}) - 80]struct{}
	_ [48 - unsafe.Sizeof(trayMSG{})]struct{}
	_ [unsafe.Sizeof(trayMSG{}) - 48]struct{}
	_ [32 - unsafe.Offsetof(trayNotify{}.Icon)]struct{}
	_ [unsafe.Offsetof(trayNotify{}.Icon) - 32]struct{}
	_ [816 - unsafe.Offsetof(trayNotify{}.Version)]struct{}
	_ [unsafe.Offsetof(trayNotify{}.Version) - 816]struct{}
	_ [968 - unsafe.Offsetof(trayNotify{}.BalloonIcon)]struct{}
	_ [unsafe.Offsetof(trayNotify{}.BalloonIcon) - 968]struct{}
)
