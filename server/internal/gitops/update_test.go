package gitops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
func decide(t *testing.T, g *Git, dir, origin, rollback string) (update.Outcome, update.State) {
	t.Helper()
	res, _ := g.Fetch(context.Background(), dir, origin, "main")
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

	if o, _ := decide(t, g, dir, origin, ""); o != update.UpToDate {
		t.Fatalf("fresh clone: %s", o)
	}

	newest := commit(t, pusher, "b.txt", "2")
	run(t, pusher, "push", "-q", "origin", "main")
	o, s := decide(t, g, dir, origin, "")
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
	if o, _ := decide(t, g, dir, origin, ""); o != update.SkipLocal {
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
	if o, _ := decide(t, g, dir, origin, first); o != update.ReturnToBranch {
		t.Fatalf("detached at rollback: %s", o)
	}
	if o, _ := decide(t, g, dir, origin, ""); o != update.SkipOtherBranch {
		t.Fatalf("detached elsewhere: %s", o)
	}
	if err := g.Checkout(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}

	// Diverged: a local commit and a remote commit.
	commit(t, dir, "local.txt", "l")
	commit(t, pusher, "c.txt", "3")
	run(t, pusher, "push", "-q", "origin", "main")
	if o, s := decide(t, g, dir, origin, ""); o != update.SkipDiverged || s.Ahead != 1 || s.Behind != 1 {
		t.Fatalf("diverged: %s %+v", o, s)
	}
	if err := g.FastForward(ctx, dir, "main"); err == nil {
		t.Fatal("a fast-forward of a diverged branch must fail")
	}

	// Another branch.
	run(t, dir, "checkout", "-q", "-b", "feature")
	if o, _ := decide(t, g, dir, origin, ""); o != update.SkipOtherBranch {
		t.Fatalf("other branch: %s", o)
	}
}

func TestFetchFailures(t *testing.T) {
	g := &Git{}
	origin, _ := remote(t)
	dir := clone(t, origin)
	run(t, dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	res, err := g.Fetch(context.Background(), dir, "", "main")
	if err == nil || res == update.FetchOK {
		t.Fatalf("missing origin: %v %v", res, err)
	}
	cases := map[string]update.FetchResult{
		"fatal: Authentication failed for 'https://github.com/o/r.git/'":                     update.FetchNoAccess,
		"remote: Repository not found.":                                                      update.FetchNoAccess,
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled": update.FetchNoAccess,
		"fatal: unable to access 'https://github.com/o/r.git/': Could not resolve host":      update.FetchOffline,
	}
	for stderr, want := range cases {
		if got := classifyFetch(&Error{Stderr: stderr, Err: errors.New("exit 128")}); got != want {
			t.Errorf("%q: %v, want %v", stderr, got, want)
		}
	}
	if classifyFetch(errors.New("timeout")) != update.FetchOffline {
		t.Error("plain error")
	}
}

func TestCloneStreamsProgressAndNeverUsesTheTokenOffGitHub(t *testing.T) {
	origin, _ := remote(t)
	base := filepath.Dir(origin)
	if err := os.MkdirAll(filepath.Join(base, "o"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(origin, filepath.Join(base, "o", "r.git")); err != nil {
		t.Fatal(err)
	}
	asked := false
	g := &Git{CloneBase: filepath.ToSlash(base) + "/", Askpass: "unused", Token: func(context.Context) string {
		asked = true
		return "secret"
	}}
	dest := filepath.Join(t.TempDir(), "r")
	var lines []string
	if err := g.Clone(context.Background(), "o", "r", dest, func(l string) { lines = append(lines, l) }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if asked {
		t.Fatal("token offered to a non-GitHub origin")
	}
	if len(lines) == 0 {
		t.Fatal("no progress lines")
	}
	if err := g.Clone(context.Background(), "o", "missing", filepath.Join(t.TempDir(), "x"), nil); err == nil {
		t.Fatal("missing repository cloned")
	}
}
