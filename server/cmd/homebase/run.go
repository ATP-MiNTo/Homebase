package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"

	webui "github.com/ATP-MiNTo/HomeBase/server"
	"github.com/ATP-MiNTo/HomeBase/server/internal/api"
	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/autostart"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/github"
	"github.com/ATP-MiNTo/HomeBase/server/internal/gitops"
	notifyhub "github.com/ATP-MiNTo/HomeBase/server/internal/hub"
	"github.com/ATP-MiNTo/HomeBase/server/internal/logging"
	"github.com/ATP-MiNTo/HomeBase/server/internal/netguard"
	"github.com/ATP-MiNTo/HomeBase/server/internal/notices"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxy"
	"github.com/ATP-MiNTo/HomeBase/server/internal/registry"
	"github.com/ATP-MiNTo/HomeBase/server/internal/secrets"
	"github.com/ATP-MiNTo/HomeBase/server/internal/settings"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/supervisor"
	"github.com/ATP-MiNTo/HomeBase/server/internal/tools"
	"github.com/ATP-MiNTo/HomeBase/server/internal/tray"
)

// listenAddr is HomeBase's only address. The port is fixed: every app's browser data is tied to it.
const listenAddr = "127.0.0.1:4300"

type env struct {
	stdout, stderr io.Writer
	open           func(url string) error
	clock          func() time.Time
	rand           io.Reader
	version        string
	// prompt reads the passphrase of the encrypted secrets file when there is no keychain.
	prompt secrets.Prompter
	// tray is nil when there is no tray. run reports the lock to it and starts its controller.
	tray *trayLink
}

func launchURL(token string) string {
	return api.HomeOrigin + "/auth/launch#t=" + token
}

