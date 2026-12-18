package supervisor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/approval"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proc"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxyrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/update"
)

// Timing defaults.
const (
	HealthInterval = time.Second
	HealthTimeout  = 2 * time.Second
	HealthLimit    = 10 * time.Minute
	// InstallLimit is how long an install run may take, and the pause before the same app may
	// install again.
	InstallLimit = 10 * time.Minute
	StopGrace    = 10 * time.Second
	logBatch     = 100 * time.Millisecond
)

// ErrPortBusy is a direct port held by another program.
var ErrPortBusy = errors.New("the app's port is in use")

// run is one start of an app, from the tool check to its end.
type run struct {
	// man is the manifest that started this run. The folder's entry may change while it runs
	// (even to an invalid one), so everything about the run uses this one.
	man      *manifest.Manifest
	mode     runMode
	id       int64
	proc     *proc.Process
	port     int
	commit   string
	cancel   context.CancelFunc
	stopping bool
	ready    bool
	timedOut bool
	// install is the version this run was stopped for: when it exits, finish starts the install
	// run instead of ending the start. The same run then carries the install (mode install) and
	// ends with it, so done closes once, when the whole update is over.
	install string
	// installEnds is when the install run must be over, for QuitLimit; zero before it starts.
	installEnds time.Time
	done        chan struct{}
}

// Start begins an app's start sequence. It returns once the app is accepted; progress goes over
// SSE.
func (m *Manager) Start(_ context.Context, id string) error {
	return m.begin(id, startOptions{})
}

