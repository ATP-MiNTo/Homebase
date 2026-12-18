package supervisor

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
	"github.com/ATP-MiNTo/HomeBase/server/internal/registry"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
	"github.com/ATP-MiNTo/HomeBase/server/internal/update"
)

func TestChooseMode(t *testing.T) {
	for _, c := range []struct {
		declared, found, lastGood bool
		want                      runMode
	}{
		{false, false, false, modeSource},
		{false, true, false, modeSource},
		{true, false, false, modeSource},
		{true, true, false, modeDesktop},
		{true, true, true, modeSource},
		{false, false, true, modeSource},
	} {
		if got := chooseMode(c.declared, c.found, c.lastGood); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestResolveDesktop(t *testing.T) {
	local, files, home, sys := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	env := DesktopEnv{
		Getenv: func(k string) string {
			return map[string]string{"LOCALAPPDATA": local, "ProgramFiles": files}[k]
		},
		Home:               func() (string, error) { return home, nil },
		SystemApplications: sys,
	}
	writeFile(t, filepath.Join(local, "Programs", "Illusion", "illusion.exe"))
	writeFile(t, filepath.Join(local, "Tauri", "Tauri.exe"))

	writeFile(t, filepath.Join(files, "Illusion", "illusion.exe"))
	writeFile(t, filepath.Join(home, "Applications", "Illusion.app", "Contents", "MacOS", "illusion"))
	writeFile(t, filepath.Join(sys, "Illusion.app", "Contents", "MacOS", "illusion"))
	if err := os.MkdirAll(filepath.Join(files, "Dir.exe"), 0o700); err != nil {
		t.Fatal(err)
	}
	canon := func(p string) string {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	ok := []struct{ goos, path, want string }{
		{
			"windows", `%LOCALAPPDATA%\Programs\Illusion\illusion.exe`,
			filepath.Join(local, "Programs", "Illusion", "illusion.exe"),
		},
		{
			"windows", `%localappdata%\Programs\Illusion\illusion.exe`,
			filepath.Join(local, "Programs", "Illusion", "illusion.exe"),
		},
		{"windows", `%LOCALAPPDATA%\Tauri\Tauri.exe`, filepath.Join(local, "Tauri", "Tauri.exe")},
		{"windows", `%ProgramFiles%\Illusion\illusion.exe`, filepath.Join(files, "Illusion", "illusion.exe")},
		{"darwin", "~/Applications/Illusion.app/Contents/MacOS/illusion", filepath.Join(home, "Applications", "Illusion.app", "Contents", "MacOS", "illusion")},
		{"darwin", "/Applications/Illusion.app/Contents/MacOS/illusion", filepath.Join(sys, "Illusion.app", "Contents", "MacOS", "illusion")},
	}
	for _, c := range ok {
		got, err := resolveDesktop(env, c.goos, c.path)
		if err != nil || got != canon(c.want) {
			t.Errorf("%s %s: %q %v", c.goos, c.path, got, err)
		}
	}

	bad := []struct {
		name, goos, path string
		env              DesktopEnv
		want             error
	}{
		{"missing file", "windows", `%ProgramFiles%\Nope\x.exe`, env, errDesktopNotFound},
		{"directory", "windows", `%ProgramFiles%\Dir.exe`, env, errDesktopNotFile},
		{"dotdot", "windows", `%ProgramFiles%\..\x.exe`, env, errDesktopPath},
		{"other variable", "windows", `%APPDATA%\Programs\x.exe`, env, errDesktopPath},
		{"second variable", "windows", `%ProgramFiles%\%TEMP%\x.exe`, env, errDesktopPath},
		{"forward slash", "windows", `%ProgramFiles%\a/b.exe`, env, errDesktopPath},
		{"empty segment", "windows", `%ProgramFiles%\\x.exe`, env, errDesktopPath},
		{"localappdata unset", "windows", `%LOCALAPPDATA%\Programs\Illusion\illusion.exe`,
			DesktopEnv{Getenv: func(string) string { return "" }}, errDesktopRoot},
		{"localappdata relative", "windows", `%LOCALAPPDATA%\Programs\Illusion\illusion.exe`,
			DesktopEnv{Getenv: func(string) string { return "relative" }}, errDesktopRoot},
		{"programfiles unset", "windows", `%ProgramFiles%\Illusion\illusion.exe`,
			DesktopEnv{Getenv: func(string) string { return "" }}, errDesktopRoot},
		{"no home", "darwin", "~/Applications/Illusion.app/Contents/MacOS/illusion",
			DesktopEnv{Home: func() (string, error) { return "", errors.New("no home") }}, errDesktopRoot},
		{"mac dotdot", "darwin", "/Applications/../x/Contents/MacOS/illusion", env, errDesktopPath},
		{"mac other root", "darwin", "/opt/Illusion.app/Contents/MacOS/illusion", env, errDesktopPath},
		{"linux", "linux", "/Applications/Illusion.app/Contents/MacOS/illusion", env, errDesktopPath},
	}
	for _, c := range bad {
		if got, err := resolveDesktop(c.env, c.goos, c.path); !errors.Is(err, c.want) || got != "" {
			t.Errorf("%s: %q %v, want %v", c.name, got, err, c.want)
		}
	}
}

func TestResolveDesktopLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("execute bits and symbolic links need a Unix file system")
	}
	home, bin, opt := t.TempDir(), t.TempDir(), t.TempDir()
	homeFn := func() (string, error) { return home, nil }
	env := DesktopEnv{Home: homeFn, SystemBin: bin, SystemOpt: opt}
	writeFile(t, filepath.Join(bin, "illusion"))
	writeFile(t, filepath.Join(opt, "Illusion", "illusion"))
	writeFile(t, filepath.Join(opt, "Illusion", "lib", "deep"))
	writeFile(t, filepath.Join(home, ".local", "bin", "Illusion"))
	writeFile(t, filepath.Join(home, "Applications", "Illusion.AppImage"))
	if err := os.WriteFile(filepath.Join(bin, "plain"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	canon := func(p string) string {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	ok := []struct{ path, want string }{
		{"/usr/bin/illusion", filepath.Join(bin, "illusion")},
		{"/opt/Illusion/illusion", filepath.Join(opt, "Illusion", "illusion")},
		{"/opt/Illusion/lib/deep", filepath.Join(opt, "Illusion", "lib", "deep")},
		{"~/.local/bin/Illusion", filepath.Join(home, ".local", "bin", "Illusion")},
		{"~/Applications/Illusion.AppImage", filepath.Join(home, "Applications", "Illusion.AppImage")},
	}
	for _, c := range ok {
		if got, err := resolveDesktop(env, "linux", c.path); err != nil || got != canon(c.want) {
			t.Errorf("%s: %q %v", c.path, got, err)
		}
	}
	noHome := DesktopEnv{Home: func() (string, error) { return "", errors.New("no home") }}
	bad := []struct {
		name, path string
		env        DesktopEnv
		want       error
	}{
		{"missing", "/usr/bin/nope", env, errDesktopNotFound},
		{"not executable", "/usr/bin/plain", env, errDesktopNotExec},
		{"directory", "/opt/Illusion/lib", env, errDesktopNotFile},
		{"dotdot", "/usr/bin/../x", env, errDesktopPath},
		{"percent", "/opt/%HOME%/x", env, errDesktopPath},
		{"backslash", `/opt/a\b`, env, errDesktopPath},
		{"other root", "/usr/local/bin/x", env, errDesktopPath},
		{"mac path", "/Applications/A.app/Contents/MacOS/a", env, errDesktopPath},
		{"no home", "~/.local/bin/Illusion", noHome, errDesktopRoot},
	}
	for _, c := range bad {
		if got, err := resolveDesktop(c.env, "linux", c.path); !errors.Is(err, c.want) || got != "" {
			t.Errorf("%s: %q %v, want %v", c.name, got, err, c.want)
		}
	}
}

func TestResolveDesktopLinuxRefusesLinkOutOfRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	root, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "evil"))
	if err := os.MkdirAll(filepath.Join(root, "App"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "App", "app")
	if err := os.Symlink(filepath.Join(outside, "evil"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "evil"), filepath.Join(root, "evil")); err != nil {
		t.Fatal(err)
	}
	env := DesktopEnv{SystemOpt: root, SystemBin: root}
	for _, p := range []string{"/opt/App/app", "/usr/bin/evil"} {
		if _, err := resolveDesktop(env, "linux", p); !errors.Is(err, errDesktopEscapes) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestResolveDesktopRefusesLinkOutOfRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	local, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "evil.exe"))
	writeFile(t, filepath.Join(local, "Programs", "Real", "real.exe"))
	dir := filepath.Join(local, "Programs", "Illusion")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "evil.exe"), filepath.Join(dir, "illusion.exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(local, "Programs", "Real", "real.exe"), filepath.Join(dir, "inside.exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(local, "Programs", "Linked")); err != nil {
		t.Fatal(err)
	}
	env := DesktopEnv{Getenv: func(string) string { return local }}
	if _, err := resolveDesktop(env, "windows", `%LOCALAPPDATA%\Programs\Illusion\illusion.exe`); !errors.Is(err, errDesktopEscapes) {
		t.Fatalf("file link out of the root: %v", err)
	}
	if _, err := resolveDesktop(env, "windows", `%LOCALAPPDATA%\Programs\Linked\evil.exe`); !errors.Is(err, errDesktopEscapes) {
		t.Fatalf("folder link out of the root: %v", err)
	}
	if got, err := resolveDesktop(env, "windows", `%LOCALAPPDATA%\Programs\Illusion\inside.exe`); err != nil || filepath.Base(got) != "real.exe" {
		t.Fatalf("link inside the root: %q %v", got, err)
	}
}

