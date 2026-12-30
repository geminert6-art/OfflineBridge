//go:build windows

package main

// Notification area integration uses only the Windows shell APIs. The hidden
// window exists solely to receive Explorer callbacks; it is neither a service
// nor a startup entry. If Explorer is unavailable, the normal local UI and its
// explicit Quit command continue to work.
import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	trayUser         = windows.NewLazySystemDLL("user32.dll")
	trayShell        = windows.NewLazySystemDLL("shell32.dll")
	registerClass    = trayUser.NewProc("RegisterClassExW")
	createWindow     = trayUser.NewProc("CreateWindowExW")
	defWindow        = trayUser.NewProc("DefWindowProcW")
	destroyWindow    = trayUser.NewProc("DestroyWindow")
	getMessage       = trayUser.NewProc("GetMessageW")
	translateMessage = trayUser.NewProc("TranslateMessage")
	dispatchMessage  = trayUser.NewProc("DispatchMessageW")
	postMessage      = trayUser.NewProc("PostMessageW")
	postQuit         = trayUser.NewProc("PostQuitMessage")
	loadImage        = trayUser.NewProc("LoadImageW")
	loadIcon         = trayUser.NewProc("LoadIconW")
	getMetric        = trayUser.NewProc("GetSystemMetrics")
	registerMessage  = trayUser.NewProc("RegisterWindowMessageW")
	foreground       = trayUser.NewProc("SetForegroundWindow")
	createMenu       = trayUser.NewProc("CreatePopupMenu")
	appendMenu       = trayUser.NewProc("AppendMenuW")
	destroyMenu      = trayUser.NewProc("DestroyMenu")
	defaultItem      = trayUser.NewProc("SetMenuDefaultItem")
	popupMenu        = trayUser.NewProc("TrackPopupMenu")
	getCursor        = trayUser.NewProc("GetCursorPos")
	notifyIcon       = trayShell.NewProc("Shell_NotifyIconW")
	trayProc         = windows.NewCallback(trayWindowProc)
	trayInstances    sync.Map
)

const (
	trayCallback      = 0x8000 + 0x51
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmContextMenu     = 0x007B
	wmLButtonDblClk   = 0x0203
	wmRButtonUp       = 0x0205
	ninSelect         = 0x0400
	ninKeySelect      = 0x0401
	nimAdd            = 0
	nimDelete         = 2
	nimSetVersion     = 4
)

type trayPoint struct{ X, Y int32 }
type trayMSG struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          trayPoint
	Private        uint32
}
type trayClass struct {
	Size, Style                   uint32
	Proc                          uintptr
	ClassExtra, WindowExtra       int32
	Instance, Icon, Cursor, Brush uintptr
	MenuName, ClassName           *uint16
	SmallIcon                     uintptr
}
type trayNotify struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}
type trayWindow struct {
	hwnd           uintptr
	taskbarCreated uintptr
	data           trayNotify
	open           func() error
	active         func() int
	quit           func()
	opening        atomic.Bool
	version4       bool
}

