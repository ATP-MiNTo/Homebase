package proc

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

// startInstall runs the test app in install mode: it prints, starts a child that lives for
// childLife and exits at once with code 0.
func startInstall(t *testing.T, childLife string) (*Process, *lines) {
	t.Helper()
	out, w := newLines()
	p, err := Start(Spec{Path: testutil.TestApp(t), Args: []string{"--install-update"}, Dir: t.TempDir(),
		Env:    append(os.Environ(), "TESTAPP_INSTALL_CHILD="+childLife),
		Stdout: w, Stderr: w, Install: true})
	if err != nil {
		t.Fatal(err)
	}
	return p, out
}

func childPID(t *testing.T, out *lines) int {
	t.Helper()
	m := out.waitFor(t, regexp.MustCompile(`^install child pid (\d+)$`))
	pid, _ := strconv.Atoi(m[1])
	return pid
}

// A child that outlives its parent is waited for, and nothing is left afterwards.
func TestWaitTreeWaitsForAChildOfAnExitedParent(t *testing.T) {
	p, out := startInstall(t, "1500ms")
	pid := childPID(t, out)
	<-p.Done()
	began := time.Now()
	if !p.WaitTree(30 * time.Second) {
		t.Fatal("WaitTree timed out")
	}
	if p.ExitCode() != 0 {
		t.Fatalf("exit code %d", p.ExitCode())
	}
	if _, err := StartTime(pid); err == nil {
		t.Fatalf("child %d is still alive after WaitTree", pid)
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Fatalf("WaitTree took %v", took)
	}
}

// After the timeout the tree is ended and WaitTree says so.
func TestWaitTreeTimeoutKillsTheTree(t *testing.T) {
	p, out := startInstall(t, "1h")
	pid := childPID(t, out)
	began := time.Now()
	if p.WaitTree(500 * time.Millisecond) {
		t.Fatal("WaitTree reported an empty tree while the child lives")
	}
	if took := time.Since(began); took < 400*time.Millisecond || took > 10*time.Second {
		t.Fatalf("WaitTree took %v", took)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := StartTime(pid); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child %d survived the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A tree that is already empty is reported at once.
func TestWaitTreeOfAnEmptyTree(t *testing.T) {
	out, w := newLines()
	p, err := Start(Spec{Path: testutil.TestApp(t), Args: []string{"--exit", "0", "--port", "1"}, Env: os.Environ(),
		Stdout: w, Stderr: w, Install: true})
	if err != nil {
		t.Fatal(err)
	}
	out.waitFor(t, regexp.MustCompile(`^testapp starting$`))
	began := time.Now()
	if !p.WaitTree(30 * time.Second) {
		t.Fatal("not empty")
	}
	if time.Since(began) > 5*time.Second {
		t.Fatal("took too long for an empty tree")
	}
}
