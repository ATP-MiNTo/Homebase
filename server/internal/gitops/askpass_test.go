package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// buildHomebase builds the real binary, which is the askpass helper git runs.
func buildHomebase(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "homebase")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", exe, "../../cmd/homebase")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build homebase: %v\n%s", err, out)
	}
	return exe
}

func TestRealGitReachesTheAskpassHelper(t *testing.T) {
	g := &Git{
		Askpass: buildHomebase(t),
		Token:   func(context.Context) string { return "tok-123" },
	}
	cases := []struct {
		host      string
		wantToken bool
	}{
		{"github.com", true},
		{"github.com.evil.com", false},
		{"github.comevil.net", false},
		{"github.com:443", false},
	}
	for _, c := range cases {
		out, err := g.run(context.Background(), runOpts{timeout: LocalTimeout, withAuth: true,
			stdin: "protocol=https\nhost=" + c.host + "\n\n"}, "credential", "fill")
		if c.wantToken {
			if err != nil || !strings.Contains(out, "username=x-access-token\n") || !strings.Contains(out, "password=tok-123\n") {
				t.Fatalf("%s: %q %v", c.host, out, err)
			}
			continue
		}
		if strings.Contains(out, "tok-123") || strings.Contains(errText(err), "tok-123") {
			t.Fatalf("%s: token leaked: %q %v", c.host, out, err)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestHooksDoNotRunInAuthenticatedOrUpdateCommands(t *testing.T) {
	origin, pusher := remote(t)
	dir := clone(t, origin)
	commit(t, pusher, "new.txt", "new")
	run(t, pusher, "push", "-q", "origin", "main")
	run(t, dir, "fetch", "-q", "origin")
	marker := filepath.Join(t.TempDir(), "ran")
	hook := "#!/bin/sh\necho x > '" + filepath.ToSlash(marker) + "'\n"
	for _, name := range []string{"post-merge", "post-checkout", "reference-transaction"} {
		p := filepath.Join(dir, ".git", "hooks", name)
		if err := os.WriteFile(p, []byte(hook), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	g := &Git{NoHooksDir: t.TempDir()}
	ctx := context.Background()
	if err := g.FastForward(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckoutDetach(ctx, dir, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := g.Checkout(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a repository hook ran")
	}
	// The fallback path with no directory disables hooks too.
	g = &Git{}
	if err := g.CheckoutDetach(ctx, dir, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a repository hook ran with the fallback path")
	}
}
