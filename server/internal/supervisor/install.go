package supervisor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/approval"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proc"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxyrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

// installArg is the only argument of an install run (app-protocol.md, section 6).
const installArg = "--install-update"

// installExitRestart is the exit code of an install run that also means "installed": 0 does too.
const installExitRestart = 76

// RequestSelfUpdate is the hub's call for app id: stop its desktop run, run its approved program
// in install mode, then start it again. version is only shown to the owner. The checks run in the
// order of the contract, so the first failing one is the answer. It returns once the stop has
// begun; everything else follows in the background.
func (m *Manager) RequestSelfUpdate(id, version string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := m.find(id)
	if err != nil || a.run == nil || a.run.mode != modeDesktop {
		return hubrules.ErrNotDesktopRun
	}
	r := a.run
	if !m.updateApproved(a, r.man) {
		return hubrules.ErrUpdateNotApproved
	}
	if r.install != "" || a.installing {
		return hubrules.ErrUpdateInProgress
	}
	if !r.ready || r.stopping || r.proc == nil {
		return hubrules.ErrRunNotReady
	}
	now := m.cfg.Clock()
	if last, ok := m.installs[r.man.ID]; ok && now.Sub(last) < m.cfg.InstallLimit {
		return &hubrules.UpdateTooSoonError{Wait: m.cfg.InstallLimit - now.Sub(last)}
	}
	r.install, r.stopping = version, true
	a.installing = true
	a.state, a.message = gen.Updating, "Installing update "+version
	m.bump(events.AppStatus, a)
	m.cfg.Log.Info("install requested", "app", r.man.ID, "version", version)
	// The normal stop: the program gets its close request, then the kill after the grace period.
	// finish sees r.install when it has exited.
	go r.proc.Stop(m.cfg.StopGrace)
	return nil
}

// updateApproved: the approved manifest of the app, read now, still opts in, names the same
// desktop program as the run and is the one the owner approved. The caller holds mu.
func (m *Manager) updateApproved(a *app, run *manifest.Manifest) bool {
	man := a.entry.Manifest
	return man != nil && run != nil && desktopUpdate(man, m.cfg.GOOS) &&
		man.Desktop.For(m.cfg.GOOS) == run.Desktop.For(m.cfg.GOOS) &&
		approval.Approved(m.rows[a.entry.Folder].ApprovedFingerprint, m.fingerprint(a)) &&
		m.idCounts()[man.ID] == 1
}

// startInstall turns the stopped desktop run r into the install run and starts it in the
// background. The caller holds mu. a stays in Updating and keeps r, so Running lists it and
// StopAll waits for r.done.
func (m *Manager) startInstall(a *app, r *run) {
	r.mode, r.ready, r.stopping = modeInstall, false, false
	r.id, r.proc, r.port, r.commit = 0, nil, 0, ""
	r.installEnds = time.Now().Add(m.cfg.InstallLimit)
	m.installs[r.man.ID] = m.cfg.Clock()
	m.wg.Go(func() { m.runInstall(a, r) })
}

// runInstall runs the program with --install-update and waits for the whole tree to end, then
// decides from the exit code. No health check, no port, no hub token and no HOMEBASE_DESKTOP_UPDATE.
func (m *Manager) runInstall(a *app, r *run) {
	m.mu.Lock()
	man := r.man
	folder := a.entry.Folder
	dir := filepath.Join(m.appsDir, folder)
	approved := m.updateApproved(a, man)
	version := r.install
	m.mu.Unlock()

	// The same program and the same approval checks as a desktop start.
	program, err := resolveDesktop(m.cfg.Desktop, m.cfg.GOOS, man.Desktop.For(m.cfg.GOOS))
	if err != nil {
		m.cfg.Log.Warn("install not run", "app", man.ID, "err", err)
		m.endInstall(a, r, nil, "The program is missing, so the update could not install.", nil)
		return
	}
	if !approved {
		m.endInstall(a, r, nil, "homebase.json changed. Review and approve it again.", nil)
		return
	}

	logs := m.logsOf(man.ID)
	logs.reset()
	logs.add(logLine("installing update " + version))
	stdout, stderr := &lineSink{emit: logs.add}, &lineSink{emit: logs.add}
	p, err := proc.Start(proc.Spec{
		Path: program, Args: []string{installArg}, Dir: dir,
		Env:    appEnv(os.Environ(), proxyrules.AppAddress(man.ID, man.Port), "", false),
		Stdout: stdout, Stderr: stderr, Install: true,
	})
	if err != nil {
		logs.add(logLine("could not start: " + err.Error()))
		logs.close()
		m.endInstall(a, r, nil, "The program could not run to install the update: "+err.Error(), nil)
		return
	}
	runID, err := m.cfg.Store.InsertRun(context.Background(), store.Run{
		Folder: folder, PID: p.PID, Group: p.Group, ProcStartTime: p.StartTime,
		UpdateOutcome: string(gen.DesktopApp), Mode: string(modeInstall), StartedAt: m.cfg.Clock(),
	})
	if err != nil {
		m.cfg.Log.Error("store run", "err", err)
	}
	m.mu.Lock()
	r.id, r.proc = runID, p
	m.mu.Unlock()

	ended := make(chan struct{})
	go m.flushLogs(man.ID, logs, ended)
	<-p.Done()
	_ = stdout.Close()
	_ = stderr.Close()
	code := p.ExitCode()
	logs.add(logLine(exitText(code)))
	// The installer may leave a helper that finishes the job after the program has gone, so the
	// run ends when the whole job or group is empty, or at the limit.
	finished := p.WaitTree(max(time.Until(r.installEnds), time.Millisecond))
	if !finished {
		logs.add(logLine("the install did not finish in time; it was ended"))
	}
	logs.close()
	close(ended)
	m.endInstall(a, r, &code, "", &installResult{finished: finished})
}

