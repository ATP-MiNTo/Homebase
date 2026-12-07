package main

import (
	"errors"
	"syscall"

	"github.com/ATP-MiNTo/HomeBase/server/internal/proc"
)

// wsaeaddrinuse is the Windows error for a port in use; syscall.EADDRINUSE does not match it.
const wsaeaddrinuse = syscall.Errno(10048)

func isAddrInUse(err error) bool {
	return errors.Is(err, wsaeaddrinuse)
}

// holderText names the program holding port, when the OS tells.
var holderText = proc.HolderText