// countingGit counts the calls a source run makes and a desktop run must not.
type countingGit struct {
	fakeGit
	fetches, heads atomic.Int32
}

func (g *countingGit) Fetch(ctx context.Context, d, b string) (update.FetchResult, error) {
	g.fetches.Add(1)
	return g.fakeGit.Fetch(ctx, d, b)
}

func (g *countingGit) Head(ctx context.Context, d string) (string, error) {
	g.heads.Add(1)
	return g.fakeGit.Head(ctx, d)
}

type countingTools struct {
	fakeTools
	checks atomic.Int32
}

func (c *countingTools) Check(ctx context.Context, r []manifest.Requirement) error {
	c.checks.Add(1)
	return c.fakeTools.Check(ctx, r)
}

// desktopRig lists an approved app whose desktop build is a copy of the test app installed under
// a temporary %LOCALAPPDATA%. The start command is a program that does not exist, so a source run
// fails and the tests can tell the two apart.
type desktopRig struct {
	*rig
	git   *countingGit
	tools *countingTools
	root  string
	exe   string
}

const winPath = `%LOCALAPPDATA%\Programs\Illusion\illusion.exe`

func newDesktopRig(t *testing.T, install bool, mutate ...func(*Config)) *desktopRig {
	t.Helper()
	d := &desktopRig{git: &countingGit{}, tools: &countingTools{}, root: t.TempDir()}
	d.exe = filepath.Join(d.root, "Programs", "Illusion", "illusion.exe")
	if install {
		d.install(t)
	}
	d.rig = newRig(t, func(c *Config) {
		c.GOOS, c.Git, c.Tools = "windows", d.git, d.tools
		c.Desktop = DesktopEnv{Getenv: func(string) string { return d.root }}
		for _, f := range mutate {
			f(c)
		}
	})
	return d
}

