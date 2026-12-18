// Package supervisor owns the app list and each app's lifecycle: approval, update, tool check,
// port, start, health, logs and stop. Only it and package proc start or stop app processes.
package supervisor

import (
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/approval"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxyrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/registry"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/tools"
	"github.com/ATP-MiNTo/HomeBase/server/internal/update"
)

// Errors returned to the API.
var (
	ErrUnknownApp       = errors.New("no app with this id")
	ErrManifestInvalid  = errors.New("the app's homebase.json is invalid")
	ErrDuplicateID      = errors.New("another app has the same id")
	ErrFingerprint      = errors.New("the app changed since it was shown; review it again")
	ErrApprovalRequired = errors.New("the app needs approval before it runs")
	ErrBusy             = errors.New("the app is busy")
	ErrNotRunning       = errors.New("the app is not running")
	ErrNoLastGood       = errors.New("there is no last working version")
	ErrLocalChanges     = errors.New("the app folder has local changes")

	// ErrInstalling is what Stop and Restart answer while an install is pending or running. It is
	// the same value RequestSelfUpdate returns for a second request (see package hubrules).
	ErrInstalling = hubrules.ErrUpdateInProgress
)

// Store is what the manager keeps in SQLite.
type Store interface {
	LoadApps(ctx context.Context) (map[string]store.App, error)
	RecordSeen(ctx context.Context, seen []store.SeenApp) error
	Approve(ctx context.Context, folder, fingerprint string) error
	ForgetApproval(ctx context.Context, folder string) error
	SetLastGood(ctx context.Context, folder, commit string) error
	SetRollback(ctx context.Context, folder, commit string) error
	InsertRun(ctx context.Context, r store.Run) (int64, error)
	MarkReady(ctx context.Context, id int64, at time.Time) error
	EndRun(ctx context.Context, id int64, at time.Time, code *int) error
	EndRuns(ctx context.Context, ids []int64, at time.Time) error
	ListRuns(ctx context.Context, folder string) ([]store.Run, error)
	OpenRuns(ctx context.Context) ([]store.Run, error)
	LatestRuns(ctx context.Context) (map[string]store.Run, error)
}

// Topics sends log lines to the tabs that opened an app's log.
type Topics interface {
	HasTopic(topic string) bool
	PublishTopic(topic, event string, payload any) error
}

// Tools checks an app's requires.
type Tools interface {
	Check(ctx context.Context, reqs []manifest.Requirement) error
	List(ctx context.Context) []tools.Info
}

// Git reads and updates the repository of an app.
type Git interface {
	Head(ctx context.Context, dir string) (string, error)
	Fetch(ctx context.Context, dir, branch string) (update.FetchResult, error)
	State(ctx context.Context, dir, target string) (update.State, error)
	Clean(ctx context.Context, dir string) (bool, error)
	FastForward(ctx context.Context, dir, branch string) error
	Checkout(ctx context.Context, dir, branch string) error
	CheckoutDetach(ctx context.Context, dir, commit string) error
}

// Reloader reads one app folder again after an update and reports it through Change.
type Reloader func(ctx context.Context, folder string) (registry.Entry, bool)

// Publisher sends SSE events.
type Publisher interface {
	Publish(event string, payload any) error
}

// TokenIssuer gives each run of an app its own notification hub token (package hub). The token
// is for that run only: it is revoked when the run ends.
type TokenIssuer interface {
	Issue(appID string) string
	Revoke(appID string)
}

// Observer is told when an app becomes ready and when its run ends. Calls come from the
// supervisor's goroutines, never while the manager's lock is held, but they must not block: the
// next state change waits for them.
type Observer interface {
	AppRunning(id string)
	AppStopped(id string)
}

// Config holds what the manager needs.
type Config struct {
	Store     Store
	Publisher Publisher
	Log       *slog.Logger
	Clock     func() time.Time
	// GOOS picks the start command; runtime.GOOS when empty.
	GOOS string
	// Run starts helper commands such as the file manager; nil starts them for real.
	Run func(*exec.Cmd) error

	Topics Topics
	Tools  Tools
	Git    Git
	// Tokens issues the hub token an app gets in its environment; nil gives apps none.
	Tokens TokenIssuer
	// Reload reads a folder again after git changed it; set with SetReloader.
	Reload Reloader
	// DataDir holds logs/<id>/last.log.
	DataDir string
	// Desktop is what the desktop build resolver reads from the machine; the zero value reads the
	// real environment.
	Desktop DesktopEnv

	HealthInterval, HealthTimeout, HealthLimit, StopGrace time.Duration
	// InstallLimit bounds an install run and is the pause between two of them for one app;
	// InstallLimit (10 minutes) when zero.
	InstallLimit time.Duration
}