// Restart stops a running app and starts it again, without an update.
func (m *Manager) Restart(ctx context.Context, id string) error {
	m.mu.Lock()
	a, err := m.find(id)
	var r *run
	if err == nil {
		r = a.run
		if a.installing {
			err = ErrInstalling
		}
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if r != nil {
		if err := m.Stop(ctx, id); err != nil && !errors.Is(err, ErrNotRunning) {
			return err
		}
		select {
		case <-r.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return m.begin(id, startOptions{noUpdate: true})
}

type startOptions struct {
	noUpdate bool
	lastGood bool
	// afterInstall: the start follows an update install. A desktop program that is gone fails
	// the start; there is no fallback to the start command.
	afterInstall bool
}

// begin checks that the app may start and launches it in the background.
func (m *Manager) begin(id string, opt startOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := m.find(id)
	if err != nil {
		return err
	}
	return m.beginLocked(a, opt)
}

// beginLocked is begin for a found app. The caller holds mu.
func (m *Manager) beginLocked(a *app, opt startOptions) error {
	if err := m.startable(a); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	a.stayStopped = false
	a.run = &run{man: a.entry.Manifest, cancel: cancel, done: make(chan struct{})}
	a.state = gen.Building
	a.message, a.exitCode, a.lastLines, a.update = "", nil, nil, ""
	// A desktop build never updates through git, so it never shows "Updating". launch looks at
	// the file again and corrects the state when the build appeared or went away since the scan.
	desktop := chooseMode(a.entry.Manifest.Desktop.For(m.cfg.GOOS) != "", a.desktopOK, opt.lastGood) == modeDesktop || opt.afterInstall
	if !opt.noUpdate && !desktop {
		a.state = gen.Updating
	}
	m.bump(events.AppStatus, a)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.launch(ctx, a, opt)
	}()
	return nil
}

// startable is the check before a start. The caller holds mu.
func (m *Manager) startable(a *app) error {
	counts := m.idCounts()
	switch m.listState(a, counts) {
	case gen.Invalid, gen.NotSetUp:
		return ErrManifestInvalid
	case gen.DuplicateId:
		return ErrDuplicateID
	case gen.NeedsApproval:
		return ErrApprovalRequired
	}
	if a.run != nil || (a.state != gen.Stopped && a.state != gen.Failed) {
		return ErrBusy
	}
	return nil
}

// fail ends a start that never got a process; a start stopped meanwhile ends as stopped. The
// caller must not hold mu.
func (m *Manager) fail(a *app, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := a.run
	a.run = nil
	if r != nil && r.stopping {
		a.state, a.message = gen.Stopped, ""
	} else {
		a.state, a.message = gen.Failed, msg
	}
	m.bump(events.AppStatus, a)
	if r != nil {
		r.cancel()
		close(r.done)
	}
}

func (m *Manager) launch(ctx context.Context, a *app, opt startOptions) {
	m.mu.Lock()
	dir := filepath.Join(m.appsDir, a.entry.Folder)
	folder := a.entry.Folder
	started := a.run.man
	m.mu.Unlock()

	// One look at the installed file per Start click, outside the lock.
	var program string
	declared := started.Desktop.For(m.cfg.GOOS) != ""
	if declared && !opt.lastGood {
		var err error
		if program, err = resolveDesktop(m.cfg.Desktop, m.cfg.GOOS, started.Desktop.For(m.cfg.GOOS)); err != nil {
			m.cfg.Log.Info("desktop build not used", "folder", folder, "err", err)
		}
	}
	found := program != ""
	if declared {
		m.setDesktopOK(a, found)
	}
	if chooseMode(declared, found, opt.lastGood) == modeDesktop {
		m.launchDesktop(ctx, a, dir, folder, program)
		return
	}
	if opt.afterInstall {
		m.fail(a, "The program is missing after the update.")
		return
	}
	m.markSource(a, opt)

	outcome, err := m.prepare(ctx, a, dir, opt)
	if err != nil {
		m.fail(a, err.Error())
		return
	}

	m.mu.Lock()
	man := a.entry.Manifest
	approved := man != nil && approval.Approved(m.rows[folder].ApprovedFingerprint, m.fingerprint(a)) &&
		m.idCounts()[man.ID] == 1
	if ctx.Err() != nil {
		m.mu.Unlock()
		m.fail(a, "")
		return
	}
	if man != nil {
		a.state = gen.Building
		a.update = outcome
		m.bump(events.AppStatus, a)
	}
	command := m.command(a)
	m.mu.Unlock()
	if man == nil {
		m.fail(a, "homebase.json became invalid during the update")
		return
	}
	if !approved {
		m.fail(a, "The update changed the start command, origin or port. Review and approve it again.")
		return
	}
	if err := m.cfg.Tools.Check(ctx, man.Requires); err != nil {
		m.fail(a, err.Error())
		return
	}
	commit, err := m.cfg.Git.Head(ctx, dir)
	if err != nil {
		m.cfg.Log.Warn("read head commit", "folder", folder, "err", err)
	}
	m.spawn(ctx, a, man, command, dir, commit, string(outcome), modeSource, true)
}

// setDesktopOK stores whether the desktop build was found and tells the page when that changed.
func (m *Manager) setDesktopOK(a *app, found bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.desktopOK != found {
		a.desktopOK = found
		m.bump(events.AppStatus, a)
	}
}

// markSource records that this run starts from the clone. When the scan said a desktop build
// existed, begin skipped "Updating", so the state is corrected here.
func (m *Manager) markSource(a *app, opt startOptions) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := a.lastMode != modeSource
	a.run.mode, a.lastMode = modeSource, modeSource
	if !opt.noUpdate && a.state == gen.Building {
		a.state, changed = gen.Updating, true
	}
	if changed {
		m.bump(events.AppStatus, a)
	}
}

// launchDesktop starts the installed desktop build at program. There is no git update, rollback
// or tool check: the program updates itself and the clone is only the app's home. Approval is
// checked again, as for a source run.
func (m *Manager) launchDesktop(ctx context.Context, a *app, dir, folder, program string) {
	m.mu.Lock()
	man := a.entry.Manifest
	// The fingerprint covers the desktop path, so a changed path is unapproved; the comparison
	// with the path that was resolved keeps the program and the approval the same file.
	approved := man != nil && approval.Approved(m.rows[folder].ApprovedFingerprint, m.fingerprint(a)) &&
		m.idCounts()[man.ID] == 1 && man.Desktop.For(m.cfg.GOOS) == a.run.man.Desktop.For(m.cfg.GOOS)
	if ctx.Err() != nil {
		m.mu.Unlock()
		m.fail(a, "")
		return
	}
	a.state = gen.Building
	a.update = gen.DesktopApp
	a.run.mode, a.lastMode = modeDesktop, modeDesktop
	m.bump(events.AppStatus, a)
	m.mu.Unlock()
	if man == nil {
		m.fail(a, "homebase.json became invalid before the desktop app started")
		return
	}
	if !approved {
		m.fail(a, "homebase.json changed. Review and approve it again.")
		return
	}
	m.spawn(ctx, a, man, []string{program}, dir, "", string(gen.DesktopApp), modeDesktop, true)
}

// prepare brings the clone up to date before a start (TECH_SPEC 7.3), or checks out the last
// working version for a rollback start (7.4). Skips are not errors: the app starts as it is and
// the card shows why. Afterwards the folder is read again, so launch checks the approval of what
// will really run.
func (m *Manager) prepare(ctx context.Context, a *app, dir string, opt startOptions) (gen.UpdateOutcome, error) {
	m.mu.Lock()
	folder := a.entry.Folder
	branch := a.run.man.Branch
	row := m.rows[folder]
	reload := m.cfg.Reload
	m.mu.Unlock()

	var outcome gen.UpdateOutcome
	switch {
	case opt.lastGood:
		clean, err := m.cfg.Git.Clean(ctx, dir)
		if err != nil {
			return "", fmt.Errorf("could not read the folder's git state: %w", err)
		}
		if !clean {
			return "", ErrLocalChanges
		}
		// Git writes are not cancelled by Stop: killing git mid-write leaves index.lock behind.
		if err := m.cfg.Git.CheckoutDetach(context.WithoutCancel(ctx), dir, row.LastGoodCommit); err != nil {
			return "", fmt.Errorf("could not check out the last working version: %w", err)
		}
		if err := m.cfg.Store.SetRollback(context.WithoutCancel(ctx), folder, row.LastGoodCommit); err != nil {
			return "", err
		}
		m.setRow(folder, func(r *store.App) { r.RollbackCommit = r.LastGoodCommit })
		if err := ctx.Err(); err != nil {
			return "", err
		}
		outcome = gen.Rollback
	case opt.noUpdate:
		return gen.None, nil
	default:
		o, err := m.runUpdate(ctx, folder, dir, branch, row.RollbackCommit)
		if err != nil {
			return "", err
		}
		outcome = gen.UpdateOutcome(o)
		if o.Skipped() {
			m.cfg.Log.Info("update skipped", "folder", folder, "reason", string(o))
		}
	}
	if reload != nil && outcome != gen.UpToDate && !update.Outcome(outcome).Skipped() {
		reload(ctx, folder)
	}
	return outcome, nil
}

// runUpdate runs fetch, decide and apply. After a return to the branch it decides once more, so a
// newer commit on the branch is fast-forwarded in the same start.
func (m *Manager) runUpdate(ctx context.Context, folder, dir, branch, rollback string) (update.Outcome, error) {
	res, ferr := m.cfg.Git.Fetch(ctx, dir, branch)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if ferr != nil {
		m.cfg.Log.Warn("fetch", "folder", folder, "err", ferr)
	}
	state := update.State{Fetch: res}
	if res == update.FetchOK {
		var err error
		if state, err = m.cfg.Git.State(ctx, dir, branch); err != nil {
			return "", fmt.Errorf("could not read the folder's git state: %w", err)
		}
		state.Fetch = res
	}
	state.RollbackCommit = rollback
	first := update.Decide(state)
	switch first {
	case update.FastForward:
		if err := m.cfg.Git.FastForward(context.WithoutCancel(ctx), dir, branch); err != nil {
			return "", fmt.Errorf("the update failed: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
	case update.ReturnToBranch:
		if err := m.cfg.Git.Checkout(context.WithoutCancel(ctx), dir, branch); err != nil {
			return "", fmt.Errorf("could not return to branch %s: %w", branch, err)
		}
		if err := m.cfg.Store.SetRollback(context.WithoutCancel(ctx), folder, ""); err != nil {
			return "", err
		}
		m.setRow(folder, func(r *store.App) { r.RollbackCommit = "" })
		if err := ctx.Err(); err != nil {
			return "", err
		}
		again, err := m.cfg.Git.State(ctx, dir, branch)
		if err != nil {
			return "", fmt.Errorf("could not read the folder's git state: %w", err)
		}
		again.Fetch = update.FetchOK
		if update.Decide(again) == update.FastForward {
			if err := m.cfg.Git.FastForward(context.WithoutCancel(ctx), dir, branch); err != nil {
				return "", fmt.Errorf("the update failed: %w", err)
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
	}
	return first, nil
}

// setRow changes the in-memory copy of an app's stored row.
func (m *Manager) setRow(folder string, f func(*store.App)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[folder]
	f(&r)
	m.rows[folder] = r
}

// StartLastGood checks out the last commit that ran and starts it (TECH_SPEC 7.4).
func (m *Manager) StartLastGood(_ context.Context, id string) error {
	m.mu.Lock()
	a, err := m.find(id)
	offer := err == nil && m.offerLastGood(a)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if !offer {
		return ErrNoLastGood
	}
	return m.begin(id, startOptions{lastGood: true})
}

// offerLastGood: the last start came after an update and failed, and an earlier commit ran.
// The caller holds mu.
func (m *Manager) offerLastGood(a *app) bool {
	good := m.rows[a.entry.Folder].LastGoodCommit
	updated := a.update == gen.FastForward || a.update == gen.ReturnToBranch
	return a.run == nil && a.state == gen.Failed && updated && good != "" && good != a.lastRun
}

// pickPort returns the port for this start.
func pickPort(man *manifest.Manifest) (int, error) {
	if man.Port > 0 {
		ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(man.Port))
		if err != nil {
			return 0, fmt.Errorf("port %d is in use%s; HomeBase never moves an app with a fixed port: %w",
				man.Port, proc.HolderText(man.Port), ErrPortBusy)
		}
		_ = ln.Close()
		return man.Port, nil
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// appEnv is HomeBase's environment without HOMEBASE_* variables, plus HOMEBASE and HOMEBASE_URL,
// and the app's own hub address and token when it has one. The hub token is the only HomeBase
// secret an app gets. HOMEBASE_DESKTOP_UPDATE=1 says the app may ask HomeBase to install its
// updates (desktop runs of an approved opt-in only).
func appEnv(base []string, url, hubToken string, update bool) []string {
	out := make([]string, 0, len(base)+4)
	for _, kv := range base {
		if len(kv) >= 9 && strings.EqualFold(kv[:9], "HOMEBASE_") || strings.HasPrefix(strings.ToUpper(kv), "HOMEBASE=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "HOMEBASE=1", "HOMEBASE_URL="+url)
	if hubToken != "" {
		out = append(out, "HOMEBASE_HUB_URL="+hubrules.HubURL, "HOMEBASE_HUB_TOKEN="+hubToken)
	}
	if update {
		out = append(out, "HOMEBASE_DESKTOP_UPDATE=1")
	}
	return out
}

// spawn starts the process and watches it. retry allows one new port when a proxied app loses
// its port to another program before it is ready.
func (m *Manager) spawn(ctx context.Context, a *app, man *manifest.Manifest, command []string, dir, commit, outcome string, mode runMode, retry bool) {
	port, err := pickPort(man)
	if err != nil {
		m.fail(a, err.Error())
		return
	}
	logs := m.logsOf(man.ID)
	logs.reset()
	sink := func() *lineSink { return &lineSink{emit: logs.add} }
	stdout, stderr := sink(), sink()
	// A desktop build gets exactly --port N: it opens its own window, and the manifest's start
	// arguments belong to the start command.
	args := append(append([]string{}, command[1:]...), "--port", strconv.Itoa(port))
	if mode == modeSource {
		args = append(args, "--no-browser")
	}
	hubToken := ""
	if m.cfg.Tokens != nil {
		hubToken = m.cfg.Tokens.Issue(man.ID)
	}
	p, err := proc.Start(proc.Spec{
		Path: command[0], Args: args, Dir: dir,
		Env:    appEnv(os.Environ(), proxyrules.AppAddress(man.ID, man.Port), hubToken, mode == modeDesktop && desktopUpdate(man, m.cfg.GOOS)),
		Stdout: stdout, Stderr: stderr,
		GUI: mode == modeDesktop,
	})
	if err != nil {
		m.revokeToken(man.ID)
		logs.add(logLine("could not start: " + err.Error()))
		logs.close()
		m.fail(a, "The start command could not run: "+err.Error())
		return
	}
	started := m.cfg.Clock()
	runID, err := m.cfg.Store.InsertRun(context.WithoutCancel(ctx), store.Run{
		Folder: a.entry.Folder, PID: p.PID, Group: p.Group, ProcStartTime: p.StartTime, Port: port,
		Commit: commit, UpdateOutcome: outcome, Mode: string(mode), StartedAt: started,
	})
	if err != nil {
		m.cfg.Log.Error("store run", "err", err)
	}

	m.mu.Lock()
	r := a.run
	r.man, r.id, r.proc, r.port, r.commit = man, runID, p, port, commit
	a.lastRun = commit
	stopNow := r.stopping
	m.bump(events.AppStatus, a)
	m.mu.Unlock()
	if stopNow {
		go p.Stop(m.cfg.StopGrace)
	}

	go m.flushLogs(man.ID, logs, p.Done())
	go m.health(ctx, a, r, p, man)

	<-p.Done()
	_ = stdout.Close()
	_ = stderr.Close()
	code := p.ExitCode()
	logs.add(logLine(exitText(code)))
	logs.close()
	m.finish(a, r, code, retry && man.Port == 0, func() {
		m.spawn(ctx, a, man, command, dir, commit, outcome, mode, false)
	})
}

// handoffCode is the exit code of a desktop build that passed its launch to an already open copy
// (app-protocol.md, section 6).
const handoffCode = 75

func logLine(s string) string { return "[homebase] " + s }

func exitText(code int) string {
	if code == proc.ExitUnknown {
		return "the app ended"
	}
	return "the app exited with code " + strconv.Itoa(code)
}

// finish records the end of a run and sets the final state. A proxied app that ended before it
// was ready because another program took its port is started once more on a new port.
func (m *Manager) finish(a *app, r *run, code int, mayRetry bool, retry func()) {
	m.revokeToken(r.man.ID)
	end := m.cfg.Clock()
	var codePtr *int
	if code != proc.ExitUnknown {
		codePtr = &code
	}
	if r.id != 0 {
		if err := m.cfg.Store.EndRun(context.Background(), r.id, end, codePtr); err != nil {
			m.cfg.Log.Error("end run", "err", err)
		}
	}
	m.mu.Lock()
	// A desktop build that hands its launch to a copy that is already open ends before its first
	// health answer with code 75, or 0.
	handoff := r.mode == modeDesktop && !r.stopping && !r.timedOut && !r.ready && (code == handoffCode || code == 0)
	portLost := !handoff && !r.stopping && !r.ready && mayRetry && portTaken(r.port)
	if portLost {
		r.id, r.proc = 0, nil
		m.mu.Unlock()
		retry()
		return
	}
	observer := m.observer
	if r.install != "" {
		// The app was stopped for an update: the install run takes over this run, and the app
		// stays in Updating until it ends.
		m.startInstall(a, r)
		m.mu.Unlock()
		if observer != nil {
			observer.AppStopped(r.man.ID)
		}
		return
	}
	a.run = nil
	a.exitCode = codePtr
	switch {
	case r.timedOut:
		a.state = gen.Failed
		a.message = fmt.Sprintf("The app was not ready after %s.", m.cfg.HealthLimit)
		a.lastLines = m.logsOf(r.man.ID).tail(LastLines)
	case r.stopping:
		a.state, a.message = gen.Stopped, ""
	case handoff:
		a.state = gen.Failed
		a.message = r.man.Name + " is already open without HomeBase. Close it, then start it here so it gets notifications."
		a.lastLines = m.logsOf(r.man.ID).tail(LastLines)
	case code == 0:
		a.state, a.message = gen.Stopped, exitText(code)
	default:
		a.state = gen.Failed
		if r.ready {
			a.message = exitText(code)
		} else {
			a.message = "The app ended before it was ready: " + exitText(code) + "."
		}
		a.lastLines = m.logsOf(r.man.ID).tail(LastLines)
	}
	m.bump(events.AppStatus, a)
	m.mu.Unlock()
	r.cancel()
	close(r.done)
	if observer != nil {
		observer.AppStopped(r.man.ID)
	}
}

func (m *Manager) revokeToken(id string) {
	if m.cfg.Tokens != nil {
		m.cfg.Tokens.Revoke(id)
	}
}

func portTaken(port int) bool {
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return true
	}
	_ = ln.Close()
	return false
}

// health polls the app once per HealthInterval until it answers below 500, it ends, or the
// limit passes. Then it stops: no checks run on a running app.
func (m *Manager) health(ctx context.Context, a *app, r *run, p *proc.Process, man *manifest.Manifest) {
	m.mu.Lock()
	port := r.port
	m.mu.Unlock()
	url := "http://127.0.0.1:" + strconv.Itoa(port) + man.Health
	client := &http.Client{
		Timeout: m.cfg.HealthTimeout,
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true,
			DialContext: (&net.Dialer{Timeout: m.cfg.HealthTimeout}).DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	deadline := time.NewTimer(m.cfg.HealthLimit)
	defer deadline.Stop()
	tick := time.NewTicker(m.cfg.HealthInterval)
	defer tick.Stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if resp, err := client.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				m.ready(a, r)
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-p.Done():
			return
		case <-deadline.C:
			m.mu.Lock()
			r.timedOut = !r.stopping
			m.mu.Unlock()
			p.Stop(m.cfg.StopGrace)
			return
		case <-tick.C:
		}
	}
}

func (m *Manager) ready(a *app, r *run) {
	now := m.cfg.Clock()
	m.mu.Lock()
	if a.run != r || r.stopping {
		m.mu.Unlock()
		return
	}
	r.ready = true
	a.state = gen.Running
	folder := a.entry.Folder
	if r.commit != "" {
		row := m.rows[folder]
		row.LastGoodCommit = r.commit
		m.rows[folder] = row
	}
	observer := m.observer
	// Copied under the lock: a stop for an update turns this run into the install run.
	runID, commit, appID := r.id, r.commit, r.man.ID
	m.bump(events.AppStatus, a)
	m.mu.Unlock()
	if observer != nil {
		observer.AppRunning(appID)
	}
	ctx := context.Background()
	if runID != 0 {
		if err := m.cfg.Store.MarkReady(ctx, runID, now); err != nil {
			m.cfg.Log.Error("mark ready", "err", err)
		}
	}
	if commit != "" {
		if err := m.cfg.Store.SetLastGood(ctx, folder, commit); err != nil {
			m.cfg.Log.Error("store last good", "err", err)
		}
	}
}

// flushLogs sends new lines every logBatch, only while a tab has the app's log open.
func (m *Manager) flushLogs(id string, logs *logBuffer, done <-chan struct{}) {
	t := time.NewTicker(logBatch)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-done:
			// Lines written after the exit (the exit line) go out with a last flush.
			time.Sleep(logBatch)
			m.sendLogs(id, logs)
			return
		}
		m.sendLogs(id, logs)
	}
}

func (m *Manager) sendLogs(id string, logs *logBuffer) {
	lines := logs.takePending()
	if len(lines) == 0 || !m.cfg.Topics.HasTopic(id) {
		return
	}
	_ = m.cfg.Topics.PublishTopic(id, events.Log, map[string]any{"id": id, "lines": lines})
}

// Stop ends a starting or running app.
func (m *Manager) Stop(_ context.Context, id string) error {
	m.mu.Lock()
	a, err := m.find(id)
	if err == nil && a.installing {
		err = ErrInstalling
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.stopApp(a)
}

func (m *Manager) stopApp(a *app) error {
	m.mu.Lock()
	r := a.run
	if r == nil {
		m.mu.Unlock()
		return ErrNotRunning
	}
	if r.stopping {
		m.mu.Unlock()
		return nil
	}
	r.stopping = true
	a.state = gen.Stopping
	m.bump(events.AppStatus, a)
	p := r.proc
	m.mu.Unlock()
	if p == nil {
		// Still updating or checking tools: the start sees the cancel and ends as stopped, or
		// spawn sees stopping and stops the process it just started.
		r.cancel()
		return nil
	}
	go p.Stop(m.cfg.StopGrace)
	return nil
}

// StopAll stops every app in parallel and waits for them, for quit and shutdown. It goes by the
// runs, not by manifest ids, so a folder whose manifest changed or broke is stopped too.
//
// An install run is not stopped: it replaces the program and ends by itself, within InstallLimit.
// StopAll waits for it like for the others, bounded by ctx (see QuitLimit).
func (m *Manager) StopAll(ctx context.Context) {
	m.mu.Lock()
	var apps []*app
	var dones []chan struct{}
	for _, a := range m.apps {
		if a.run == nil {
			continue
		}
		dones = append(dones, a.run.done)
		if a.installing {
			a.stayStopped = true
		} else {
			apps = append(apps, a)
		}
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, a := range apps {
		wg.Go(func() { _ = m.stopApp(a) })
	}
	wg.Wait()
	for _, d := range dones {
		select {
		case <-d:
		case <-ctx.Done():
			return
		}
	}
}

// Running lists the names of apps that are starting or running, for the quit dialog.
func (m *Manager) Running() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, a := range m.apps {
		if a.run != nil {
			out = append(out, a.run.man.Name)
		}
	}
	return out
}
