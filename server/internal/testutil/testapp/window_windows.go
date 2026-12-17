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
)

const wmClose = 0x0010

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

// startWindow creates a hidden top-level window with its own message loop, the way a desktop app
// has one. The process exits with code 0 when the window gets WM_CLOSE.
func startWindow() error {
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		proc := syscall.NewCallback(func(hwnd windows.Handle, m uint32, w, l uintptr) uintptr {
			if m == wmClose {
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
		hwnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
			0, 0, 0, 0, 0, 0, 0, 0, 0) // not visible: no WS_VISIBLE
		if hwnd == 0 {
			ready <- fmt.Errorf("create window: %w", err)
			return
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
