package supervisor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proc"
	"github.com/ATP-MiNTo/HomeBase/server/internal/registry"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
	"github.com/ATP-MiNTo/HomeBase/server/internal/tools"
	"github.com/ATP-MiNTo/HomeBase/server/internal/update"
)

type fakeTools struct{ err error }

func (f fakeTools) Check(context.Context, []manifest.Requirement) error { return f.err }
func (fakeTools) List(context.Context) []tools.Info {
	return []tools.Info{{Name: "git", Version: "2.47.0", InstallURL: "u"}, {Name: "go", InstallURL: "g"}}
}

type fakeGit struct{}

func (fakeGit) Head(context.Context, string) (string, error) { return "c0ffee", nil }
func (fakeGit) Fetch(context.Context, string, string) (update.FetchResult, error) {
	return update.FetchOffline, errors.New("offline")
}
func (fakeGit) State(context.Context, string, string) (update.State, error) {
	return update.State{}, nil
}
func (fakeGit) Clean(context.Context, string) (bool, error)          { return true, nil }
func (fakeGit) FastForward(context.Context, string, string) error    { return nil }
func (fakeGit) Checkout(context.Context, string, string) error       { return nil }
func (fakeGit) CheckoutDetach(context.Context, string, string) error { return nil }

type topics struct {
	mu    sync.Mutex
	open  bool
	lines []string
}

func (t *topics) HasTopic(string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.open
}

func (t *topics) PublishTopic(_, _ string, payload any) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if l, ok := payload.(map[string]any)["lines"].([]string); ok {
		t.lines = append(t.lines, l...)
	}
	return nil
}

type rig struct {
	m    *Manager
	db   *store.Store
	tp   *topics
	apps string
	data string
}

