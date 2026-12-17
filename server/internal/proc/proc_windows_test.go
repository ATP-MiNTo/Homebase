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
// instead and the program must end by itself, long before the grace period. It must leave the
// program's helper windows alone: the test app exits with code 3 when one of them is closed.
func TestStopGUIClosesWindows(t *testing.T) {
	app := testutil.TestApp(t)
	for _, flag := range []string{"--window", "--window-hidden"} {
		t.Run(flag, func(t *testing.T) {
			out, w := newLines()
			port := freePort(t)
			p, err := Start(Spec{Path: app, Args: []string{flag, "--port", strconv.Itoa(port)}, Dir: t.TempDir(),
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
				t.Fatalf("exit code %d, want 0 (1: killed, 3: a helper window was closed)", code)
			}
		})
	}
}
