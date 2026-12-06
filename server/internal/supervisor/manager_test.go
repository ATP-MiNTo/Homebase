package supervisor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
	"github.com/ATP-MiNTo/HomeBase/server/internal/registry"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

type recorder struct {
	mu     sync.Mutex
	events []string
	last   any
}

func (r *recorder) Publish(event string, payload any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
	r.last = payload
	return nil
}

func clock() time.Time { return time.Unix(1_800_000_000, 0) }

func newManager(t *testing.T) (*Manager, *store.Store, *recorder) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "data.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	rec := &recorder{}
	m, err := New(context.Background(), Config{Store: db, Publisher: rec, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Clock: clock, GOOS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	return m, db, rec
}

func entry(folder, id string) registry.Entry {
	return registry.Entry{Folder: folder, HasManifest: true, Origin: "https://github.com/o/" + folder + ".git",
		Manifest: &manifest.Manifest{Protocol: 1, ID: id, Name: "App " + id, Branch: "main", Health: "/",
			Start: manifest.Start{Unix: []string{"./run.sh"}, Windows: []string{"run.cmd"}}}}
}

func states(l gen.AppList) map[string]gen.AppState {
	out := map[string]gen.AppState{}
	for _, a := range l.Apps {
		out[a.Folder] = a.State
	}
	return out
}

func TestListStatesAndApproval(t *testing.T) {
	m, db, rec := newManager(t)
	ctx := context.Background()
	bad := registry.Entry{Folder: "bad", HasManifest: true, Err: &manifest.Error{Field: "id", Code: manifest.CodeID, Message: "bad id"}}
	m.Replace("/apps", []registry.Entry{entry("one", "one"), entry("dup1", "dup"), entry("dup2", "dup"), {Folder: "plain"}, bad})

	l := m.List()
	want := map[string]gen.AppState{"one": gen.NeedsApproval, "dup1": gen.DuplicateId, "dup2": gen.DuplicateId, "plain": gen.NotSetUp, "bad": gen.Invalid}
	for f, s := range want {
		if states(l)[f] != s {
			t.Errorf("%s: %s, want %s", f, states(l)[f], s)
		}
	}
	if l.Version != 1 || l.AppsDir != "/apps" || rec.events[0] != events.Apps {
		t.Fatalf("version %d dir %s events %v", l.Version, l.AppsDir, rec.events)
	}
	if l.Apps[0].Folder != "bad" || l.Apps[0].ManifestError.Code != manifest.CodeID {
		t.Fatalf("sorted with error: %+v", l.Apps[0])
	}

	one := l.Apps[3]
	if one.Folder != "one" || *one.Address != "http://one.localhost:4300" || (*one.Command)[0] != "./run.sh" || *one.Direct {
		t.Fatalf("view %+v", one)
	}
	if err := m.Approve(ctx, "one", "stale"); !errors.Is(err, ErrFingerprint) {
		t.Fatalf("stale fingerprint: %v", err)
	}
	if err := m.Approve(ctx, "dup", *one.Fingerprint); !errors.Is(err, ErrDuplicateID) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := m.Approve(ctx, "nope", ""); !errors.Is(err, ErrUnknownApp) {
		t.Fatalf("unknown: %v", err)
	}
	if err := m.Approve(ctx, "one", *one.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if states(m.List())["one"] != gen.Stopped || rec.events[len(rec.events)-1] != events.AppStatus {
		t.Fatalf("after approve %v %v", states(m.List()), rec.events)
	}
	rows, _ := db.LoadApps(ctx)
	if rows["one"].ApprovedFingerprint != *one.Fingerprint {
		t.Fatal("approval not stored")
	}

	// A changed start command asks again, and says it changed.
	changed := entry("one", "one")
	changed.Manifest.Start.Unix = []string{"./other.sh"}
	m.Change(changed, true)
	var v gen.App
	for _, a := range m.List().Apps {
		if a.Folder == "one" {
			v = a
		}
	}
	if v.State != gen.NeedsApproval || v.ApprovalChanged == nil || !*v.ApprovalChanged {
		t.Fatalf("changed %+v", v)
	}

	if err := m.ForgetApproval(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	rows, _ = db.LoadApps(ctx)
	if rows["one"].ApprovedFingerprint != "" {
		t.Fatal("approval kept")
	}
	if err := m.ForgetApproval(ctx, "nope"); !errors.Is(err, ErrUnknownApp) {
		t.Fatal(err)
	}

	m.Change(registry.Entry{Folder: "plain"}, false)
	if _, ok := states(m.List())["plain"]; ok {
		t.Fatal("removed folder still listed")
	}
	if m.Version() != m.List().Version {
		t.Fatal("version")
	}
}

func TestApprovalSurvivesRestartAndDirectPort(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "data.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	cfg := Config{Store: db, Publisher: &recorder{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Clock: clock, GOOS: "windows"}
	m, _ := New(ctx, cfg)
	e := entry("web", "web")
	e.Manifest.Port = 5173
	m.Replace("/apps", []registry.Entry{e})
	a := m.List().Apps[0]
	if *a.Address != "http://127.0.0.1:5173" || !*a.Direct || *a.Port != 5173 || (*a.Command)[0] != "run.cmd" {
		t.Fatalf("direct view %+v", a)
	}
	if err := m.Approve(ctx, "web", *a.Fingerprint); err != nil {
		t.Fatal(err)
	}
	m2, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	m2.Replace("/apps", []registry.Entry{e})
	if m2.List().Apps[0].State != gen.Stopped {
		t.Fatal("approval lost after restart")
	}
}

func TestRevealRunsFileManager(t *testing.T) {
	m, _, _ := newManager(t)
	var got []string
	m.cfg.Run = func(c *exec.Cmd) error { got = c.Args; return nil }
	m.Replace(filepath.FromSlash("/apps"), []registry.Entry{entry("one", "one")})
	if err := m.Reveal(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "xdg-open" || got[1] != filepath.Join(filepath.FromSlash("/apps"), "one") {
		t.Fatalf("args %v", got)
	}
	if err := m.Reveal(context.Background(), "nope"); !errors.Is(err, ErrUnknownApp) {
		t.Fatal(err)
	}
	for goos, exe := range map[string]string{"darwin": "open", "windows": "explorer.exe"} {
		c, err := RevealCommand(goos, "x")
		if err != nil || filepath.Base(c.Args[0]) != exe {
			t.Fatalf("%s: %v %v", goos, c, err)
		}
	}
	if _, err := RevealCommand("plan9", "x"); err == nil {
		t.Fatal("unsupported OS")
	}
}

func TestETag(t *testing.T) {
	if ETag(7) != `"v7"` {
		t.Fatal(ETag(7))
	}
}
