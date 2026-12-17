//go:build windows

package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	procRegisterCls  = user32.NewProc("RegisterClassExW")
	procCreateWindow = user32.NewProc("CreateWindowExW")
	procDefWindow    = user32.NewProc("DefWindowProcW")
	procGetMessage   = user32.NewProc("GetMessageW")
	procTranslateMsg = user32.NewProc("TranslateMessage")
	procDispatchMsg  = user32.NewProc("DispatchMessageW")
	procPostMessage  = user32.NewProc("PostMessageW")
)

const (
	wmClose        = 0x0010
	wmQuitApp      = 0x8000 // WM_APP
	wsPopup        = 0x80000000
	wsVisible      = 0x10000000
	wsExToolWindow = 0x00000080
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type point struct{ x, y int32 }

type msg struct {
	hwnd    windows.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

// startWindow creates the windows of a desktop app with their own message loop. All are 0x0, so
// nothing shows on the screen: the app window (hidden unless visible is set) and, like Tauri, a
// visible tool window that the app quits through. A visible app window also comes with a hidden
// helper window. The process exits with code 0 when only the app window gets WM_CLOSE, and with
// code 3 when a helper gets it.
func startWindow(visible bool) error {
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		var appWindow, toolWindow uintptr
		proc := syscall.NewCallback(func(hwnd windows.Handle, m uint32, w, l uintptr) uintptr {
			switch {
			case m == wmClose && uintptr(hwnd) == appWindow:
				_, _, _ = procPostMessage.Call(toolWindow, wmQuitApp, 0, 0)
				return 0
			case m == wmClose:
				fmt.Println("helper window closed")
				os.Exit(3)
			case m == wmQuitApp:
				fmt.Println("window closed")
				os.Exit(0)
			}
			r, _, _ := procDefWindow.Call(uintptr(hwnd), uintptr(m), w, l)
			return r
		})
		name, _ := windows.UTF16PtrFromString("HomeBaseTestApp")
		wc := wndClassEx{wndProc: proc, className: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := procRegisterCls.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			ready <- fmt.Errorf("register class: %w", err)
			return
		}
		create := func(exStyle, style uintptr) (uintptr, error) {
			hwnd, _, err := procCreateWindow.Call(exStyle, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
				wsPopup|style, 0, 0, 0, 0, 0, 0, 0, 0)
			if hwnd == 0 {
				return 0, fmt.Errorf("create window: %w", err)
			}
			return hwnd, nil
		}
		var appStyle uintptr
		if visible {
			appStyle = wsVisible
		}
		var err error
		if appWindow, err = create(0, appStyle); err != nil {
			ready <- err
			return
		}
		if toolWindow, err = create(wsExToolWindow, wsVisible); err != nil {
			ready <- err
			return
		}
		if visible {
			if _, err = create(0, 0); err != nil {
				ready <- err
				return
			}
		}
		ready <- nil
		var m msg
		for {
			r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			_, _, _ = procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	return <-ready
}