func run(ctx context.Context, o options, e env) (runErr error) {
	ctx, quit := context.WithCancel(ctx)
	defer quit()

	dir, err := expandHome(o.dataDir)
	if err != nil {
		return fmt.Errorf("resolve data dir: %w", err)
	}
	if err := prepareDataDir(dir); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(dir, "homebase.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return fmt.Errorf("lock data dir: %w", err)
	}
	if !locked {
		return openRunning(dir, o, e)
	}
	defer func() { _ = lock.Unlock() }()
	e.tray.acquired()
	if err := checkPrivateFiles(dir); err != nil {
		return err
	}

	// A start at sign-in has no terminal, so the log goes to a file as well. The file is opened
	// under the lock, so a second instance never rotates the running one's log.
	out := e.stdout
	logFile, logErr := logging.OpenFile(filepath.Join(dir, "logs", logging.FileName), logging.MaxFileSize)
	if logErr == nil {
		defer func() { _ = logFile.Close() }()
		out = logging.Tee(e.stdout, logFile)
	}
	log := slog.New(logging.NewRedactingHandler(slog.NewJSONHandler(out, nil)))
	if logErr != nil {
		log.Warn("log file unavailable: logging to the console only", "err", logErr)
	}
	defer func() {
		if runErr != nil {
			log.Error("exit", "err", runErr)
		}
	}()
	guard := netguard.New()
	fk, err := startFakes(o, guard)
	if err != nil {
		return fmt.Errorf("fakes: %w", err)
	}
	var sec secrets.Store
	if fk != nil {
		sec = fk.secrets
		log.Warn("running with the fake GitHub", "api", fk.apiBase)
	} else {
		var backend string
		if sec, backend, err = secrets.Open(dir, e.rand, e.prompt, log); err != nil {
			return fmt.Errorf("secrets: %w", err)
		}
		log.Info("secrets backend", "backend", backend)
	}

	db, err := store.Open(filepath.Join(dir, "data.db"), e.clock)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error("close database", "err", err)
		}
	}()

	ln, err := net.Listen("tcp4", listenAddr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) || isAddrInUse(err) {
			return fmt.Errorf("port 4300 is busy%s; HomeBase never moves to another port", holderText(4300))
		}
		return fmt.Errorf("listen on %s: %w", listenAddr, err)
	}
	defer func() { _ = ln.Close() }()

	key, err := auth.LoadOrCreateKey(sec, e.rand)
	if err != nil {
		return fmt.Errorf("session key: %w", err)
	}
	sessions := auth.NewSessions(key, e.clock, e.rand, db, log)
	if err := sessions.Load(ctx); err != nil {
		return err
	}
	launcher, err := auth.NewLauncher(filepath.Join(dir, "launch.token"), 4300, e.clock, e.rand, log)
	if err != nil {
		return fmt.Errorf("launch token: %w", err)
	}
	defer func() { _ = launcher.Close() }()

	// Start at login manages a real login item, which the e2e fakes must never touch.
	var login api.LoginItemService
	if fk == nil {
		if item, err := loginItem(o, os.Executable, os.Getenv("PATH")); err != nil {
			log.Warn("start at login unavailable", "err", err)
		} else {
			login = autostart.New(item)
		}
	}

	hub := events.NewHub(events.Options{Replay: []string{events.Apps}})
	conf, err := settings.Load(ctx, db, o.appsDir)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	// New notifications, for the tray's dot and the Settings slider (read once, then kept in memory).
	news, err := notices.Load(ctx, notices.Config{Store: db, Publisher: hub, Log: log, Now: e.clock})
	if err != nil {
		return fmt.Errorf("notifications: %w", err)
	}
	// GitHub sign-in, the repository list and clones (TECH_SPEC 10, 7.5, 7.6). Outbound HTTP goes
	// through netguard only; git gets the token through askpass, for one command at a time.
	httpClient := guard.Client()
	ghAPI := &github.Client{HTTP: httpClient}
	var endpoints auth.Endpoints
	git := &gitops.Git{NoHooksDir: filepath.Join(dir, "no-hooks"), Warn: log.Warn}
	if err := os.MkdirAll(git.NoHooksDir, 0o700); err != nil {
		log.Warn("hooks stay off through a missing path", "err", err)
		git.NoHooksDir = ""
	}
	if fk != nil {
		ghAPI.APIBase, endpoints, git.CloneBase = fk.apiBase, fk.endpoints, fk.cloneBase
	}
	signIn := auth.NewGitHub(auth.GitHubConfig{Secrets: sec, States: db, HTTP: httpClient, API: ghAPI,
		Endpoints: endpoints, Clock: e.clock, Rand: e.rand, Port: 4300})
	git.Token = signIn.GitToken
	if exe, err := os.Executable(); err == nil {
		git.Askpass = exe
	} else {
		log.Warn("askpass unavailable: git uses its own credentials only", "err", err)
	}
	// Each run of an app gets its own token for the notification hub (TECH_SPEC 11.5).
	hubTokens := notifyhub.NewTokens(e.rand)
	apps, err := supervisor.New(ctx, supervisor.Config{
		Store: db, Publisher: hub, Topics: hub, Log: log, Clock: e.clock,
		Tools: tools.New(nil), Git: git, DataDir: dir, Tokens: hubTokens,
	})
	if err != nil {
		return fmt.Errorf("load apps: %w", err)
	}
	hub.SetSnapshot(apps.LogSnapshot)
	notifier := notifyhub.New(notifyhub.Config{Store: db, Apps: apps, Updater: apps, Tokens: hubTokens, Publisher: hub, Notices: news,
		Log: log, Clock: e.clock, Rand: e.rand})
	apps.SetObserver(notifier)
	// Deferred before stopApps, so it runs after every app stopped and before the database closes:
	// no worker writes a status once the database is gone.
	defer notifier.Close()
	hubAPI, err := notifier.Handler()
	if err != nil {
		return fmt.Errorf("notification hub: %w", err)
	}
	// On quit, Ctrl+C or shutdown every app stops before HomeBase exits.
	var stopOnce sync.Once
	stopApps := func() {
		stopOnce.Do(func() {
			// An install run is waited for, up to what is left of its limit.
			extra := apps.QuitLimit()
			stopCtx, cancel := context.WithTimeout(context.Background(), 2*supervisor.StopGrace+extra)
			defer cancel()
			apps.StopAll(stopCtx)
			apps.Wait(5*time.Second + extra)
		})
	}
	defer stopApps()
	reg := registry.New(git.Origin, apps, log)
	conf.SetWatcher(reg)
	apps.SetReloader(reg.Reload)
	if err := reg.Start(ctx, conf.AppsDir()); err != nil {
		return fmt.Errorf("watch apps folder %s: %w", conf.AppsDir(), err)
	}
	// Deferred after the database's Close, so it runs before it: no timer reads a folder and
	// records it once the database is closed.
	defer reg.Close()

	addRepos := github.NewService(github.ServiceConfig{API: ghAPI, Tokens: signIn, Git: git, Publish: hub,
		AppsDir: conf.AppsDir, TempDir: registry.TempDir, Clock: e.clock, Log: log, Event: events.Clone, Base: ctx})
	defer addRepos.Wait()

	handler, err := api.New(api.Config{
		Version:       e.version,
		Sessions:      sessions,
		Launcher:      launcher,
		Store:         db,
		Apps:          apps,
		Settings:      conf,
		LoginItem:     login,
		GitHub:        gitHubService{signIn, addRepos},
		Open:          openService{apps, notifier},
		Notifications: db,
		Notices:       news,
		Hub:           hubAPI,
		Proxy:         proxy.New(apps, log),
		Events:        hub,
		Web:           webui.WebFS(),
		Quit:          quit,
		Log:           log,
		Clock:         e.clock,
	})
	if err != nil {
		return err
	}
	srv := newHTTPServer(handler, log)
	srv.RegisterOnShutdown(hub.Close)

	rotateCtx, stopRotate := context.WithCancel(ctx)
	rotated := make(chan struct{})
	go func() {
		defer close(rotated)
		launcher.Run(rotateCtx)
	}()
	defer func() {
		stopRotate()
		<-rotated
	}()

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	waitTray := e.tray.attach(ctx, tray.Config{
		Apps:        apps,
		Events:      hub,
		News:        news,
		Now:         e.clock,
		HomeURL:     func() string { return launchURL(launcher.Current()) },
		Open:        e.open,
		Quit:        quit,
		Log:         log,
		StopTimeout: 2 * supervisor.StopGrace,
		StopExtra:   apps.QuitLimit,
	})
	defer waitTray()
	openPage(launchURL(launcher.Current()), o, e)
	log.Info("listening", "addr", ln.Addr().String(), "version", e.version)

	select {
	case err := <-served:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	stopApps()
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	log.Info("stopped")
	return nil
}

