package proc

import "golang.org/x/sys/unix"

// StartTime is the start time of pid in microseconds since the epoch.
func StartTime(pid int) (int64, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	if k.Proc.P_pid != int32(pid) { //nolint:gosec // pid fits in int32 on darwin
		return 0, unix.ESRCH
	}
	t := k.Proc.P_starttime
	return t.Sec*1_000_000 + int64(t.Usec), nil
}