func ptr16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
func addTray(t *trayWindow) bool {
	t.data.Version = 0
	t.version4 = false
	ok, _, _ := notifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&t.data)))
	if ok != 0 {
		t.data.Version = 4
		v, _, _ := notifyIcon.Call(nimSetVersion, uintptr(unsafe.Pointer(&t.data)))
		t.version4 = v != 0
	}
	return ok != 0
}
func (t *trayWindow) openWindow() {
	if !t.opening.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer t.opening.Store(false)
		if e := t.open(); e != nil {
			showError(e, true)
		}
	}()
}
func (t *trayWindow) requestQuit() {
	var s string
	if n := t.active(); n > 0 {
		s = fmt.Sprintf("%d active or pending transfer(s) will pause or stop. Received files already saved will be kept. Reopen OfflineBridge on both devices to retry unfinished transfers.\n\nQuit OfflineBridge now?", n)
	} else {
		s = "This device will no longer receive file or pairing requests until you reopen OfflineBridge.\n\nQuit OfflineBridge?"
	}
	ans, _ := windows.MessageBox(windows.HWND(t.hwnd), ptr16(s), ptr16("Quit OfflineBridge"), windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2)
	if ans == 6 /* IDYES */ {
		t.quit()
	}
}
func (t *trayWindow) menu(p trayPoint) {
	menu, _, _ := createMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	openLabel := ptr16("&Open OfflineBridge")
	quitLabel := ptr16("&Quit OfflineBridge")
	_, _, _ = appendMenu.Call(menu, 0, 1, uintptr(unsafe.Pointer(openLabel)))
	_, _, _ = appendMenu.Call(menu, 0, 2, uintptr(unsafe.Pointer(quitLabel)))
	_, _, _ = defaultItem.Call(menu, 1, 0)
	_, _, _ = foreground.Call(t.hwnd)
	if p.X == -1 && p.Y == -1 {
		_, _, _ = getCursor.Call(uintptr(unsafe.Pointer(&p)))
	}
	// TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON; no synthetic key events.
	id, _, _ := popupMenu.Call(menu, 0x100|0x80|0x02, uintptr(int64(p.X)), uintptr(int64(p.Y)), 0, t.hwnd, 0)
	// Required after TrackPopupMenu for a notification-area menu to dismiss.
	_, _, _ = postMessage.Call(t.hwnd, 0, 0, 0)
	runtime.KeepAlive(openLabel)
	runtime.KeepAlive(quitLabel)
	switch id {
	case 1:
		t.openWindow()
	case 2:
		t.requestQuit()
	}
}
func trayWindowProc(hwnd, msg, w, l uintptr) uintptr {
	raw, found := trayInstances.Load(hwnd)
	if !found {
		r, _, _ := defWindow.Call(hwnd, msg, w, l)
		return r
	}
	t := raw.(*trayWindow)
	if t.taskbarCreated != 0 && msg == t.taskbarCreated {
		addTray(t)
		return 0
	}
	switch msg {
	case trayCallback:
		// v4 puts the event in LOWORD(lParam), icon id in HIWORD(lParam)
		// and signed screen coordinates in wParam; keyboard selection is supported.
		e := l & 0xffff
		switch e {
		case ninSelect, ninKeySelect:
			if t.version4 {
				t.openWindow()
			}
		case wmLButtonDblClk:
			if !t.version4 {
				t.openWindow()
			}
		case wmContextMenu:
			t.menu(trayPoint{int32(int16(w & 0xffff)), int32(int16((w >> 16) & 0xffff))})
		case wmRButtonUp: // Legacy shell fallback if NIM_SETVERSION was unavailable.
			if t.version4 {
				return 0
			}
			var p trayPoint
			_, _, _ = getCursor.Call(uintptr(unsafe.Pointer(&p)))
			t.menu(p)
		}
		return 0
	case wmQueryEndSession:
		return 1 // Never prevent Windows shutdown or sign-out.
	case wmEndSession:
		if w != 0 {
			t.quit()
		}
		return 0
	case wmClose:
		_, _, _ = destroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = notifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&t.data)))
		trayInstances.Delete(hwnd)
		_, _, _ = postQuit.Call(0)
		return 0
	}
	r, _, _ := defWindow.Call(hwnd, msg, w, l)
	return r
}
func startTray(open func() error, active func() int, quit func()) func() {
	ready := make(chan uintptr, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		var mod windows.Handle
		if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &mod) != nil {
			ready <- 0
			return
		}
		// Verify the ABI expected by the 64-bit Windows release.
		if unsafe.Sizeof(uintptr(0)) == 8 && (unsafe.Sizeof(trayNotify{}) != 976 || unsafe.Sizeof(trayClass{}) != 80 || unsafe.Sizeof(trayMSG{}) != 48) {
			ready <- 0
			return
		}
		name := ptr16("OfflineBridgeDesktopNotifyV1")
		c := trayClass{Proc: trayProc, Instance: uintptr(mod), ClassName: name}
		c.Size = uint32(unsafe.Sizeof(c))
		r, _, err := registerClass.Call(uintptr(unsafe.Pointer(&c)))
		if r == 0 && err != windows.ERROR_CLASS_ALREADY_EXISTS {
			ready <- 0
			return
		}
		hwnd, _, _ := createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, 0, uintptr(mod), 0)
		runtime.KeepAlive(name)
		if hwnd == 0 {
			ready <- 0
			return
		}
		taskbarName := ptr16("TaskbarCreated")
		restart, _, _ := registerMessage.Call(uintptr(unsafe.Pointer(taskbarName)))
		runtime.KeepAlive(taskbarName)
		cx, _, _ := getMetric.Call(49)
		cy, _, _ := getMetric.Call(50)
		// Resource 1 is the project's original multi-resolution icon, embedded by
		// tools/build-windows.sh; unbranded source builds get the stock app icon.
		icon, _, _ := loadImage.Call(uintptr(mod), 1, 1, cx, cy, 0x8000)
		if icon == 0 {
			icon, _, _ = loadIcon.Call(0, 32512)
		}
		t := &trayWindow{hwnd: hwnd, taskbarCreated: restart, open: open, active: active, quit: quit}
		t.data = trayNotify{Window: hwnd, ID: 1, Flags: 0x01 | 0x02 | 0x04 | 0x80, Callback: trayCallback, Icon: icon}
		t.data.Size = uint32(unsafe.Sizeof(t.data))
		tip, _ := windows.UTF16FromString("OfflineBridge · Local file transfer")
		copy(t.data.Tip[:], tip)
		trayInstances.Store(hwnd, t)
		addTray(t)
		ready <- hwnd
		var m trayMSG
		for {
			ok, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ok) <= 0 {
				break
			}
			_, _, _ = translateMessage.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
		// An abnormal message pump exit must not leave a stale tray icon or handler.
		if _, ok := trayInstances.LoadAndDelete(hwnd); ok {
			_, _, _ = notifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&t.data)))
			_, _, _ = destroyWindow.Call(hwnd)
		}
	}()
	hwnd := <-ready
	var once sync.Once
	return func() {
		once.Do(func() {
			if hwnd != 0 {
				_, _, _ = postMessage.Call(hwnd, wmClose, 0, 0)
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		})
	}
}
