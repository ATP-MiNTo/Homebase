package gitops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Hardened and token commands must not override the user's own CA setup (Git for Windows ships
// its bundle in system config); an empty override made every TLS fetch fail.
func TestHardenedKeepsGlobalCAInfo(t *testing.T) {
	ca := filepath.ToSlash(filepath.Join(t.TempDir(), "ca-bundle.crt"))
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[http]\n\tsslCAInfo = "+ca+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	cases := []struct {
		name string
		opts runOpts
	}{
		{"hardened", runOpts{harden: true, timeout: LocalTimeout}},
		{"token", runOpts{withAuth: true, timeout: LocalTimeout}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := &Git{}
			out, err := g.run(t.Context(), c.opts, "config", "--get", "http.sslCAInfo")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(out); got != ca || got == "" {
				t.Errorf("http.sslCAInfo = %q, want %q", got, ca)
			}
		})
	}
}
