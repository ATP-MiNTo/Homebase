//go:build windows

package proc

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

// The child of an install run survives the exit of its parent, because the job has no
// KILL_ON_JOB_CLOSE and is kept until WaitTree. WaitTree then sees it end.
func TestInstallChildSurvivesParentExit(t *testing.T) {
	p, out := startInstall(t, "2s")
	pid := childPID(t, out)
	<-p.Done()
	time.Sleep(500 * time.Millisecond)
	if _, err := StartTime(pid); err != nil {
		t.Fatalf("child %d did not survive its parent: %v", pid, err)
	}
	if !p.WaitTree(30 * time.Second) {
		t.Fatal("WaitTree timed out")
	}
	if _, err := StartTime(pid); err == nil {
		t.Fatal("child is still alive after WaitTree")
	}
}

// A normal run keeps KILL_ON_JOB_CLOSE: when the direct child exits, its job is closed and a child
// that is left behind is ended.
func TestNormalRunChildDiesWithItsJob(t *testing.T) {
	out, w := newLines()
	p, err := Start(Spec{Path: testutil.TestApp(t), Args: []string{"--child", "--exit", "0"}, Env: os.Environ(),
		Stdout: w, Stderr: w})
	if err != nil {
		t.Fatal(err)
	}
	m := out.waitFor(t, regexp.MustCompile(`^child pid (\d+)$`))
	pid, _ := strconv.Atoi(m[1])
	<-p.Done()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := StartTime(pid); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("child of a normal run survived its job")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