// Manager is the in-memory app list, the only source of GET /api/apps.
type Manager struct {
	cfg Config
	ctx context.Context //nolint:containedctx // the lifetime of every start
	wg  sync.WaitGroup

	logsMu sync.Mutex
	logs   map[string]*logBuffer // by app id

	orphans []store.Run
	modes   map[string]runMode // mode of each folder's latest stored run, read at load, used once

	mu       sync.Mutex
	observer Observer
	appsDir  string
	apps     map[string]*app // by folder
	rows     map[string]store.App
	version  int64
	// installs holds when an install run last started, by app id, for the cooldown.
	installs map[string]time.Time
}

type app struct {
	entry registry.Entry
	state gen.AppState // runtime state; list states are derived in view
	run   *run         // the current start, nil when stopped or failed

	message   string
	exitCode  *int
	lastLines []string
	update    gen.UpdateOutcome
	lastRun   string // commit of the last run
	// installing: an update install is pending (the app is being stopped for it) or running.
	installing bool
	// stayStopped is set by StopAll on an app that is installing: this one install ends in
	// Stopped and the app is not started again. endInstall reads and clears it, and a start clears
	// it too, so it never reaches a later install.
	stayStopped bool

	// desktopOK: the desktop build named in the manifest for this OS was found at the last scan,
	// folder change or Start. Kept here so the list never touches the file system.
	desktopOK bool
	lastMode  runMode // mode of the current or last run, "" before the first start
}

