//go:build linux

package proc

import (
	"syscall"
	"testing"
)

// An install run has no Pdeathsig, so it does not die with HomeBase; a normal run does.
func TestInstallRunHasNoParentDeathSignal(t *testing.T) {
	if sysProcAttr(true).Pdeathsig != 0 || !sysProcAttr(true).Setpgid {
		t.Fatalf("install attrs %+v", sysProcAttr(true))
	}
	if n := sysProcAttr(false); n.Pdeathsig != syscall.SIGTERM || !n.Setpgid {
		t.Fatalf("normal attrs %+v", n)
	}
}
