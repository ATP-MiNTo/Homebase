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

// A GUI program has no console, so CTRL_BREAK cannot reach it. Stop must close its window
// instead and the program must end by itself, long before the grace period.
func TestStopGUIClosesWindows(t *testing.T) {
	app := testutil.TestApp(t)
	out, w := newLines()
	port := freePort(t)
	p, err := Start(Spec{Path: app, Args: []string{"--window", "--port", strconv.Itoa(port)}, Dir: t.TempDir(),
		Env: os.Environ(), Stdout: w, Stderr: w, GUI: true})
	if err != nil {
		t.Fatal(err)
	}
	out.waitFor(t, regexp.MustCompile(`^listening on`))
	began := time.Now()
	p.Stop(10 * time.Second)
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("Stop took %v, want well under the 10s grace", took)
	}
	if code := p.ExitCode(); code != 0 {
		t.Fatalf("exit code %d, want 0 (closed by WM_CLOSE, not killed)", code)
	}
}
