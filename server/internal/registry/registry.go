// Package registry watches the apps folder and keeps the list of app folders in memory. Each
// folder is read once when it appears or its homebase.json changes (TECH_SPEC 5.1). It never runs
// anything from a folder.
package registry

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sync/errgroup"

	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
)

// Debounce is how long a folder must be quiet before it is read, so a clone in progress is read
// once, when it ends.
const Debounce = time.Second

// TempDir is where clones in progress live; it and every dot folder are ignored.
const TempDir = ".homebase-tmp"

// CodeNotAClone marks a folder with homebase.json but no .git.
const CodeNotAClone = "not_a_clone"

// Entry is what discovery knows about one folder.
type Entry struct {
	Folder string
	Dir    string
	// Manifest is set when homebase.json exists and is valid.
	Manifest *manifest.Manifest
	// Err is set when homebase.json exists but is invalid, or the folder is not a clone.
	Err *manifest.Error
	// HasManifest is false for a folder that is "Not set up".
	HasManifest bool
	Origin      string
}

// Equal reports whether two entries describe the same folder state.
func (e Entry) Equal(o Entry) bool {
	if e.Folder != o.Folder || e.Dir != o.Dir || e.HasManifest != o.HasManifest || e.Origin != o.Origin {
		return false
	}
	if (e.Err == nil) != (o.Err == nil) || (e.Err != nil && *e.Err != *o.Err) {
		return false
	}
	if (e.Manifest == nil) != (o.Manifest == nil) {
		return false
	}
	return e.Manifest == nil || manifestEqual(*e.Manifest, *o.Manifest)
}

func manifestEqual(a, b manifest.Manifest) bool {
	if a.ID != b.ID || a.Name != b.Name || a.Branch != b.Branch || a.Health != b.Health || a.Port != b.Port ||
		strings.Join(a.Start.Unix, "\x00") != strings.Join(b.Start.Unix, "\x00") ||
		strings.Join(a.Start.Windows, "\x00") != strings.Join(b.Start.Windows, "\x00") || len(a.Requires) != len(b.Requires) {
		return false
	}
	for i := range a.Requires {
		if a.Requires[i] != b.Requires[i] {
			return false
		}
	}
	return true
}

// Listener receives changes. Replace carries the full set after a rescan; Change carries one
// folder, with present false when it was removed.
type Listener interface {
	Replace(dir string, entries []Entry)
	Change(e Entry, present bool)
}

// OriginFunc reads a clone's origin URL.
type OriginFunc func(ctx context.Context, dir string) (string, error)

// Registry watches one apps folder.
type Registry struct {
	origin   OriginFunc
	listener Listener
	log      *slog.Logger
	debounce time.Duration

	mu      sync.Mutex
	dir     string
	entries map[string]Entry
	timers  map[string]*time.Timer
	watcher *fsnotify.Watcher
	ctx     context.Context
	closed  bool
	work    sync.WaitGroup // scans and timer reads that may still call the listener
}

// New returns a registry. Call Start to scan and watch.
func New(origin OriginFunc, listener Listener, log *slog.Logger) *Registry {
	return &Registry{origin: origin, listener: listener, log: log, debounce: Debounce,
		entries: map[string]Entry{}, timers: map[string]*time.Timer{}}
}

// enter registers one piece of work that calls the listener; false once the registry is closed.
func (r *Registry) enter() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.work.Add(1)
	return true
}

// Close stops the timers and waits for reads in flight, so nothing reaches the listener (and the
// database behind it) afterwards. Call it before the database is closed.
func (r *Registry) Close() {
	r.mu.Lock()
	r.closed = true
	for _, t := range r.timers {
		t.Stop()
	}
	clear(r.timers)
	r.mu.Unlock()
	r.work.Wait()
}

// SetDebounce changes the quiet period, for tests.
func (r *Registry) SetDebounce(d time.Duration) { r.debounce = d }

// Start creates dir when missing, scans it and watches it until ctx ends.
func (r *Registry) Start(ctx context.Context, dir string) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.watcher, r.ctx = w, ctx
	r.mu.Unlock()
	if err := r.SetDir(dir); err != nil {
		_ = w.Close()
		return err
	}
	go r.loop(ctx, w)
	return nil
}

// Dir is the folder being watched.
func (r *Registry) Dir() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dir
}

// SetDir switches to another apps folder: it creates it when missing and rescans.
func (r *Registry) SetDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	r.mu.Lock()
	old := r.dir
	r.dir = dir
	for _, t := range r.timers {
		t.Stop()
	}
	clear(r.timers)
	w := r.watcher
	r.mu.Unlock()
	if w != nil {
		for _, p := range w.WatchList() {
			_ = w.Remove(p)
		}
		if err := w.Add(dir); err != nil {
			r.mu.Lock()
			r.dir = old
			r.mu.Unlock()
			return err
		}
	}
	r.Rescan()
	return nil
}

