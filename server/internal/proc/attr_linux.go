package proc

import "syscall"

func sysProcAttr() *syscall.SysProcAttr {
	// Pdeathsig ends the direct child when HomeBase dies; the group is stopped on a clean exit.
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}
