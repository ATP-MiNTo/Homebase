package supervisor

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/approval"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proc"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxyrules"
)

// viewRuntime adds the run state of an app to its view. The caller holds mu.
func (m *Manager) viewRuntime(a *app, v *gen.App) {
	if a.message != "" {
		v.Message = ptr(a.message)
	}
	if a.exitCode != nil {
		v.ExitCode = ptr(*a.exitCode)
	}
	if len(a.lastLines) > 0 {
		v.LastLines = ptr(a.lastLines)
	}
	if a.update != "" && a.update != gen.None {
		v.Update = ptr(a.update)
	}
	if a.run != nil && a.run.commit != "" {
		v.Commit = ptr(a.run.commit)
	}
	if a.installing {
		v.Installing = ptr(true)
	}
	if a.lastMode != "" {
		v.RunMode = ptr(gen.RunMode(a.lastMode))
	}
	v.OfferLastGood = m.offerLastGood(a)
}

// logsOf returns the log buffer of app id, created on first use.
func (m *Manager) logsOf(id string) *logBuffer {
	m.logsMu.Lock()
	defer m.logsMu.Unlock()
	b, ok := m.logs[id]
	if !ok {
		b = newLogBuffer(filepath.Join(m.cfg.DataDir, "logs", id, "last.log"))
		m.logs[id] = b
	}
	return b
}

// Logs returns the lines of the current or last run of app id.
func (m *Manager) Logs(_ context.Context, id string) ([]string, error) {
	m.mu.Lock()
	_, err := m.find(id)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return m.logsOf(id).all(), nil
}

// LogSnapshot is the first log event of a tab that opens app id's log.
func (m *Manager) LogSnapshot(id string) (string, any, bool) {
	m.mu.Lock()
	_, err := m.find(id)
	m.mu.Unlock()
	if err != nil {
		return "", nil, false
	}
	// The unsent tail is left out; the next flush delivers it to every panel.
	return events.Log, map[string]any{"id": id, "lines": m.logsOf(id).snapshot(), "reset": true}, true
}

// ClearLogs empties the kept lines of app id and tells the open log panels.
func (m *Manager) ClearLogs(_ context.Context, id string) error {
	m.mu.Lock()
	_, err := m.find(id)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if err := m.logsOf(id).clear(); err != nil {
		return err
	}
	if m.cfg.Topics.HasTopic(id) {
		_ = m.cfg.Topics.PublishTopic(id, events.Log, map[string]any{"id": id, "lines": []string{}, "reset": true})
	}
	return nil
}

// Runs returns the last runs of app id, newest first.
func (m *Manager) Runs(ctx context.Context, id string) ([]gen.Run, error) {
	m.mu.Lock()
	a, err := m.find(id)
	var folder string
	if err == nil {
		folder = a.entry.Folder
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	rows, err := m.cfg.Store.ListRuns(ctx, folder)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Run, 0, len(rows))
	for _, r := range rows {
		v := gen.Run{Id: r.ID, StartedAt: r.StartedAt, Port: r.Port, Commit: r.Commit, Update: gen.UpdateOutcome(r.UpdateOutcome), ExitCode: r.ExitCode}
		if v.Update == "" {
			v.Update = gen.None
		}
		if !r.ReadyAt.IsZero() {
			v.ReadyAt = ptr(r.ReadyAt)
		}
		if !r.EndedAt.IsZero() {
			v.EndedAt = ptr(r.EndedAt)
		}
		out = append(out, v)
	}
	return out, nil
}

// Tools lists the detected tool versions.
func (m *Manager) Tools(ctx context.Context) []gen.Tool {
	list := m.cfg.Tools.List(ctx)
	out := make([]gen.Tool, 0, len(list))
	for _, t := range list {
		v := gen.Tool{Name: t.Name, InstallUrl: t.InstallURL}
		if t.Version != "" {
			v.Version = ptr(t.Version)
		}
		out = append(out, v)
	}
	return out
}

// Route says where the proxy sends a request for app id.
type Route struct {
	Known  bool
	Name   string
	State  gen.AppState
	Port   int  // the port of a running, approved app; 0 otherwise
	Direct bool // the app has its own port and is not proxied
	// Address is where the owner opens the app, without a path (proxyrules.AppAddress).
	Address string
	// HasOpen is true when the app's homebase.json has an "open" path.
	HasOpen bool
}

// Route looks up app id for the proxy, from memory.
func (m *Manager) Route(id string) Route {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := m.find(id)
	if err != nil {
		return Route{}
	}
	man := a.entry.Manifest
	if a.run != nil {
		man = a.run.man
	}
	r := Route{Known: true, Name: man.Name, State: m.view(a, m.idCounts()).State, Direct: man.Port > 0,
		Address: proxyrules.AppAddress(man.ID, man.Port), HasOpen: man.Open != ""}
	approved := approval.Approved(m.rows[a.entry.Folder].ApprovedFingerprint, m.fingerprint(a))
	if approved && a.run != nil && a.run.ready && r.State == gen.Running {
		r.Port = a.run.port
	}
	return r
}