// Rescan reads every folder again and replaces the list.
func (r *Registry) Rescan() {
	if !r.enter() {
		return
	}
	defer r.work.Done()
	r.mu.Lock()
	dir, ctx, w := r.dir, r.ctx, r.watcher
	r.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	names, err := listFolders(dir)
	if err != nil {
		r.log.Error("read apps folder", "dir", dir, "err", err)
	}
	entries := make([]Entry, len(names))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(4)
	for i, name := range names {
		if w != nil {
			_ = w.Add(filepath.Join(dir, name))
		}
		g.Go(func() error {
			entries[i] = r.read(gctx, dir, name)
			return nil
		})
	}
	_ = g.Wait()
	r.mu.Lock()
	if r.dir != dir {
		r.mu.Unlock()
		return // switched again meanwhile; that scan wins
	}
	clear(r.entries)
	for _, e := range entries {
		r.entries[e.Folder] = e
	}
	r.mu.Unlock()
	r.listener.Replace(dir, entries)
}

// Entries returns the current list sorted by folder.
func (r *Registry) Entries() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Entry, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Folder < out[j].Folder })
	return out
}

// Reload reads one folder now, for example after an update changed its homebase.json, and
// reports the change to the listener.
func (r *Registry) Reload(ctx context.Context, folder string) (Entry, bool) {
	r.mu.Lock()
	dir := r.dir
	r.mu.Unlock()
	return r.refresh(ctx, dir, folder)
}

func (r *Registry) refresh(ctx context.Context, dir, folder string) (Entry, bool) {
	info, err := os.Stat(filepath.Join(dir, folder))
	present := err == nil && info.IsDir()
	var e Entry
	if present {
		e = r.read(ctx, dir, folder)
	}
	r.mu.Lock()
	if r.dir != dir {
		r.mu.Unlock()
		return e, false
	}
	old, had := r.entries[folder]
	switch {
	case present && had && old.Equal(e):
		r.mu.Unlock()
		return e, true
	case present:
		r.entries[folder] = e
	case had:
		delete(r.entries, folder)
	default:
		r.mu.Unlock()
		return e, false
	}
	w := r.watcher
	r.mu.Unlock()
	if present && !had && w != nil {
		_ = w.Add(filepath.Join(dir, folder))
	}
	if present || had {
		r.listener.Change(Entry{Folder: folder, Dir: filepath.Join(dir, folder), Manifest: e.Manifest, Err: e.Err,
			HasManifest: e.HasManifest, Origin: e.Origin}, present)
	}
	return e, present
}

func (r *Registry) loop(ctx context.Context, w *fsnotify.Watcher) {
	defer func() { _ = w.Close() }()
	for {
		select {
		case <-ctx.Done():
			r.mu.Lock()
			for _, t := range r.timers {
				t.Stop()
			}
			r.mu.Unlock()
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			r.onEvent(ev)
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				r.log.Warn("apps folder watcher overflow, rescanning")
				go r.Rescan() //nolint:gosec // Rescan uses the watcher context stored by Start
				continue
			}
			r.log.Warn("apps folder watcher", "err", err)
		}
	}
}

// onEvent maps a file system event to the app folder it concerns and schedules one read of that
// folder after the quiet period. Inside an app root only homebase.json and .git matter, so build
// output written next to them never causes a read.
func (r *Registry) onEvent(ev fsnotify.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rel, err := filepath.Rel(r.dir, ev.Name)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	folder := parts[0]
	if strings.HasPrefix(folder, ".") {
		return
	}
	if len(parts) == 2 && parts[1] != manifest.FileName && parts[1] != ".git" {
		return
	}
	if len(parts) > 2 {
		return
	}
	if t, ok := r.timers[folder]; ok {
		t.Reset(r.debounce)
		return
	}
	dir, ctx := r.dir, r.ctx
	r.timers[folder] = time.AfterFunc(r.debounce, func() {
		r.mu.Lock()
		delete(r.timers, folder)
		current, closed := r.dir, r.closed
		if !closed {
			r.work.Add(1)
		}
		r.mu.Unlock()
		if closed {
			return
		}
		defer r.work.Done()
		if current == dir && ctx.Err() == nil {
			r.refresh(ctx, dir, folder)
		}
	})
}

func listFolders(dir string) ([]string, error) {
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, it := range items {
		if it.IsDir() && !strings.HasPrefix(it.Name(), ".") {
			out = append(out, it.Name())
		}
	}
	return out, nil
}

// read reads one folder: .git present, homebase.json parsed and validated, origin read.
func (r *Registry) read(ctx context.Context, dir, folder string) Entry {
	root := filepath.Join(dir, folder)
	e := Entry{Folder: folder, Dir: root}
	data, err := readLimited(filepath.Join(root, manifest.FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return e
	}
	e.HasManifest = true
	if err != nil {
		e.Err = &manifest.Error{Code: manifest.CodeSyntax, Message: "cannot be read: " + err.Error()}
		return e
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		e.Err = &manifest.Error{Field: ".git", Code: CodeNotAClone, Message: "the folder is not a git clone"}
		return e
	}
	m, perr := manifest.Parse(data)
	if perr != nil {
		e.Err = perr
	} else {
		e.Manifest = &m
	}
	if origin, err := r.origin(ctx, root); err == nil {
		e.Origin = origin
	} else {
		r.log.Warn("read origin", "folder", folder, "err", err)
	}
	return e
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // path inside the apps folder
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, manifest.MaxSize+1))
}
