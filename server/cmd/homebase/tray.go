package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/ATP-MiNTo/HomeBase/server/internal/tray"
)

// trayLink joins the tray, which owns the main thread, and run, which builds everything the tray
// shows. run says when it holds the data directory lock, so a second instance never shows a tray,
// and starts the controller once the tray is up.
type trayLink struct {
	locked     chan struct{}
	lockedOnce sync.Once
	up         chan struct{}
	ui         chan tray.UI
}

func newTrayLink() *trayLink {
	return &trayLink{locked: make(chan struct{}), up: make(chan struct{}), ui: make(chan tray.UI, 1)}
}

// acquired is called by run once it owns the data directory.
func (l *trayLink) acquired() {
	if l != nil {
		l.lockedOnce.Do(func() { close(l.locked) })
	}
}

// ready is called by the host when the tray is shown.
func (l *trayLink) ready(ui tray.UI) {
	l.ui <- ui
	close(l.up)
}

// attach starts the controller when the tray is up. The returned function stops it and waits for it
// to end, so run can call it on any exit path. Without a tray it does nothing.
func (l *trayLink) attach(ctx context.Context, cfg tray.Config) func() {
	if l == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case ui := <-l.ui:
			tray.NewController(cfg, ui).Run(ctx)
		case <-ctx.Done():
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// runFunc is run; tests replace it.
type runFunc func(context.Context, options, env) error

// execute runs HomeBase and returns the exit code. With a host (the tray is built in and not
// switched off) it runs the tray's loop on the calling goroutine, which must be the main thread,
// and run on another one:
//   - a second instance, or a start that fails before the data directory is locked, ends with no tray
//   - when run returns, the tray quits
//   - when the tray ends after it was shown, run is cancelled
//   - a tray that never shows leaves HomeBase as it is without one
func execute(ctx context.Context, o options, e env, host tray.Host, runner runFunc) int {
	if host == nil || o.noTray {
		return report(runner(ctx, o, e), e)
	}
	link := newTrayLink()
	e.tray = link
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	res := make(chan error, 1)
	go func() { res <- runner(runCtx, o, e) }()
	select {
	case err := <-res:
		return report(err, e)
	case <-link.locked:
	}

	var shown atomic.Bool
	out := make(chan error, 1)
	returned := make(chan struct{})
	go func() {
		err := <-res
		out <- err
		select {
		case <-link.up:
			host.Quit()
		case <-returned:
		}
	}()
	host.Run(func(ui tray.UI) { shown.Store(true); link.ready(ui) }, func() {
		if shown.Load() {
			cancel()
		}
	})
	close(returned)
	if !shown.Load() {
		fmt.Fprintln(e.stderr, "The tray did not start. HomeBase runs without it.")
	}
	return report(<-out, e)
}

func report(err error, e env) int {
	if err != nil {
		fmt.Fprintln(e.stderr, "homebase:", err)
		return 1
	}
	return 0
}
