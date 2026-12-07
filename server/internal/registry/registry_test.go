package registry

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

const good = `{"protocol":1,"id":"app","name":"App","branch":"main","start":{"unix":["sh"],"windows":["cmd"]}}`

type rec struct {
	mu       sync.Mutex
	replaced [][]Entry
	changes  []Entry
	present  []bool
	ch       chan struct{}
}

func newRec() *rec { return &rec{ch: make(chan struct{}, 64)} }

func (r *rec) Replace(_ string, e []Entry) {
	r.mu.Lock()
	r.replaced = append(r.replaced, e)
	r.mu.Unlock()
	r.ch <- struct{}{}
}

func (r *rec) Change(e Entry, present bool) {
	r.mu.Lock()
	r.changes = append(r.changes, e)
	r.present = append(r.present, present)
	r.mu.Unlock()
	r.ch <- struct{}{}
}

func (r *rec) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.ch:
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
}

func (r *rec) last() (Entry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.changes[len(r.changes)-1], r.present[len(r.present)-1]
}

func origins(calls *int) OriginFunc {
	var mu sync.Mutex
	return func(context.Context, string) (string, error) {
		mu.Lock()
		*calls++
		mu.Unlock()
		return "https://github.com/o/app.git", nil
	}
}

func mkApp(t *testing.T, dir, name, manifestJSON string, git bool) {
	t.Helper()
	root := filepath.Join(dir, name)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if git {
		_ = os.Mkdir(filepath.Join(root, ".git"), 0o700)
	}
	if manifestJSON != "" {
		if err := os.WriteFile(filepath.Join(root, manifest.FileName), []byte(manifestJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScanKinds(t *testing.T) {
	dir := t.TempDir()
	mkApp(t, dir, "good", good, true)
	mkApp(t, dir, "bad", `{"protocol":2}`, true)
	mkApp(t, dir, "plain", "", true)
	mkApp(t, dir, "noclone", good, false)
	mkApp(t, dir, ".homebase-tmp", good, true)
	calls := 0
	r := newRec()
	reg := New(origins(&calls), r, discard)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := reg.Start(ctx, dir); err != nil {
		t.Fatal(err)
	}
	r.wait(t)
	got := map[string]Entry{}
	for _, e := range r.replaced[0] {
		got[e.Folder] = e
	}
	if len(got) != 4 {
		t.Fatalf("%v", got)
	}
	if e := got["good"]; e.Manifest == nil || e.Manifest.ID != "app" || e.Origin == "" || e.Err != nil {
		t.Fatalf("good %+v", e)
	}
	if e := got["bad"]; e.Manifest != nil || e.Err == nil || e.Err.Field != "protocol" {
		t.Fatalf("bad %+v", e)
	}
	if e := got["plain"]; e.HasManifest || e.Err != nil {
		t.Fatalf("plain %+v", e)
	}
	if e := got["noclone"]; e.Err == nil || e.Err.Code != CodeNotAClone {
		t.Fatalf("noclone %+v", e)
	}
	// Only the two clones with a manifest read their origin; plain folders and non-clones do not.
	if calls != 2 {
		t.Fatalf("origin read %d times", calls)
	}
	if len(reg.Entries()) != 4 || reg.Dir() != dir {
		t.Fatal("Entries")
	}
}

func TestWatchDebouncesAndIgnoresBuildOutput(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	r := newRec()
	reg := New(origins(&calls), r, discard)
	reg.SetDebounce(150 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := reg.Start(ctx, dir); err != nil {
		t.Fatal(err)
	}
	r.wait(t)

	// A clone in progress: many writes, then quiet. One read.
	mkApp(t, dir, "new", "", true)
	for i := range 5 {
		_ = os.WriteFile(filepath.Join(dir, "new", "f"+string(rune('a'+i))), []byte("x"), 0o600)
	}
	_ = os.WriteFile(filepath.Join(dir, "new", manifest.FileName), []byte(good), 0o600)
	r.wait(t)
	if e, present := r.last(); !present || e.Folder != "new" || e.Manifest == nil {
		t.Fatalf("%+v %v", e, present)
	}
	if calls != 1 {
		t.Fatalf("origin read %d times", calls)
	}

	// Build output inside the app root does not cause a read.
	_ = os.Mkdir(filepath.Join(dir, "new", "dist"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "new", "dist", "x.js"), []byte("x"), 0o600)
	select {
	case <-r.ch:
		t.Fatal("build output caused a change")
	case <-time.After(500 * time.Millisecond):
	}

	// A manifest change is read.
	_ = os.WriteFile(filepath.Join(dir, "new", manifest.FileName), []byte(`{"protocol":1}`), 0o600)
	r.wait(t)
	if e, _ := r.last(); e.Err == nil {
		t.Fatal("changed manifest not read")
	}

	// Removing the folder removes the app.
	if err := os.RemoveAll(filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}
	r.wait(t)
	if e, present := r.last(); present || e.Folder != "new" {
		t.Fatalf("%+v %v", e, present)
	}
}

func TestReloadAndSetDir(t *testing.T) {
	dir := t.TempDir()
	mkApp(t, dir, "a", good, true)
	calls := 0
	r := newRec()
	reg := New(origins(&calls), r, discard)
	reg.SetDebounce(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := reg.Start(ctx, dir); err != nil {
		t.Fatal(err)
	}
	r.wait(t)
	// Unchanged: no listener call.
	if _, ok := reg.Reload(ctx, "a"); !ok {
		t.Fatal("reload")
	}
	select {
	case <-r.ch:
		t.Fatal("unchanged reload reported a change")
	default:
	}
	_ = os.WriteFile(filepath.Join(dir, "a", manifest.FileName), []byte(`{"protocol":1}`), 0o600)
	if e, _ := reg.Reload(ctx, "a"); e.Err == nil {
		t.Fatal("reload missed the change")
	}
	r.wait(t)
	if _, ok := reg.Reload(ctx, "missing"); ok {
		t.Fatal("missing folder reported present")
	}

	other := filepath.Join(t.TempDir(), "apps2")
	if err := reg.SetDir(other); err != nil {
		t.Fatal(err)
	}
	r.wait(t)
	if len(reg.Entries()) != 0 || reg.Dir() != other {
		t.Fatal("SetDir")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("not created")
	}
}

func TestEntryEqual(t *testing.T) {
	m1, _ := manifest.Parse([]byte(good))
	m2 := m1
	m2.Start.Unix = []string{"bash"}
	a := Entry{Folder: "a", Manifest: &m1}
	if !a.Equal(Entry{Folder: "a", Manifest: &m1}) || a.Equal(Entry{Folder: "a", Manifest: &m2}) || a.Equal(Entry{Folder: "a"}) ||
		a.Equal(Entry{Folder: "a", Manifest: &m1, Err: &manifest.Error{}}) || a.Equal(Entry{Folder: "a", Manifest: &m1, Origin: "x"}) {
		t.Fatal("Equal")
	}
	e1 := Entry{Folder: "a", Err: &manifest.Error{Code: "x"}}
	if !e1.Equal(Entry{Folder: "a", Err: &manifest.Error{Code: "x"}}) || e1.Equal(Entry{Folder: "a", Err: &manifest.Error{Code: "y"}}) {
		t.Fatal("Equal errors")
	}
}

// After Close no timer read reaches the listener, and Close waits for one in flight.
func TestCloseStopsTimersAndWaits(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	r := newRec()
	reg := New(origins(&calls), r, discard)
	reg.SetDebounce(100 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := reg.Start(ctx, dir); err != nil {
		t.Fatal(err)
	}
	r.wait(t)
	mkApp(t, dir, "late", good, true)
	time.Sleep(30 * time.Millisecond) // the event has armed a timer
	reg.Close()
	time.Sleep(300 * time.Millisecond)
	r.mu.Lock()
	n := len(r.changes)
	r.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d changes after Close", n)
	}
	reg.Rescan() // refused after Close
	select {
	case <-r.ch:
		t.Fatal("Rescan reached the listener after Close")
	default:
	}
}
