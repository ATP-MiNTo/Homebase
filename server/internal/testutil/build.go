package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

var (
	buildOnce sync.Once
	buildPath string
	buildErr  error
	buildOut  []byte
)

// TestApp builds cmd testapp once per test binary and returns its path.
func TestApp(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "hb-testapp-")
		if err != nil {
			buildErr = err
			return
		}
		name := "testapp"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		buildPath = filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", buildPath, "github.com/ATP-MiNTo/HomeBase/server/internal/testutil/testapp")
		buildOut, buildErr = cmd.CombinedOutput()
	})
	if buildErr != nil {
		t.Fatalf("build testapp: %v\n%s", buildErr, buildOut)
	}
	return buildPath
}