func newRig(t *testing.T, mutate ...func(*Config)) *rig {
	t.Helper()
	data := t.TempDir()
	db, err := store.Open(filepath.Join(data, "data.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tp := &topics{open: true}
	cfg := Config{Store: db, Publisher: &recorder{}, Topics: tp, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Clock: time.Now, Tools: fakeTools{}, Git: fakeGit{}, DataDir: data,
		HealthInterval: 50 * time.Millisecond, StopGrace: 3 * time.Second}
	for _, f := range mutate {
		f(&cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{m: m, db: db, tp: tp, apps: t.TempDir(), data: data}
	t.Cleanup(func() {
		sctx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		m.StopAll(sctx)
		cancel()
		m.Wait(5 * time.Second)
	})
	return r
}

// add lists an approved app that runs testapp with args.
func (r *rig) add(t *testing.T, id string, port int, args ...string) {
	t.Helper()
	r.addWith(t, id, port, nil, args...)
}

// addWith is add for an app that declares notifications.
func (r *rig) addWith(t *testing.T, id string, port int, n *manifest.Notifications, args ...string) {
	t.Helper()
	cmd := append([]string{testutil.TestApp(t)}, args...)
	e := registry.Entry{Folder: id, HasManifest: true, Origin: "https://github.com/o/" + id + ".git",
		Manifest: &manifest.Manifest{Protocol: 1, ID: id, Name: "App " + id, Branch: "main", Health: "/", Port: port,
			Start: manifest.Start{Unix: cmd, Windows: cmd}, Notifications: n}}
	if err := os.MkdirAll(filepath.Join(r.apps, id), 0o700); err != nil {
		t.Fatal(err)
	}
	all := []registry.Entry{e}
	r.m.mu.Lock()
	for _, a := range r.m.apps {
		if a.entry.Folder != id {
			all = append(all, a.entry)
		}
	}
	r.m.mu.Unlock()
	r.m.Replace(r.apps, all)
	r.m.mu.Lock()
	fp := r.m.fingerprint(r.m.apps[id])
	r.m.mu.Unlock()
	if err := r.m.Approve(context.Background(), id, fp); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) app(id string) gen.App {
	for _, a := range r.m.List().Apps {
		if a.Folder == id {
			return a
		}
	}
	return gen.App{}
}

func (r *rig) wait(t *testing.T, id string, want gen.AppState) gen.App {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		a := r.app(id)
		if a.State == want {
			return a
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: state %s, want %s (message %v)", id, a.State, want, a.Message)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStartRunStopAndRoute(t *testing.T) {
	r := newRig(t)
	r.add(t, "web", 0, "--child")
	ctx := context.Background()
	if err := r.m.Stop(ctx, "web"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stop before start: %v", err)
	}
	if err := r.m.Start(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Start(ctx, "web"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: %v", err)
	}
	a := r.wait(t, "web", gen.Running)
	if a.Commit == nil || *a.Commit != "c0ffee" {
		t.Fatalf("commit %v", a.Commit)
	}
	route := r.m.Route("web")
	if !route.Known || route.Port == 0 || route.Direct || route.State != gen.Running {
		t.Fatalf("route %+v", route)
	}
	if r.m.Route("nope").Known {
		t.Fatal("unknown route")
	}
	logs, err := r.m.Logs(ctx, "web")
	if err != nil || !contains(logs, "testapp starting") || !contains(logs, "HOMEBASE_URL=http://web.localhost:4300") || contains(logs, "LEAK") {
		t.Fatalf("logs %v %v", logs, err)
	}
	if names := r.m.Running(); len(names) != 1 || names[0] != "App web" {
		t.Fatalf("running %v", names)
	}
	if _, err := os.Stat(filepath.Join(r.data, "logs", "web", "last.log")); err != nil {
		t.Fatal("last.log not written")
	}

	if err := r.m.Stop(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Stopped)
	runs, err := r.m.Runs(ctx, "web")
	if err != nil || len(runs) != 1 || runs[0].ReadyAt == nil || runs[0].EndedAt == nil || runs[0].Commit != "c0ffee" {
		t.Fatalf("runs %+v %v", runs, err)
	}
	rows, _ := r.db.LoadApps(ctx)
	if rows["web"].LastGoodCommit != "c0ffee" {
		t.Fatal("last good commit not stored")
	}
	if r.m.Route("web").Port != 0 {
		t.Fatal("stopped app still routed")
	}

	// Restart from stopped just starts; from running it stops first.
	if err := r.m.Restart(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Running)
	if err := r.m.Restart(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Running)
	if runs, _ := r.m.Runs(ctx, "web"); len(runs) != 3 {
		t.Fatalf("runs after restarts: %d", len(runs))
	}
}

func contains(lines []string, s string) bool {
	for _, l := range lines {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

func TestAppThatExitsIsFailedWithLastLines(t *testing.T) {
	r := newRig(t)
	r.add(t, "bad", 0, "--exit", "3")
	if err := r.m.Start(context.Background(), "bad"); err != nil {
		t.Fatal(err)
	}
	a := r.wait(t, "bad", gen.Failed)
	if a.ExitCode == nil || *a.ExitCode != 3 || a.LastLines == nil || !contains(*a.LastLines, "testapp stderr line") ||
		!strings.Contains(*a.Message, "before it was ready") {
		t.Fatalf("failed view %+v", a)
	}
	// Failed apps can start again.
	if err := r.m.Start(context.Background(), "bad"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "bad", gen.Failed)
	deadline := time.Now().Add(5 * time.Second)
	for {
		r.tp.mu.Lock()
		sent := contains(r.tp.lines, "testapp stderr line")
		r.tp.mu.Unlock()
		if sent {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no log lines sent over SSE")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStartRefusalsAndToolFailure(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Tools = fakeTools{err: errors.New("node 22 or newer is needed")} })
	ctx := context.Background()
	if err := r.m.Start(ctx, "ghost"); !errors.Is(err, ErrUnknownApp) {
		t.Fatal(err)
	}
	r.add(t, "app", 0)
	if err := r.m.ForgetApproval(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Start(ctx, "app"); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("unapproved: %v", err)
	}
	r.add(t, "app", 0)
	if err := r.m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	a := r.wait(t, "app", gen.Failed)
	if !strings.Contains(*a.Message, "node 22") {
		t.Fatalf("message %v", a.Message)
	}
	tl := r.m.Tools(ctx)
	if len(tl) != 2 || *tl[0].Version != "2.47.0" || tl[1].Version != nil {
		t.Fatalf("tools %+v", tl)
	}
}

func TestHealthLimitFailsTheStart(t *testing.T) {
	r := newRig(t, func(c *Config) { c.HealthLimit = 300 * time.Millisecond })
	r.add(t, "slow", 0, "--delay", "1h")
	if err := r.m.Start(context.Background(), "slow"); err != nil {
		t.Fatal(err)
	}
	a := r.wait(t, "slow", gen.Failed)
	if !strings.Contains(*a.Message, "not ready after") {
		t.Fatalf("message %v", *a.Message)
	}
}

func TestDirectPortBusyAndStopWhileStarting(t *testing.T) {
	r := newRig(t)
	holder, err := proc.Start(proc.Spec{Path: testutil.TestApp(t), Args: []string{"--port", "0"}, Env: os.Environ(),
		Stdout: io.Discard, Stderr: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Stop(time.Second)
	ln := freeListener(t)
	port := ln.port
	defer ln.close()
	r.add(t, "direct", port)
	if err := r.m.Start(context.Background(), "direct"); err != nil {
		t.Fatal(err)
	}
	a := r.wait(t, "direct", gen.Failed)
	if !strings.Contains(*a.Message, "in use") || *a.Address != "http://127.0.0.1:"+itoa(port) {
		t.Fatalf("busy %+v", a)
	}

	r.add(t, "later", 0, "--delay", "1h")
	if err := r.m.Start(context.Background(), "later"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Stop(context.Background(), "later"); err != nil {
		t.Fatal(err)
	}
	// A second stop is harmless: it is ignored, or the start has already ended.
	if err := r.m.Stop(context.Background(), "later"); err != nil && !errors.Is(err, ErrNotRunning) {
		t.Fatalf("second stop: %v", err)
	}
	r.wait(t, "later", gen.Stopped)
}

func TestClearLogsAndSnapshot(t *testing.T) {
	r := newRig(t)
	r.add(t, "app", 0, "--exit", "0")
	ctx := context.Background()
	if err := r.m.Start(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	a := r.wait(t, "app", gen.Stopped)
	if a.ExitCode == nil || *a.ExitCode != 0 {
		t.Fatalf("clean exit %+v", a)
	}
	r.m.logsOf("app").takePending() // the flush a panel would have received
	ev, payload, ok := r.m.LogSnapshot("app")
	if !ok || ev != "log" || len(payload.(map[string]any)["lines"].([]string)) == 0 {
		t.Fatalf("snapshot %v %v", ev, payload)
	}
	if _, _, ok := r.m.LogSnapshot("ghost"); ok {
		t.Fatal("snapshot of unknown app")
	}
	if err := r.m.ClearLogs(ctx, "app"); err != nil {
		t.Fatal(err)
	}
	if l, _ := r.m.Logs(ctx, "app"); len(l) != 0 {
		t.Fatalf("after clear %v", l)
	}
	for _, f := range []func() error{
		func() error { _, err := r.m.Logs(ctx, "ghost"); return err },
		func() error { return r.m.ClearLogs(ctx, "ghost") },
		func() error { _, err := r.m.Runs(ctx, "ghost"); return err },
		func() error { return r.m.Restart(ctx, "ghost") },
		func() error { return r.m.Stop(ctx, "ghost") },
	} {
		if err := f(); !errors.Is(err, ErrUnknownApp) {
			t.Fatalf("unknown app: %v", err)
		}
	}
}

func TestOrphansFromAnEarlierRun(t *testing.T) {
	data := t.TempDir()
	db, err := store.Open(filepath.Join(data, "data.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.RecordSeen(ctx, []store.SeenApp{{Folder: "left", ID: "left"}, {Folder: "gone", ID: "gone"}}); err != nil {
		t.Fatal(err)
	}
	p, err := proc.Start(proc.Spec{Path: testutil.TestApp(t), Args: []string{"--sleep"}, Env: os.Environ(), Stdout: io.Discard, Stderr: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop(time.Second)
	if _, err := db.InsertRun(ctx, store.Run{Folder: "left", PID: p.PID, Group: p.Group, ProcStartTime: p.StartTime, StartedAt: time.Now(), Mode: "desktop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRun(ctx, store.Run{Folder: "gone", PID: 999999, ProcStartTime: 1, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, Config{Store: db, Publisher: &recorder{}, Topics: &topics{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Clock: time.Now, Tools: fakeTools{}, Git: fakeGit{}, DataDir: data, StopGrace: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	o := m.Orphans()
	if len(o) != 1 || o[0].Folder != "left" || o[0].Pid != p.PID || o[0].Mode == nil || *o[0].Mode != gen.Desktop {
		t.Fatalf("orphans %+v", o)
	}
	if open, _ := db.OpenRuns(ctx); len(open) != 1 {
		t.Fatalf("the gone run must be closed: %d open", len(open))
	}
	if err := m.StopOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("orphan survived")
	}
	if open, _ := db.OpenRuns(ctx); len(open) != 0 || len(m.Orphans()) != 0 {
		t.Fatal("orphan run still open")
	}
}

func TestAppEnvDropsHomeBaseVariables(t *testing.T) {
	base := []string{"PATH=/bin", "HOMEBASE_GIT_TOKEN=x", "homebase_url=y", "HOMEBASE_HUB_TOKEN=old", "HOMEBASE=0", "HOMEBASEX=1"}
	got := appEnv(base, "http://a.localhost:4300", "", false)
	want := "PATH=/bin HOMEBASEX=1 HOMEBASE=1 HOMEBASE_URL=http://a.localhost:4300"
	if strings.Join(got, " ") != want {
		t.Fatalf("%v", got)
	}
	got = appEnv(base, "http://a.localhost:4300", "tok", false)
	want += " HOMEBASE_HUB_URL=http://127.0.0.1:4300/hub/v1 HOMEBASE_HUB_TOKEN=tok"
	if strings.Join(got, " ") != want {
		t.Fatalf("%v", got)
	}
}

// A folder whose homebase.json breaks (or whose id is claimed by another folder) while the app
// runs must not panic the manager or make the app impossible to stop.
func TestBusyAppSurvivesBrokenManifestAndDuplicateID(t *testing.T) {
	r := newRig(t)
	r.add(t, "web", 0)
	ctx := context.Background()
	if err := r.m.Start(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Running)

	r.m.Change(registry.Entry{Folder: "web", HasManifest: true, Err: &manifest.Error{Field: "start", Code: "bad", Message: "bad"}}, true)
	dup := entry("other", "web")
	r.m.Change(dup, true)
	if names := r.m.Running(); len(names) != 1 || names[0] != "App web" {
		t.Fatalf("running %v", names)
	}
	if rt := r.m.Route("web"); !rt.Known || rt.Name != "App web" {
		t.Fatalf("route %+v", rt)
	}
	if err := r.m.Stop(ctx, "web"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	r.wait(t, "web", gen.Invalid)
}

func TestStopAllStopsAppWithBrokenManifest(t *testing.T) {
	r := newRig(t)
	r.add(t, "web", 0)
	ctx := context.Background()
	if err := r.m.Start(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Running)
	r.m.Change(registry.Entry{Folder: "web", HasManifest: true, Err: &manifest.Error{Field: "start", Code: "bad", Message: "bad"}}, true)
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r.m.StopAll(sctx)
	if sctx.Err() != nil {
		t.Fatal("StopAll did not finish")
	}
	if names := r.m.Running(); len(names) != 0 {
		t.Fatalf("still running %v", names)
	}
}

// Stop during an update cancels the context; the git write that is already underway must not see
// it, or killing git would leave index.lock behind.
type ffGit struct {
	fakeGit
	cancel     func()
	writeCtxOK bool
}

func (g *ffGit) Fetch(context.Context, string, string) (update.FetchResult, error) {
	return update.FetchOK, nil
}
func (g *ffGit) State(context.Context, string, string) (update.State, error) {
	return update.State{Clean: true, Branch: "main", Target: "main", Behind: 1}, nil
}
func (g *ffGit) FastForward(ctx context.Context, _, _ string) error {
	g.cancel() // Stop arrives while git runs
	g.writeCtxOK = ctx.Err() == nil
	return nil
}

func TestStopDuringUpdateDoesNotCancelGitWrite(t *testing.T) {
	g := &ffGit{}
	r := newRig(t, func(c *Config) { c.Git = g })
	r.add(t, "web", 0)
	ctx, cancel := context.WithCancel(context.Background())
	g.cancel = cancel
	r.m.mu.Lock()
	a := r.m.apps["web"]
	a.run = &run{man: a.entry.Manifest, cancel: cancel, done: make(chan struct{})}
	r.m.mu.Unlock()
	_, err := r.m.runUpdate(ctx, "web", t.TempDir(), "main", "")
	r.m.mu.Lock()
	a.run = nil
	r.m.mu.Unlock()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if !g.writeCtxOK {
		t.Fatal("FastForward saw the cancelled context")
	}
}