// fakes is what the e2e build's --fake replaces: an in-memory vault, the fake GitHub's addresses
// and a folder of bare repositories to clone from.
type fakes struct {
	secrets   secrets.Store
	apiBase   string
	endpoints auth.Endpoints
	cloneBase string
}

// startFakes is replaced in the e2e build. Everywhere else there are no fakes.
var startFakes = func(options, *netguard.Guard) (*fakes, error) { return nil, nil }

// gitHubService joins sign-in and Add from GitHub into the API's GitHubService.
type gitHubService struct {
	*auth.GitHub
	*github.Service
}

// openService joins the supervisor's routes and the hub's open call into the API's OpenService.
type openService struct {
	*supervisor.Manager
	*notifyhub.Service
}

func openPage(url string, o options, e env) {
	if o.noBrowser {
		fmt.Fprintln(e.stderr, "Open", url)
		return
	}
	if err := e.open(url); err != nil {
		fmt.Fprintf(e.stderr, "Could not open the browser (%v). Open %s\n", err, url)
	}
}

func newHTTPServer(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		// WriteTimeout stays unset on purpose: SSE, proxied streams and websockets are long-lived.
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 64 << 10,
		ErrorLog:       slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

// openRunning handles a second start: it opens the browser on the running instance with the
// newest launch token, then exits.
func openRunning(dir string, o options, e env) error {
	lf, err := auth.ReadLaunchFile(filepath.Join(dir, "launch.token"))
	if err != nil {
		return fmt.Errorf("HomeBase is already running but its launch file is unreadable: %w", err)
	}
	openPage(launchURL(lf.Token), o, e)
	return nil
}
