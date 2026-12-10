package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/update"
)

// remote makes a bare origin with one commit on main and returns its path and a working clone
// used to push new commits.
func remote(t *testing.T) (origin, pusher string) {
	t.Helper()
	root := t.TempDir()
	origin = filepath.Join(root, "origin.git")
	run(t, "", "init", "-q", "--bare", "-b", "main", origin)
	pusher = filepath.Join(root, "pusher")
	run(t, "", "clone", "-q", origin, pusher)
	commit(t, pusher, "a.txt", "1")
	run(t, pusher, "push", "-q", "origin", "main")
	return origin, pusher
}

func commit(t *testing.T, dir, file, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "add", file)
	run(t, dir, "commit", "-q", "-m", file+" "+content)
	return run(t, dir, "rev-parse", "HEAD")
}

func clone(t *testing.T, origin string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	run(t, "", "clone", "-q", origin, dir)
	return dir
}

// decide fetches, reads the state and decides, as the supervisor does.
func decide(t *testing.T, g *Git, dir, rollback string) (update.Outcome, update.State) {
	t.Helper()
	res, _ := g.Fetch(context.Background(), dir, "main")
	s, err := g.State(context.Background(), dir, "main")
	if err != nil && res == update.FetchOK {
		t.Fatal(err)
	}
	s.Fetch, s.RollbackCommit = res, rollback
	return update.Decide(s), s
}

func TestUpdateOutcomesAgainstRealRepositories(t *testing.T) {
	g := &Git{}
	ctx := context.Background()
	origin, pusher := remote(t)
	dir := clone(t, origin)

	if o, _ := decide(t, g, dir, ""); o != update.UpToDate {
		t.Fatalf("fresh clone: %s", o)
	}

	newest := commit(t, pusher, "b.txt", "2")
	run(t, pusher, "push", "-q", "origin", "main")
	o, s := decide(t, g, dir, "")
	if o != update.FastForward || s.Behind != 1 || s.Ahead != 0 || s.Branch != "main" || !s.Clean {
		t.Fatalf("behind: %s %+v", o, s)
	}
	if err := g.FastForward(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	if head, _ := g.Head(ctx, dir); head != newest {
		t.Fatal("not fast-forwarded")
	}

	// Local changes, untracked files included, skip the update.
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if o, _ := decide(t, g, dir, ""); o != update.SkipLocal {
		t.Fatalf("untracked: %s", o)
	}
	if clean, _ := g.Clean(ctx, dir); clean {
		t.Fatal("Clean with an untracked file")
	}
	_ = os.Remove(filepath.Join(dir, "new.txt"))

	// Rollback: detached at the stored commit returns to the branch.
	first := run(t, dir, "rev-parse", "HEAD~1")
	if err := g.CheckoutDetach(ctx, dir, first); err != nil {
		t.Fatal(err)
	}
	if o, _ := decide(t, g, dir, first); o != update.ReturnToBranch {
		t.Fatalf("detached at rollback: %s", o)
	}
	if o, _ := decide(t, g, dir, ""); o != update.SkipOtherBranch {
		t.Fatalf("detached elsewhere: %s", o)
	}
	if err := g.Checkout(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}

	// Diverged: a local commit and a remote commit.
	commit(t, dir, "local.txt", "l")
	commit(t, pusher, "c.txt", "3")
	run(t, pusher, "push", "-q", "origin", "main")
	if o, s := decide(t, g, dir, ""); o != update.SkipDiverged || s.Ahead != 1 || s.Behind != 1 {
		t.Fatalf("diverged: %s %+v", o, s)
	}
	if err := g.FastForward(ctx, dir, "main"); err == nil {
		t.Fatal("a fast-forward of a diverged branch must fail")
	}

	// Another branch.
	run(t, dir, "checkout", "-q", "-b", "feature")
	if o, _ := decide(t, g, dir, ""); o != update.SkipOtherBranch {
		t.Fatalf("other branch: %s", o)
	}
}

func TestFetchFailures(t *testing.T) {
	g := &Git{}
	origin, _ := remote(t)
	dir := clone(t, origin)
	run(t, dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	res, err := g.Fetch(context.Background(), dir, "main")
	if err == nil || res == update.FetchOK {
		t.Fatalf("missing origin: %v %v", res, err)
	}
	cases := map[string]update.FetchResult{
		"fatal: Authentication failed for 'https://github.com/o/r.git/'":                     update.FetchNoAccess,
		"remote: Repository not found.":                                                      update.FetchNoAccess,
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled": update.FetchNoAccess,
		"fatal: unable to access 'https://github.com/o/r.git/': Could not resolve host":      update.FetchOffline,
		"fatal: unable to access 'https://x/': Failed to connect to x port 443: Connection refused": update.FetchOffline,
		"ssh: connect to host x: Network is unreachable":                                       update.FetchOffline,
		"fatal: transport 'ssh' not allowed":                                                   update.FetchBlocked,
		"fatal: 'x' does not appear to be a git repository":                                    update.FetchFailed,
		"fatal: unable to access 'https://x/': SSL certificate problem":                        update.FetchFailed,
		"":                                                                                     update.FetchFailed,
	}
	for stderr, want := range cases {
		if got := classifyFetch(&Error{Stderr: stderr, Err: errors.New("exit 128")}); got != want {
			t.Errorf("%q: %v, want %v", stderr, got, want)
		}
	}
	if classifyFetch(errors.New("exit status 1")) != update.FetchFailed {
		t.Error("plain error")
	}
	timeout := &Error{Err: errors.New("timed out after 2m0s: signal: killed")}
	if classifyFetch(timeout) != update.FetchOffline {
		t.Error("timeout")
	}
}

func TestFetchBlocksSSHOriginWithUnlistedKeyWithoutRunningFetch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a sh wrapper around git to record calls")
	}
	origin, _ := remote(t)
	dir := clone(t, origin)
	run(t, dir, "remote", "set-url", "origin", "git@github.com:o/r.git")
	run(t, dir, "config", "core.sshCommand", "true")
	// A git wrapper that logs every call, so the test can see that no fetch started.
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	logFile := filepath.Join(t.TempDir(), "calls")
	exe := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\necho \"$@\" >> '" + logFile + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(exe, []byte(script), 0o700); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	var warned []any
	g := &Git{Exe: exe, Warn: func(_ string, args ...any) { warned = args }}
	res, err := g.Fetch(context.Background(), dir, "main")
	if res != update.FetchBlocked || err == nil {
		t.Fatalf("got %v, %v", res, err)
	}
	if len(warned) != 2 || !strings.Contains(strings.ToLower(warned[1].(string)), "sshcommand") {
		t.Errorf("warning %v", warned)
	}
	calls, err := os.ReadFile(logFile) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "config") || strings.Contains(string(calls), "fetch") {
		t.Fatalf("git calls:\n%s", calls)
	}
}

func TestFetchConfigReadFailureIsFetchFailed(t *testing.T) {
	g := &Git{Exe: filepath.Join(t.TempDir(), "no-such-git")}
	origin, _ := remote(t)
	dir := clone(t, origin)
	if res, err := g.Fetch(context.Background(), dir, "main"); res != update.FetchFailed || err == nil {
		t.Fatalf("got %v, %v", res, err)
	}
}