// New loads the stored apps once and returns the manager.
func New(ctx context.Context, cfg Config) (*Manager, error) {
	if cfg.GOOS == "" {
		cfg.GOOS = runtime.GOOS
	}
	for _, d := range []struct {
		v   *time.Duration
		def time.Duration
	}{{&cfg.HealthInterval, HealthInterval}, {&cfg.HealthTimeout, HealthTimeout}, {&cfg.HealthLimit, HealthLimit}, {&cfg.StopGrace, StopGrace}, {&cfg.InstallLimit, InstallLimit}} {
		if *d.v == 0 {
			*d.v = d.def
		}
	}
	rows, err := cfg.Store.LoadApps(ctx)
	if err != nil {
		return nil, err
	}
	// One read for every app: the mode of its latest run, so the card keeps saying "desktop" or
	// "source" after a restart of HomeBase.
	latest, err := cfg.Store.LatestRuns(ctx)
	if err != nil {
		return nil, err
	}
	modes := make(map[string]runMode, len(latest))
	for folder, r := range latest {
		if r.Mode == string(modeDesktop) || r.Mode == string(modeSource) {
			modes[folder] = runMode(r.Mode)
		}
	}
	m := &Manager{cfg: cfg, ctx: ctx, apps: map[string]*app{}, rows: rows, logs: map[string]*logBuffer{}, modes: modes,
		installs: map[string]time.Time{}}
	if err := m.scanOrphans(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

// SetReloader connects the registry, which is created after the manager.
func (m *Manager) SetReloader(r Reloader) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.Reload = r
}

// SetObserver sets who hears of apps becoming ready and ending; the notification hub, which is
// created after the manager.
func (m *Manager) SetObserver(o Observer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.observer = o
}

// Replace implements registry.Listener: the full list after a scan.
func (m *Manager) Replace(dir string, entries []registry.Entry) {
	desktop := m.probeEntries(entries)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appsDir = dir
	next := make(map[string]*app, len(entries))
	for _, e := range entries {
		a := m.apps[e.Folder]
		if a == nil {
			a = m.newApp(e.Folder)
		}
		a.entry = e
		a.desktopOK = desktop[e.Folder]
		next[e.Folder] = a
	}
	// A running app whose folder went away stays listed until it stops.
	for folder, a := range m.apps {
		if _, ok := next[folder]; !ok && a.busy() {
			next[folder] = a
		}
	}
	m.apps = next
	m.recordSeen(entries)
	m.bump(events.Apps, nil)
}

// Change implements registry.Listener: one folder appeared, changed or went away.
func (m *Manager) Change(e registry.Entry, present bool) {
	desktop := false
	if present {
		desktop = m.probeEntries([]registry.Entry{e})[e.Folder]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !present {
		if a, ok := m.apps[e.Folder]; ok && !a.busy() {
			delete(m.apps, e.Folder)
			m.bump(events.Apps, nil)
		}
		return
	}
	a, ok := m.apps[e.Folder]
	if !ok {
		a = m.newApp(e.Folder)
		m.apps[e.Folder] = a
	}
	a.entry = e
	a.desktopOK = desktop
	m.recordSeen([]registry.Entry{e})
	m.bump(events.Apps, nil)
}

// newApp makes the record of a folder seen for the first time in this run of HomeBase. It takes
// the mode of the folder's latest stored run, read once at load. The caller holds mu.
func (m *Manager) newApp(folder string) *app {
	a := &app{state: gen.Stopped, lastMode: m.modes[folder]}
	delete(m.modes, folder)
	return a
}

// probeEntries looks for the desktop build of each entry that names one for this OS. It does file
// system work, so it runs before the lock is taken, once per scan or folder change.
func (m *Manager) probeEntries(entries []registry.Entry) map[string]bool {
	out := map[string]bool{}
	for _, e := range entries {
		if e.Manifest != nil && e.Manifest.Desktop.For(m.cfg.GOOS) != "" {
			out[e.Folder] = m.probeDesktop(e.Manifest)
		}
	}
	return out
}

func (a *app) busy() bool { return a.run != nil }

// recordSeen stores new folders and id changes in one transaction. The caller holds mu.
func (m *Manager) recordSeen(entries []registry.Entry) {
	var seen []store.SeenApp
	for _, e := range entries {
		id := ""
		if e.Manifest != nil {
			id = e.Manifest.ID
		}
		row, ok := m.rows[e.Folder]
		if ok && row.ID == id {
			continue
		}
		seen = append(seen, store.SeenApp{Folder: e.Folder, ID: id})
		row.Folder, row.ID = e.Folder, id
		if !ok {
			row.FirstSeenAt = m.cfg.Clock()
		}
		m.rows[e.Folder] = row
	}
	if len(seen) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.cfg.Store.RecordSeen(ctx, seen); err != nil {
		m.cfg.Log.Error("record apps", "err", err)
	}
}

// bump raises the list version and publishes it: the whole list (apps) or one app (app-status).
// The caller holds mu, so versions go out in order.
func (m *Manager) bump(event string, a *app) {
	m.version++
	var err error
	if event == events.AppStatus && a != nil {
		err = m.cfg.Publisher.Publish(events.AppStatus, map[string]any{"version": m.version, "app": m.view(a, m.idCounts())})
	} else {
		err = m.cfg.Publisher.Publish(events.Apps, map[string]int64{"version": m.version})
	}
	if err != nil {
		m.cfg.Log.Error("publish", "err", err)
	}
}

// Version is the list version, the ETag of GET /api/apps.
func (m *Manager) Version() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

// List returns the app list. It is built from memory; nothing is read from disk or the database.
func (m *Manager) List() gen.AppList {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := m.idCounts()
	out := gen.AppList{Version: m.version, AppsDir: m.appsDir, Apps: make([]gen.App, 0, len(m.apps))}
	for _, a := range m.apps {
		out.Apps = append(out.Apps, m.view(a, counts))
	}
	sort.Slice(out.Apps, func(i, j int) bool { return out.Apps[i].Folder < out.Apps[j].Folder })
	return out
}

func (m *Manager) idCounts() map[string]int {
	counts := map[string]int{}
	for _, a := range m.apps {
		if a.entry.Manifest != nil {
			counts[a.entry.Manifest.ID]++
		}
	}
	return counts
}

func (m *Manager) command(a *app) []string {
	if a.entry.Manifest == nil {
		return nil
	}
	return a.entry.Manifest.Start.For(m.cfg.GOOS)
}

func (m *Manager) fingerprint(a *app) string {
	man := a.entry.Manifest
	if man == nil {
		return ""
	}
	folder := filepath.Join(m.appsDir, a.entry.Folder)
	if abs, err := filepath.Abs(folder); err == nil {
		folder = abs
	}
	in := approval.Input{ID: man.ID, Folder: folder, Origin: a.entry.Origin, Command: m.command(a), Port: man.Port,
		Desktop: man.Desktop.For(m.cfg.GOOS), DesktopUpdate: desktopUpdate(man, m.cfg.GOOS)}
	if n := man.Notifications; n != nil {
		in.Notifications = &approval.Notifications{Accepts: n.Accepts, Webhook: n.Webhook, From: n.From}
	}
	return approval.Fingerprint(in)
}

// desktopUpdate: the app has a desktop build for goos and opts in to installing its own updates
// through HomeBase.
func desktopUpdate(man *manifest.Manifest, goos string) bool {
	return man.Desktop.For(goos) != "" && man.Desktop.Update
}

// listState is the state shown for an app that is not running anything.
func (m *Manager) listState(a *app, counts map[string]int) gen.AppState {
	switch {
	case !a.entry.HasManifest:
		return gen.NotSetUp
	case a.entry.Manifest == nil:
		return gen.Invalid
	case counts[a.entry.Manifest.ID] > 1:
		return gen.DuplicateId
	case !approval.Approved(m.rows[a.entry.Folder].ApprovedFingerprint, m.fingerprint(a)):
		return gen.NeedsApproval
	}
	return a.state
}

func ptr[T any](v T) *T { return &v }

// view builds the API shape of one app. The caller holds mu.
func (m *Manager) view(a *app, counts map[string]int) gen.App {
	v := gen.App{Folder: a.entry.Folder, State: a.state}
	if a.entry.Origin != "" {
		v.Origin = ptr(a.entry.Origin)
	}
	if a.entry.Err != nil {
		v.ManifestError = &gen.ManifestError{Field: a.entry.Err.Field, Code: a.entry.Err.Code, Message: a.entry.Err.Message}
	}
	if man := a.entry.Manifest; man != nil {
		v.Id, v.Name, v.Branch, v.Health = ptr(man.ID), ptr(man.Name), ptr(man.Branch), ptr(man.Health)
		v.Address = ptr(proxyrules.AppAddress(man.ID, man.Port))
		v.Direct = ptr(man.Port > 0)
		v.OpensWithSignIn = ptr(man.Open != "")
		if man.Port > 0 {
			v.Port = ptr(man.Port)
		}
		v.Command = ptr(m.command(a))
		v.DesktopAvailable = ptr(a.desktopOK)
		v.DesktopUpdate = ptr(desktopUpdate(man, m.cfg.GOOS))
		if d := man.Desktop.For(m.cfg.GOOS); d != "" {
			v.Desktop = ptr(d)
		}
		v.Fingerprint = ptr(m.fingerprint(a))
		if n := man.Notifications; n != nil {
			v.Notifications = &gen.AppNotifications{Accepts: n.Accepts, Webhook: n.Webhook, From: n.From}
		}
	}
	if a.state == gen.Stopped || a.state == gen.Failed {
		v.State = m.listState(a, counts)
	} else if a.entry.Manifest == nil || counts[a.entry.Manifest.ID] > 1 {
		v.State = m.listState(a, counts)
	}
	if v.State == gen.NeedsApproval && m.rows[a.entry.Folder].ApprovedFingerprint != "" {
		v.ApprovalChanged = ptr(true)
	}
	m.viewRuntime(a, &v)
	return v
}

// find returns the app with manifest id, which must be unique. An app that is starting or
// running under id wins over any folder that claims the id now, so it can still be stopped,
// routed and revealed. The caller holds mu.
func (m *Manager) find(id string) (*app, error) {
	var found *app
	for _, a := range m.apps {
		if a.run != nil && a.run.man.ID == id {
			return a, nil
		}
	}
	for _, a := range m.apps {
		if a.entry.Manifest != nil && a.entry.Manifest.ID == id {
			if found != nil {
				return nil, ErrDuplicateID
			}
			found = a
		}
	}
	if found == nil {
		return nil, ErrUnknownApp
	}
	return found, nil
}

// Approve stores the approval of the fingerprint the owner saw. It is refused when the app changed
// since.
func (m *Manager) Approve(ctx context.Context, id, fingerprint string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := m.find(id)
	if err != nil {
		return err
	}
	if fingerprint != m.fingerprint(a) {
		return ErrFingerprint
	}
	if err := m.cfg.Store.Approve(ctx, a.entry.Folder, fingerprint); err != nil {
		return err
	}
	row := m.rows[a.entry.Folder]
	row.ApprovedFingerprint, row.ApprovedAt = fingerprint, m.cfg.Clock()
	m.rows[a.entry.Folder] = row
	m.bump(events.AppStatus, a)
	return nil
}

// ForgetApproval clears an app's approval. A running app keeps running until it is stopped.
func (m *Manager) ForgetApproval(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := m.find(id)
	if err != nil {
		return err
	}
	if err := m.cfg.Store.ForgetApproval(ctx, a.entry.Folder); err != nil {
		return err
	}
	row := m.rows[a.entry.Folder]
	row.ApprovedFingerprint, row.ApprovedAt = "", time.Time{}
	m.rows[a.entry.Folder] = row
	m.bump(events.AppStatus, a)
	return nil
}

// ETag is the quoted list version.
func ETag(version int64) string { return `"v` + strconv.FormatInt(version, 10) + `"` }
