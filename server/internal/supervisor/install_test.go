package supervisor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proc"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

// installRig is a desktop app that opts in to updates and has a hub token issuer.
type installRig struct {
	*desktopRig
	tokens *issuer
}

func newInstallRig(t *testing.T, mutate ...func(*Config)) *installRig {
	t.Helper()
	tokens := &issuer{}
	d := newDesktopRig(t, true, append([]func(*Config){func(c *Config) { c.Tokens = tokens }}, mutate...)...)
	d.addWith(t, "illusion", winPath, true)
	return &installRig{desktopRig: d, tokens: tokens}
}

// start runs the app and waits until it is ready.
func (i *installRig) start(t *testing.T) {
	t.Helper()
	if err := i.m.Start(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	i.wait(t, "illusion", gen.Running)
}

func (i *installRig) logs(t *testing.T) []string {
	t.Helper()
	l, err := i.m.Logs(context.Background(), "illusion")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// waitLog waits for a log line that has substr.
func (i *installRig) waitLog(t *testing.T, substr string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		for _, l := range i.logs(t) {
			if strings.Contains(l, substr) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no log line with %q in %v", substr, i.logs(t))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func hasLine(lines []string, substr string) bool {
	for _, l := range lines {
		if strings.Contains(l, substr) {
			return true
		}
	}
	return false
}

func TestInstallRestartsTheApp(t *testing.T) {
	for _, code := range []string{"0", "76"} {
		t.Run("exit "+code, func(t *testing.T) {
			t.Setenv("TESTAPP_INSTALL_EXIT", code)
			// The child outlives the program, so the update is still running when we look.
			t.Setenv("TESTAPP_INSTALL_CHILD", "1500ms")
			i := newInstallRig(t)
			i.start(t)
			if !hasLine(i.logs(t), "HOMEBASE_DESKTOP_UPDATE=1") || !hasLine(i.logs(t), "hub token set") {
				t.Fatalf("desktop run of an opted-in app: %v", i.logs(t))
			}
			if err := i.m.RequestSelfUpdate("illusion", "1.2.3"); err != nil {
				t.Fatal(err)
			}
			a := i.app("illusion")
			if a.State != gen.Updating || a.Installing == nil || !*a.Installing || a.Message == nil || *a.Message != "Installing update 1.2.3" {
				t.Fatalf("after the request: %+v", a)
			}
			i.waitLog(t, "install child pid")
			// The program has exited; its helper keeps the install going.
			a = i.app("illusion")
			if a.State != gen.Updating || a.Installing == nil || !*a.Installing {
				t.Fatalf("during the install: %+v", a)
			}
			logs := i.logs(t)
			if !hasLine(logs, "args=--install-update") || hasLine(logs, "--port") || hasLine(logs, "hub token set") ||
				hasLine(logs, "HOMEBASE_DESKTOP_UPDATE") || !hasLine(logs, "HOMEBASE_URL=http://illusion.localhost:4300") {
				t.Fatalf("install run: %v", logs)
			}
			ctx := context.Background()
			if err := i.m.Stop(ctx, "illusion"); !errors.Is(err, ErrInstalling) {
				t.Fatalf("Stop: %v", err)
			}
			if err := i.m.Restart(ctx, "illusion"); !errors.Is(err, ErrInstalling) {
				t.Fatalf("Restart: %v", err)
			}
			if err := i.m.RequestSelfUpdate("illusion", "1.2.4"); !errors.Is(err, hubrules.ErrNotDesktopRun) {
				t.Fatalf("second request during the install run: %v", err)
			}
			if got := i.m.Running(); len(got) != 1 {
				t.Fatalf("Running during the install: %v", got)
			}
			if q := i.m.QuitLimit(); q <= 0 || q > InstallLimit {
				t.Fatalf("QuitLimit %v", q)
			}
			// The whole tree ended, then the app starts again like after Start.
			a = i.wait(t, "illusion", gen.Running)
			if a.Installing != nil || a.RunMode == nil || *a.RunMode != gen.Desktop || a.Message != nil {
				t.Fatalf("after the install: %+v", a)
			}
			if !hasLine(i.logs(t), "args=--port") || !hasLine(i.logs(t), "hub token set") {
				t.Fatalf("restarted app: %v", i.logs(t))
			}
			issued, revoked := i.tokens.lists()
			if len(issued) != 2 || len(revoked) < 1 {
				t.Fatalf("tokens issued %v revoked %v", issued, revoked)
			}
			if q := i.m.QuitLimit(); q != 0 {
				t.Fatalf("QuitLimit after the install: %v", q)
			}
			if i.git.fetches.Load() != 0 || i.tools.checks.Load() != 0 {
				t.Fatal("an update restart ran git or the tool check")
			}
			runs, err := i.m.Runs(ctx, "illusion")
			if err != nil || len(runs) != 3 {
				t.Fatalf("runs: %+v %v", runs, err)
			}
			open, err := i.db.OpenRuns(ctx)
			if err != nil || len(open) != 1 {
				t.Fatalf("open runs: %+v %v", open, err)
			}
			// One install per app per InstallLimit.
			err = i.m.RequestSelfUpdate("illusion", "1.2.5")
			var soon *hubrules.UpdateTooSoonError
			if !errors.As(err, &soon) || soon.Wait <= 0 || soon.Wait > InstallLimit {
				t.Fatalf("second install: %v", err)
			}
		})
	}
}

func TestInstallFailures(t *testing.T) {
	for _, c := range []struct {
		name, code, child, msg string
		limit                  time.Duration
	}{
		{"already open", "75", "", "App illusion is already open without HomeBase. Close it, then start it here so it gets notifications.", 0},
		{"other code", "3", "", "The update did not install (code 3).", 0},
		{"timeout", "0", "1h", "The update did not finish in 2s.", 2 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("TESTAPP_INSTALL_EXIT", c.code)
			t.Setenv("TESTAPP_INSTALL_CHILD", c.child)
			i := newInstallRig(t, func(cfg *Config) { cfg.InstallLimit = c.limit })
			i.start(t)
			if err := i.m.RequestSelfUpdate("illusion", "2.0"); err != nil {
				t.Fatal(err)
			}
			a := i.wait(t, "illusion", gen.Failed)
			if a.Message == nil || *a.Message != c.msg || a.Installing != nil {
				t.Fatalf("failed view: %+v", a)
			}
			if a.LastLines == nil || !hasLine(*a.LastLines, "args=--install-update") {
				t.Fatalf("last lines: %+v", a.LastLines)
			}
			// Nothing started again.
			time.Sleep(300 * time.Millisecond)
			if got := i.app("illusion").State; got != gen.Failed || len(i.m.Running()) != 0 {
				t.Fatalf("state %s, running %v", got, i.m.Running())
			}
			if len(i.m.Running()) != 0 {
				t.Fatal("still listed as running")
			}
			if c.child == "1h" {
				for _, l := range i.logs(t) {
					if strings.Contains(l, "install child pid ") {
						pid := strings.Fields(l)[len(strings.Fields(l))-1]
						if alive(atoiOr0(pid)) {
							t.Fatalf("the child (pid %s) survived the timeout", pid)
						}
					}
				}
			}
			// A failed install can be started again by hand.
			if err := i.m.Start(context.Background(), "illusion"); err != nil {
				t.Fatalf("Start after a failed install: %v", err)
			}
		})
	}
}

// alive tells whether the pid is a running process. A zombie is dead: it was killed and only waits
// for its new parent to collect it, which an init that never waits (some containers) does not do.
func alive(pid int) bool {
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		return i >= 0 && len(s) > i+2 && s[i+2] != 'Z'
	}
	_, err := proc.StartTime(pid)
	return err == nil
}

func atoiOr0(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func TestRequestSelfUpdateRefusals(t *testing.T) {
	t.Setenv("TESTAPP_DELAY", "")
	t.Run("not running", func(t *testing.T) {
		i := newInstallRig(t)
		if err := i.m.RequestSelfUpdate("illusion", "1"); !errors.Is(err, hubrules.ErrNotDesktopRun) {
			t.Fatal(err)
		}
		if err := i.m.RequestSelfUpdate("nobody", "1"); !errors.Is(err, hubrules.ErrNotDesktopRun) {
			t.Fatal(err)
		}
	})
	t.Run("source run", func(t *testing.T) {
		r := newRig(t)
		r.add(t, "web", 0)
		if err := r.m.Start(context.Background(), "web"); err != nil {
			t.Fatal(err)
		}
		r.wait(t, "web", gen.Running)
		if err := r.m.RequestSelfUpdate("web", "1"); !errors.Is(err, hubrules.ErrNotDesktopRun) {
			t.Fatal(err)
		}
	})
	t.Run("not opted in", func(t *testing.T) {
		d := newDesktopRig(t, true)
		d.add(t, "illusion", winPath)
		if err := d.m.Start(context.Background(), "illusion"); err != nil {
			t.Fatal(err)
		}
		d.wait(t, "illusion", gen.Running)
		if err := d.m.RequestSelfUpdate("illusion", "1"); !errors.Is(err, hubrules.ErrUpdateNotApproved) {
			t.Fatal(err)
		}
		if logs, _ := d.m.Logs(context.Background(), "illusion"); hasLine(logs, "HOMEBASE_DESKTOP_UPDATE") {
			t.Fatalf("env var for an app that did not opt in: %v", logs)
		}
		if a := d.app("illusion"); a.DesktopUpdate == nil || *a.DesktopUpdate {
			t.Fatalf("view: %+v", a)
		}
	})
	t.Run("approval withdrawn", func(t *testing.T) {
		i := newInstallRig(t)
		i.start(t)
		if a := i.app("illusion"); a.DesktopUpdate == nil || !*a.DesktopUpdate {
			t.Fatalf("view: %+v", a)
		}
		if err := i.m.ForgetApproval(context.Background(), "illusion"); err != nil {
			t.Fatal(err)
		}
		if err := i.m.RequestSelfUpdate("illusion", "1"); !errors.Is(err, hubrules.ErrUpdateNotApproved) {
			t.Fatal(err)
		}
	})
	t.Run("not ready", func(t *testing.T) {
		t.Setenv("TESTAPP_DELAY", "3s")
		i := newInstallRig(t)
		if err := i.m.Start(context.Background(), "illusion"); err != nil {
			t.Fatal(err)
		}
		i.waitLog(t, "testapp starting")
		if err := i.m.RequestSelfUpdate("illusion", "1"); !errors.Is(err, hubrules.ErrRunNotReady) {
			t.Fatal(err)
		}
	})
	t.Run("stopping", func(t *testing.T) {
		i := newInstallRig(t)
		i.start(t)
		if err := i.m.Stop(context.Background(), "illusion"); err != nil {
			t.Fatal(err)
		}
		if err := i.m.RequestSelfUpdate("illusion", "1"); !errors.Is(err, hubrules.ErrRunNotReady) {
			t.Fatal(err)
		}
	})
	t.Run("twice", func(t *testing.T) {
		t.Setenv("TESTAPP_INSTALL_CHILD", "1s")
		i := newInstallRig(t)
		i.start(t)
		if err := i.m.RequestSelfUpdate("illusion", "1"); err != nil {
			t.Fatal(err)
		}
		if err := i.m.RequestSelfUpdate("illusion", "1"); !errors.Is(err, ErrInstalling) {
			t.Fatal(err)
		}
		i.wait(t, "illusion", gen.Running)
	})
}

// The program is removed while the update installs: the app does not start from the clone.
func TestInstallWithMissingProgramAfterwards(t *testing.T) {
	t.Setenv("TESTAPP_INSTALL_CHILD", "1500ms")
	i := newInstallRig(t)
	i.start(t)
	if err := i.m.RequestSelfUpdate("illusion", "3.0"); err != nil {
		t.Fatal(err)
	}
	i.waitLog(t, "install child pid")
	// The install child still runs from this exe and Windows cannot delete a running
	// executable, but it can rename one in the same folder. The desktop path no longer matches.
	if err := os.Rename(i.exe, i.exe+".old"); err != nil {
		t.Fatal(err)
	}
	a := i.wait(t, "illusion", gen.Failed)
	if a.Message == nil || *a.Message != "The program is missing after the update." {
		t.Fatalf("view: %+v", a)
	}
	if i.git.fetches.Load() != 0 || i.tools.checks.Load() != 0 || a.RunMode == nil || *a.RunMode != gen.Desktop {
		t.Fatalf("fell back to a source run: fetches %d, %+v", i.git.fetches.Load(), a.RunMode)
	}
	if a.DesktopAvailable == nil || *a.DesktopAvailable {
		t.Fatalf("still listed as available: %+v", a.DesktopAvailable)
	}
}

// Quit waits for an install run and does not stop it; the app is not started again afterwards.
func TestStopAllWaitsForAnInstallRun(t *testing.T) {
	t.Setenv("TESTAPP_INSTALL_CHILD", "1500ms")
	i := newInstallRig(t)
	i.start(t)
	if err := i.m.RequestSelfUpdate("illusion", "4.0"); err != nil {
		t.Fatal(err)
	}
	i.waitLog(t, "install child pid")
	began := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	i.m.StopAll(ctx)
	if took := time.Since(began); took < 500*time.Millisecond {
		t.Fatalf("StopAll returned after %v, before the install ended", took)
	}
	if ctx.Err() != nil {
		t.Fatal("StopAll hit its limit")
	}
	a := i.app("illusion")
	if a.State != gen.Stopped || len(i.m.Running()) != 0 {
		t.Fatalf("after quit: %+v running %v", a, i.m.Running())
	}
	i.m.Wait(5 * time.Second)
	if i.app("illusion").State != gen.Stopped {
		t.Fatal("the app was started again after the quit")
	}
	// The install ended on its own, so its run is closed with code 0.
	runs, _ := i.m.Runs(context.Background(), "illusion")
	if len(runs) != 2 || runs[0].EndedAt == nil || runs[0].ExitCode == nil || *runs[0].ExitCode != 0 {
		t.Fatalf("runs: %+v", runs)
	}
}

// StopAll with a limit that is too short gives up and leaves the install run alone.
func TestStopAllLimitLeavesTheInstallRunning(t *testing.T) {
	t.Setenv("TESTAPP_INSTALL_CHILD", "2s")
	i := newInstallRig(t)
	i.start(t)
	if err := i.m.RequestSelfUpdate("illusion", "4.1"); err != nil {
		t.Fatal(err)
	}
	i.waitLog(t, "install child pid")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	i.m.StopAll(ctx)
	if a := i.app("illusion"); a.State != gen.Updating {
		t.Fatalf("the install was stopped: %+v", a)
	}
	i.wait(t, "illusion", gen.Stopped)
}

func TestScanOrphansLeavesAnAliveInstallRun(t *testing.T) {
	data := t.TempDir()
	db, err := store.Open(data+"/data.db", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.RecordSeen(ctx, []store.SeenApp{{Folder: "inst", ID: "inst"}, {Folder: "dead", ID: "dead"}}); err != nil {
		t.Fatal(err)
	}
	p, err := proc.Start(proc.Spec{Path: testutil.TestApp(t), Args: []string{"--sleep"}, Env: os.Environ(),
		Stdout: io.Discard, Stderr: io.Discard, Install: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop(time.Second)
	if _, err := db.InsertRun(ctx, store.Run{Folder: "inst", PID: p.PID, Group: p.Group, ProcStartTime: p.StartTime, StartedAt: time.Now(), Mode: "install"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRun(ctx, store.Run{Folder: "dead", PID: 999999, ProcStartTime: 1, StartedAt: time.Now(), Mode: "install"}); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, Config{Store: db, Publisher: &recorder{}, Topics: &topics{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Clock: time.Now, Tools: fakeTools{}, Git: fakeGit{}, DataDir: data, StopGrace: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if o := m.Orphans(); len(o) != 0 {
		t.Fatalf("an install run was listed as a leftover: %+v", o)
	}
	open, _ := db.OpenRuns(ctx)
	if len(open) != 1 || open[0].Folder != "inst" {
		t.Fatalf("open runs: %+v", open)
	}
	if err := m.StopOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	if !proc.Alive(p.PID, p.StartTime) {
		t.Fatal("StopOrphans ended the install run")
	}
}

func TestAppEnvDesktopUpdate(t *testing.T) {
	base := []string{"PATH=/bin", "HOMEBASE_DESKTOP_UPDATE=0"}
	if got := strings.Join(appEnv(base, "http://a.localhost:4300", "", false), " "); strings.Contains(got, "DESKTOP_UPDATE") {
		t.Fatalf("%s", got)
	}
	if got := strings.Join(appEnv(base, "http://a.localhost:4300", "t", true), " "); !strings.HasSuffix(got, " HOMEBASE_DESKTOP_UPDATE=1") ||
		strings.Count(got, "DESKTOP_UPDATE") != 1 {
		t.Fatalf("%s", got)
	}
}

func TestLimitText(t *testing.T) {
	for d, want := range map[time.Duration]string{10 * time.Minute: "10 minutes", time.Minute: "1 minute", 2 * time.Second: "2s", 90 * time.Second: "1m30s"} {
		if got := limitText(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}

// A StopAll during an install (the tray's "Stop all apps") ends that one install in Stopped. It
// leaves nothing behind: a later Start and a later install restart the app as usual.
func TestStopAllDuringInstallDoesNotAffectLaterInstalls(t *testing.T) {
	t.Setenv("TESTAPP_INSTALL_CHILD", "500ms")
	var skew atomic.Int64 // added to the clock, to pass the cooldown without waiting
	i := newInstallRig(t, func(cfg *Config) {
		cfg.InstallLimit = 5 * time.Second
		cfg.Clock = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	})
	i.start(t)
	if err := i.m.RequestSelfUpdate("illusion", "5.0"); err != nil {
		t.Fatal(err)
	}
	i.waitLog(t, "install child pid")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	i.m.StopAll(ctx)
	i.m.Wait(5 * time.Second)
	if a := i.app("illusion"); a.State != gen.Stopped || a.Installing != nil {
		t.Fatalf("after StopAll during the install: %+v", a)
	}

	// A later Start works, and a later install restarts the app.
	skew.Store(int64(time.Minute))
	if err := i.m.Start(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	i.wait(t, "illusion", gen.Running)
	if err := i.m.RequestSelfUpdate("illusion", "5.1"); err != nil {
		t.Fatal(err)
	}
	if a := i.wait(t, "illusion", gen.Running); a.Installing != nil {
		t.Fatalf("after the later install: %+v", a)
	}
	if !hasLine(i.logs(t), "args=--port") {
		t.Fatalf("restarted app: %v", i.logs(t))
	}
}