// Receivers lists the approved apps that declared notifications, with the port of each one that is
// running. It is built from memory, for the notification hub.
func (m *Manager) Receivers() []hubrules.Peer {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := m.idCounts()
	var out []hubrules.Peer
	for _, a := range m.apps {
		if p, ok := m.peer(a, counts); ok {
			out = append(out, p)
		}
	}
	return out
}

// Receiver returns the receiver with app id, if there is one.
func (m *Manager) Receiver(id string) (hubrules.Peer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := m.find(id)
	if err != nil {
		return hubrules.Peer{}, false
	}
	return m.peer(a, m.idCounts())
}

// peer is the receiver view of an app. Like Route it answers with a port only for a ready,
// approved app. An app whose id another folder claims, or that is not approved, receives nothing.
// The caller holds mu.
func (m *Manager) peer(a *app, counts map[string]int) (hubrules.Peer, bool) {
	man := a.entry.Manifest
	if a.run != nil {
		man = a.run.man
	}
	if man == nil || man.Notifications == nil || counts[man.ID] > 1 ||
		!approval.Approved(m.rows[a.entry.Folder].ApprovedFingerprint, m.fingerprint(a)) {
		return hubrules.Peer{}, false
	}
	n := man.Notifications
	p := hubrules.Peer{ID: man.ID, Name: man.Name, Accepts: n.Accepts, Webhook: n.Webhook, From: n.From}
	if a.run != nil && a.run.ready && a.state == gen.Running {
		p.Port = a.run.port
	}
	return p, true
}

// Opener says where to call app id's open path: the port of a ready, running, approved app and the
// path from the manifest of its run. ok is false in every other case, and for an app without an
// open path. It is built from memory, for the hub.
func (m *Manager) Opener(id string) (port int, open string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := m.find(id)
	if err != nil || a.run == nil || !a.run.ready || a.state != gen.Running {
		return 0, "", false
	}
	man := a.run.man
	if man == nil || man.Open == "" || m.idCounts()[man.ID] > 1 ||
		!approval.Approved(m.rows[a.entry.Folder].ApprovedFingerprint, m.fingerprint(a)) {
		return 0, "", false
	}
	return a.run.port, man.Open, true
}

// scanOrphans finds runs of an earlier HomeBase run that are still alive. Runs whose process is
// gone are closed in one statement.
func (m *Manager) scanOrphans(ctx context.Context) error {
	open, err := m.cfg.Store.OpenRuns(ctx)
	if err != nil {
		return err
	}
	var gone []int64
	for _, r := range open {
		switch {
		case !proc.Alive(r.PID, r.ProcStartTime):
			gone = append(gone, r.ID)
		case r.Mode == string(modeInstall):
			// An install run is meant to outlive HomeBase: it is neither listed as a leftover nor
			// stopped, and its run stays open until a later start finds it gone.
		default:
			m.orphans = append(m.orphans, r)
		}
	}
	return m.cfg.Store.EndRuns(ctx, gone, m.cfg.Clock())
}

// Orphans lists the leftover processes found at start.
func (m *Manager) Orphans() []gen.Orphan {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]gen.Orphan, 0, len(m.orphans))
	for _, r := range m.orphans {
		o := gen.Orphan{RunId: r.ID, Folder: r.Folder, Pid: r.PID, StartedAt: r.StartedAt}
		if r.Mode == string(modeSource) || r.Mode == string(modeDesktop) {
			o.Mode = ptr(gen.RunMode(r.Mode))
		}
		out = append(out, o)
	}
	return out
}

// StopOrphans ends every leftover process tree in parallel and closes their runs.
func (m *Manager) StopOrphans(ctx context.Context) error {
	m.mu.Lock()
	list := m.orphans
	m.orphans = nil
	m.mu.Unlock()
	var wg sync.WaitGroup
	ids := make([]int64, len(list))
	for i, r := range list {
		ids[i] = r.ID
		wg.Go(func() {
			if proc.Alive(r.PID, r.ProcStartTime) {
				if err := proc.StopGroup(r.PID, r.Group, m.cfg.StopGrace); err != nil {
					m.cfg.Log.Warn("stop leftover app", "folder", r.Folder, "pid", r.PID, "err", err)
				}
			}
		})
	}
	wg.Wait()
	return m.cfg.Store.EndRuns(ctx, ids, m.cfg.Clock())
}

// Wait waits for the background start goroutines, after StopAll, with a limit.
func (m *Manager) Wait(limit time.Duration) {
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
	}
}
