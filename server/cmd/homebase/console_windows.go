//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// detachConsole closes the console window Windows made for a HomeBase that nothing else shares,
// so a login start leaves only the tray icon. Writes to stdout and stderr may fail afterwards;
// every one of them ignores its error, and the log file still gets each line (logging.Tee).
func detachConsole() {
	k := syscall.NewLazyDLL("kernel32.dll")
	var pid uint32
	// The one-element buffer is passed to a system call that fills at most one entry; the return
	// value is the number of attached processes.
	n, _, _ := k.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pid)), 1) //nolint:gosec // G103: syscall argument
	if hideConsole(uint32(min(n, 1<<31))) {
		_, _, _ = k.NewProc("FreeConsole").Call()
	}
}