func (d *desktopRig) install(t *testing.T) {
	t.Helper()
	src, err := os.Open(testutil.TestApp(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	if err := os.MkdirAll(filepath.Dir(d.exe), 0o700); err != nil {
		t.Fatal(err)
	}
	dst, err := os.OpenFile(d.exe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
}

func (d *desktopRig) add(t *testing.T, id, desktop string) {
	t.Helper()
	d.addWith(t, id, desktop, false)
}

// addWith is add for an app that may opt in to installing its updates through HomeBase.
func (d *desktopRig) addWith(t *testing.T, id, desktop string, update bool) {
	t.Helper()
	cmd := []string{testutil.TestApp(t), "--exit", "9"}
	e := registry.Entry{Folder: id, HasManifest: true, Origin: "https://github.com/o/" + id + ".git",
		Manifest: &manifest.Manifest{Protocol: 1, ID: id, Name: "App " + id, Branch: "main", Health: "/",
			Start:    manifest.Start{Unix: cmd, Windows: cmd},
			Desktop:  manifest.Desktop{Windows: desktop, Update: update},
			Requires: []manifest.Requirement{{Tool: "go"}}}}
	if err := os.MkdirAll(filepath.Join(d.apps, id), 0o700); err != nil {
		t.Fatal(err)
	}
	d.m.Replace(d.apps, []registry.Entry{e})
	d.m.mu.Lock()
	fp := d.m.fingerprint(d.m.apps[id])
	d.m.mu.Unlock()
	if err := d.m.Approve(context.Background(), id, fp); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopRun(t *testing.T) {
	d := newDesktopRig(t, true)
	d.add(t, "illusion", winPath)
	listed := d.app("illusion")
	if listed.Desktop == nil || *listed.Desktop != winPath || listed.DesktopAvailable == nil || !*listed.DesktopAvailable || listed.RunMode != nil {
		t.Fatalf("before the first start: %+v", listed)
	}
	if err := d.m.Start(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	a := d.wait(t, "illusion", gen.Running)
	if a.RunMode == nil || *a.RunMode != gen.Desktop || a.Update == nil || *a.Update != gen.DesktopApp || a.OfferLastGood {
		t.Fatalf("desktop run view: %+v", a)
	}
	logs, _ := d.m.Logs(context.Background(), "illusion")
	port := d.m.Route("illusion").Port
	if !contains(logs, "args=--port "+itoa(port)) || contains(logs, "no-browser") || !contains(logs, "HOMEBASE_URL=http://illusion.localhost:4300") {
		t.Fatalf("logs %v", logs)
	}
	if d.git.fetches.Load() != 0 || d.git.heads.Load() != 0 || d.tools.checks.Load() != 0 {
		t.Fatalf("a desktop run touched git or tools: %d %d %d", d.git.fetches.Load(), d.git.heads.Load(), d.tools.checks.Load())
	}
	runs, err := d.m.Runs(context.Background(), "illusion")
	if err != nil || len(runs) != 1 || runs[0].Update != gen.DesktopApp || runs[0].Commit != "" {
		t.Fatalf("runs %+v %v", runs, err)
	}
	if err := d.m.Stop(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	stopped := d.wait(t, "illusion", gen.Stopped)
	if stopped.RunMode == nil || *stopped.RunMode != gen.Desktop || stopped.OfferLastGood {
		t.Fatalf("after stop: %+v", stopped)
	}
	// Restart of a desktop app is a desktop run again.
	if err := d.m.Restart(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	d.wait(t, "illusion", gen.Running)
	if d.git.fetches.Load() != 0 {
		t.Fatal("restart fetched")
	}
}

func TestDesktopMissingFallsBackToSource(t *testing.T) {
	d := newDesktopRig(t, false)
	d.add(t, "illusion", winPath)
	if a := d.app("illusion"); a.DesktopAvailable == nil || *a.DesktopAvailable {
		t.Fatalf("listed as available: %+v", a)
	}
	if err := d.m.Start(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	a := d.wait(t, "illusion", gen.Failed) // the source command exits 9
	if a.RunMode == nil || *a.RunMode != gen.Source || d.git.fetches.Load() != 1 || d.tools.checks.Load() != 1 {
		t.Fatalf("source run expected: %+v fetches %d", a, d.git.fetches.Load())
	}
	if a.ExitCode == nil || *a.ExitCode != 9 {
		t.Fatalf("exit %+v", a.ExitCode)
	}
}

// A build installed after the scan is found at Start, and one removed after the scan is not
// launched.
func TestDesktopAvailabilityIsCheckedAtStart(t *testing.T) {
	d := newDesktopRig(t, false)
	d.add(t, "illusion", winPath)
	d.install(t)
	if a := d.app("illusion"); *a.DesktopAvailable {
		t.Fatal("the list read the file system")
	}
	if err := d.m.Start(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	a := d.wait(t, "illusion", gen.Running)
	if *a.RunMode != gen.Desktop || !*a.DesktopAvailable || d.git.fetches.Load() != 0 {
		t.Fatalf("%+v", a)
	}
	if err := d.m.Stop(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	d.wait(t, "illusion", gen.Stopped)
	if err := os.Remove(d.exe); err != nil {
		t.Fatal(err)
	}
	if err := d.m.Start(context.Background(), "illusion"); err != nil {
		t.Fatal(err)
	}
	f := d.wait(t, "illusion", gen.Failed)
	if *f.RunMode != gen.Source || *f.DesktopAvailable || d.git.fetches.Load() != 1 {
		t.Fatalf("%+v", f)
	}
}

func TestDesktopPathIsApproved(t *testing.T) {
	d := newDesktopRig(t, true)
	d.add(t, "illusion", winPath)
	before := d.app("illusion").Fingerprint
	other := `%LOCALAPPDATA%\Programs\Illusion\other.exe`
	e := d.m.apps["illusion"].entry
	man := *e.Manifest
	man.Desktop = manifest.Desktop{Windows: other}
	e.Manifest = &man
	d.m.Change(e, true)
	a := d.app("illusion")
	if a.State != gen.NeedsApproval || *a.Fingerprint == *before {
		t.Fatalf("a changed desktop path kept its approval: %+v", a)
	}
	if err := d.m.Start(context.Background(), "illusion"); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("start: %v", err)
	}
	// Only the path for this OS counts: a macOS path does not change a Windows fingerprint.
	man.Desktop = manifest.Desktop{Windows: winPath, MacOS: "/Applications/I.app/Contents/MacOS/i"}
	e.Manifest = &man
	d.m.Change(e, true)
	if a := d.app("illusion"); a.State != gen.Stopped || *a.Fingerprint != *before {
		t.Fatalf("%+v", a)
	}
}

func TestLastGoodStartIsASourceRun(t *testing.T) {
	d := newDesktopRig(t, true)
	d.add(t, "illusion", winPath)
	if mode := chooseMode(true, true, true); mode != modeSource {
		t.Fatal(mode)
	}
	d.m.mu.Lock()
	a := d.m.apps["illusion"]
	a.state, a.update, a.lastMode = gen.Failed, gen.DesktopApp, modeDesktop
	offered := d.m.offerLastGood(a)
	d.m.mu.Unlock()
	if offered {
		t.Fatal("last working version offered after a desktop run")
	}
	if err := d.m.StartLastGood(context.Background(), "illusion"); !errors.Is(err, ErrNoLastGood) {
		t.Fatalf("%v", err)
	}
}

// A desktop build that hands its launch to a copy that is already open ends before its first
// health answer with code 75, or 0. That is a failure with its own message, not a stop.
func TestDesktopAlreadyOpenHandoff(t *testing.T) {
	for _, code := range []string{"75", "0"} {
		t.Run("exit "+code, func(t *testing.T) {
			t.Setenv("TESTAPP_EXIT", code)
			d := newDesktopRig(t, true)
			d.add(t, "illusion", winPath)
			if err := d.m.Start(context.Background(), "illusion"); err != nil {
				t.Fatal(err)
			}
			a := d.wait(t, "illusion", gen.Failed)
			want := "App illusion is already open without HomeBase. Close it, then start it here so it gets notifications."
			if a.Message == nil || *a.Message != want {
				t.Fatalf("message %v", a.Message)
			}
			if a.RunMode == nil || *a.RunMode != gen.Desktop {
				t.Fatalf("mode %+v", a.RunMode)
			}
		})
	}
}

// Any other exit before ready keeps the ordinary failure text, and a source run that exits 0 is
// still a stop.
func TestHandoffRuleIsForDesktopRunsOnly(t *testing.T) {
	t.Run("desktop exit 3", func(t *testing.T) {
		t.Setenv("TESTAPP_EXIT", "3")
		d := newDesktopRig(t, true)
		d.add(t, "illusion", winPath)
		if err := d.m.Start(context.Background(), "illusion"); err != nil {
			t.Fatal(err)
		}
		a := d.wait(t, "illusion", gen.Failed)
		if a.Message == nil || *a.Message != "The app ended before it was ready: the app exited with code 3." {
			t.Fatalf("message %v", a.Message)
		}
	})
	t.Run("source exit 0", func(t *testing.T) {
		t.Setenv("TESTAPP_EXIT", "0")
		d := newDesktopRig(t, false) // no build installed: a source run
		d.add(t, "illusion", winPath)
		if err := d.m.Start(context.Background(), "illusion"); err != nil {
			t.Fatal(err)
		}
		a := d.wait(t, "illusion", gen.Stopped)
		if a.RunMode == nil || *a.RunMode != gen.Source || a.Message == nil || *a.Message != "the app exited with code 0" {
			t.Fatalf("source run: %+v", a)
		}
	})
}

// The mode of the latest run is stored, and a new Manager shows it before the first start; a
// leftover process is listed with its mode.
func TestRunModeSurvivesRestart(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if err := r.db.RecordSeen(ctx, []store.SeenApp{{Folder: "illusion"}, {Folder: "room"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, run := range []store.Run{
		{Folder: "illusion", PID: 1, Port: 5000, StartedAt: now, Mode: "source"},
		{Folder: "illusion", PID: 2, Port: 5000, StartedAt: now.Add(time.Second), Mode: "desktop"},
		{Folder: "room", PID: 3, Port: 5001, StartedAt: now},
	} {
		id, err := r.db.InsertRun(ctx, run)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.db.EndRun(ctx, id, now.Add(time.Minute), nil); err != nil {
			t.Fatal(err)
		}
	}
	m2, err := New(ctx, r.m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cmd := []string{testutil.TestApp(t)}
	var entries []registry.Entry
	for _, id := range []string{"illusion", "room", "fresh"} {
		entries = append(entries, registry.Entry{Folder: id, HasManifest: true, Manifest: &manifest.Manifest{
			Protocol: 1, ID: id, Name: id, Branch: "main", Health: "/", Start: manifest.Start{Unix: cmd, Windows: cmd}}})
	}
	m2.Replace(r.apps, entries)
	got := map[string]*gen.RunMode{}
	for _, a := range m2.List().Apps {
		got[a.Folder] = a.RunMode
	}
	if got["illusion"] == nil || *got["illusion"] != gen.Desktop || got["room"] == nil || *got["room"] != gen.Source || got["fresh"] != nil {
		t.Fatalf("modes %v %v %v", got["illusion"], got["room"], got["fresh"])
	}
}