// installResult is what the install run reported.
type installResult struct{ finished bool }

// endInstall closes the install run and decides what follows. failure is the message of a run that
// never started (res is nil then). On success the app starts again like after a normal Start.
func (m *Manager) endInstall(a *app, r *run, code *int, failure string, res *installResult) {
	if r.id != 0 {
		if err := m.cfg.Store.EndRun(context.Background(), r.id, m.cfg.Clock(), code); err != nil {
			m.cfg.Log.Error("end run", "err", err)
		}
	}
	man := r.man
	msg, restart := failure, false
	if res != nil {
		msg, restart = m.installMessage(man, *code, res.finished)
		m.cfg.Log.Info("install finished", "app", man.ID, "code", *code, "finished", res.finished, "restart", restart)
	} else {
		m.cfg.Log.Info("install finished", "app", man.ID, "error", failure)
	}
	logs := m.logsOf(man.ID)

	m.mu.Lock()
	defer m.mu.Unlock()
	a.run, a.installing = nil, false
	a.exitCode = code
	r.cancel()
	close(r.done)
	stay := a.stayStopped
	a.stayStopped = false
	if restart && !stay {
		a.state, a.message, a.lastLines = gen.Stopped, "", nil
		if err := m.beginLocked(a, startOptions{noUpdate: true, afterInstall: true}); err != nil {
			a.state, a.message = gen.Failed, "The app could not start after the update: "+err.Error()
			m.bump(events.AppStatus, a)
		}
		return
	}
	if restart {
		// StopAll ran during the install: the update is in, and the app starts at the owner's next Start.
		a.state, a.message = gen.Stopped, ""
	} else {
		a.state, a.message = gen.Failed, msg
		a.lastLines = logs.tail(LastLines)
	}
	m.bump(events.AppStatus, a)
}

// installMessage maps the end of an install run to the card's message. restart is true when the
// program installed the update (code 0 or 76) and the tree ended in time.
func (m *Manager) installMessage(man *manifest.Manifest, code int, finished bool) (msg string, restart bool) {
	switch {
	case !finished:
		return "The update did not finish in " + limitText(m.cfg.InstallLimit) + ".", false
	case code == handoffCode:
		return man.Name + " is already open without HomeBase. Close it, then start it here so it gets notifications.", false
	case code == 0 || code == installExitRestart:
		return "", true
	case code == proc.ExitUnknown:
		return "The update did not install.", false
	}
	return fmt.Sprintf("The update did not install (code %d).", code), false
}

// QuitLimit is how much longer than the normal stop a quit must wait: the time left of the longest
// install, or all of InstallLimit plus the stop grace for one whose app is still being stopped.
// It is 0 when nothing installs.
func (m *Manager) QuitLimit() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	var limit time.Duration
	for _, a := range m.apps {
		if !a.installing || a.run == nil {
			continue
		}
		left := m.cfg.InstallLimit + m.cfg.StopGrace
		if end := a.run.installEnds; !end.IsZero() {
			left = max(time.Until(end), 0)
		}
		limit = max(limit, left)
	}
	return limit
}

// limitText writes a limit for the card: "10 minutes" for whole minutes.
func limitText(d time.Duration) string {
	if n := int(d / time.Minute); d%time.Minute == 0 && n > 0 {
		if n == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", n)
	}
	return d.String()
}
