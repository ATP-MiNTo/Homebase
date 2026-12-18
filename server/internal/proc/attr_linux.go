package proc

import "syscall"

func sysProcAttr(install bool) *syscall.SysProcAttr {
	// Pdeathsig ends the direct child when HomeBase dies; the group is stopped on a clean exit. An
	// install run must survive a crash of HomeBase, so it has none.
	if install {
		return &syscall.SysProcAttr{Setpgid: true}
	}
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}
