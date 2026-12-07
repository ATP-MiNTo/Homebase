//go:build !windows

package proc

import (
	"errors"
	"syscall"
	"time"
)

type tree struct {
	pgid int
}

func (p *Process) start() error {
	p.cmd.SysProcAttr = sysProcAttr()
	if err := p.cmd.Start(); err != nil {
		return err
	}
	p.PID = p.cmd.Process.Pid
	p.Group = int64(p.PID)
	p.tree.pgid = p.PID
	p.StartTime, _ = StartTime(p.PID)
	return nil
}

func (t *tree) interrupt() error { return syscall.Kill(-t.pgid, syscall.SIGTERM) }

func (t *tree) kill() { _ = syscall.Kill(-t.pgid, syscall.SIGKILL) }

func (t *tree) release() {}

// StopGroup ends a process group left from an earlier HomeBase run: SIGTERM, then SIGKILL after
// grace.
func StopGroup(_ int, group int64, grace time.Duration) error {
	pgid := int(group)
	if pgid <= 1 {
		return errors.New("invalid process group")
	}
	if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if syscall.Kill(-pgid, 0) != nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	return nil
}
