package main

import (
	"errors"
	"syscall"
)

// wsaeaddrinuse is the Windows error for a port in use; syscall.EADDRINUSE does not match it.
const wsaeaddrinuse = syscall.Errno(10048)

func isAddrInUse(err error) bool {
	return errors.Is(err, wsaeaddrinuse)
}

// holderText names the program holding port, when the OS tells. It is filled in with the port
// holder lookup of the supervisor.
var holderText = func(int) string { return "" }
