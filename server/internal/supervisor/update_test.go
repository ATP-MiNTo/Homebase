package supervisor

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/gitops"
	"github.com/ATP-MiNTo/HomeBase/server/internal/registry"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(gitops.Env(os.Environ()), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestUpdateFailureRollbackAndReturn walks TECH_SPEC 7.2 to 7.4 with real repositories: a start
// fast-forwards to a broken commit and fails, "Run last working version" runs the old commit
// detached, and the next start returns to the branch.
func TestUpdateFailureRollbackAndReturn(t *testing.T) {
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	pusher := filepath.Join(root, "pusher")
	apps := filepath.Join(root, "apps")
	if err := os.MkdirAll(apps, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	git(t, root, "clone", "-q", origin, pusher)
	cmd := []string{testutil.TestApp(t), "--fail-if-file", "broken.txt"}
	man, _ := json.Marshal(map[string]any{"protocol": 1, "id": "app", "name": "App", "branch": "main",
		"start": map[string]any{"unix": cmd, "windows": cmd}})
	write(t, filepath.Join(pusher, "homebase.json"), string(man))
	git(t, pusher, "add", ".")
	git(t, pusher, "commit", "-q", "-m", "one")
	git(t, pusher, "push", "-q", "origin", "main")
	good := git(t, pusher, "rev-parse", "HEAD")
	git(t, root, "clone", "-q", origin, filepath.Join(apps, "app"))
	appDir := filepath.Join(apps, "app")

	db, err := store.Open(filepath.Join(root, "data.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := &gitops.Git{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m, err := New(ctx, Config{Store: db, Publisher: &recorder{}, Topics: &topics{}, Log: log, Clock: time.Now,
		Tools: fakeTools{}, Git: g, DataDir: root, HealthInterval: 50 * time.Millisecond, StopGrace: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		sctx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		m.StopAll(sctx)
	}()
	reg := registry.New(g.Origin, m, log)
	reg.SetDebounce(20 * time.Millisecond)
	m.SetReloader(reg.Reload)
	if err := reg.Start(ctx, apps); err != nil {
		t.Fatal(err)
	}
	r := &rig{m: m, db: db}
	a := r.app("app")
	if a.State != gen.NeedsApproval {
		t.Fatalf("state %s", a.State)
	}
	if err := m.Approve(ctx, "app", *a.Fingerprint); err != nil {
		t.Fatal(err)
	}

	// First start: up to date, runs, becomes the last working version.
	if err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	a = r.wait(t, "app", gen.Running)
	if *a.Update != gen.UpToDate || a.OfferLastGood {
		t.Fatalf("first start %+v", a)
	}
	if err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "app", gen.Stopped)

	// A broken commit arrives: the start fast-forwards and fails.
	write(t, filepath.Join(pusher, "broken.txt"), "x")
	git(t, pusher, "add", ".")
	git(t, pusher, "commit", "-q", "-m", "broken")
	git(t, pusher, "push", "-q", "origin", "main")
	broken := git(t, pusher, "rev-parse", "HEAD")
	if err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	a = r.wait(t, "app", gen.Failed)
	if *a.Update != gen.FastForward || !a.OfferLastGood || git(t, appDir, "rev-parse", "HEAD") != broken {
		t.Fatalf("after broken update %+v", a)
	}

	// Run last working version: detached at the good commit, running.
	if err := m.StartLastGood(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	a = r.wait(t, "app", gen.Running)
	if *a.Update != gen.Rollback || git(t, appDir, "rev-parse", "HEAD") != good {
		t.Fatalf("rollback %+v", a)
	}
	rows, _ := db.LoadApps(ctx)
	if rows["app"].RollbackCommit != good {
		t.Fatal("rollback commit not stored")
	}
	if err := m.StartLastGood(ctx, "app"); err == nil {
		t.Fatal("last good offered while running")
	}
	if err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "app", gen.Stopped)

	// The fix lands; the next start returns to the branch and fast-forwards.
	git(t, pusher, "rm", "-q", "broken.txt")
	git(t, pusher, "commit", "-q", "-m", "fix")
	git(t, pusher, "push", "-q", "origin", "main")
	fixed := git(t, pusher, "rev-parse", "HEAD")
	if err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	a = r.wait(t, "app", gen.Running)
	if *a.Update != gen.ReturnToBranch || git(t, appDir, "rev-parse", "HEAD") != fixed ||
		git(t, appDir, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Fatalf("return %+v", a)
	}
	rows, _ = db.LoadApps(ctx)
	if rows["app"].RollbackCommit != "" || rows["app"].LastGoodCommit != fixed {
		t.Fatalf("rows %+v", rows["app"])
	}
	if err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "app", gen.Stopped)

	// Local changes skip the update; the app starts as it is.
	write(t, filepath.Join(appDir, "notes.txt"), "mine")
	if err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	a = r.wait(t, "app", gen.Running)
	if *a.Update != gen.SkipLocalChanges {
		t.Fatalf("local changes %+v", a)
	}

	// A changed start command arriving with an update asks for approval again.
	if err := m.Stop(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "app", gen.Stopped)
	_ = os.Remove(filepath.Join(appDir, "notes.txt"))
	cmd2 := append(cmd, "--child")
	man2, _ := json.Marshal(map[string]any{"protocol": 1, "id": "app", "name": "App", "branch": "main",
		"start": map[string]any{"unix": cmd2, "windows": cmd2}})
	write(t, filepath.Join(pusher, "homebase.json"), string(man2))
	git(t, pusher, "commit", "-q", "-am", "new command")
	git(t, pusher, "push", "-q", "origin", "main")
	if err := m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		a = r.app("app")
		if a.State == gen.NeedsApproval && a.ApprovalChanged != nil && *a.ApprovalChanged {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("changed command: %+v %v", a, a.Message)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
