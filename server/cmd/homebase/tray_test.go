package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/tray"
)

// fakeHost is a tray host: Run shows the tray (calls ready), then blocks until Quit or until
// leave is closed, the way a user leaving the tray ends it.
type fakeHost struct {
	show  bool
	leave chan struct{}
	quit  chan struct{}
	once  sync.Once
	ran   chan struct{}
	quits int
	mu    sync.Mutex
	menu  chan []tray.Item
}

func newFakeHost(show bool) *fakeHost {
	return &fakeHost{show: show, leave: make(chan struct{}), quit: make(chan struct{}),
		ran: make(chan struct{}, 1), menu: make(chan []tray.Item, 8)}
}

func (h *fakeHost) Run(ready func(tray.UI), onExit func()) {
	h.ran <- struct{}{}
	if !h.show {
		return
	}
	ready(fakeUI{h})
	select {
	case <-h.quit:
	case <-h.leave:
	}
	onExit()
}

func (h *fakeHost) Quit() {
	h.mu.Lock()
	h.quits++
	h.mu.Unlock()
	h.once.Do(func() { close(h.quit) })
}

type fakeUI struct{ h *fakeHost }

func (fakeUI) SetState(tray.State)        {}
func (fakeUI) SetTooltip(string)          {}
func (fakeUI) SetOnClick(func(id string)) {}
func (u fakeUI) SetMenu(items []tray.Item) {
	select {
	case u.h.menu <- items:
	default:
	}
}

type fakeApps struct{}

func (fakeApps) List() gen.AppList       { return gen.AppList{} }
func (fakeApps) StopAll(context.Context) {}

func testEnv() (env, *bytes.Buffer) {
	var errs bytes.Buffer
	return env{stderr: &errs}, &errs
}

func TestExecuteWithoutTray(t *testing.T) {
	e, errs := testEnv()
	for name, tc := range map[string]struct {
		host tray.Host
		o    options
	}{
		"no host": {nil, options{}},
		"no-tray": {newFakeHost(true), options{noTray: true}},
	} {
		called := false
		code := execute(context.Background(), tc.o, e, tc.host, func(_ context.Context, _ options, e env) error {
			called = true
			if e.tray != nil {
				t.Errorf("%s: run got a tray link", name)
			}
			return nil
		})
		if code != 0 || !called {
			t.Errorf("%s: code %d, called %v", name, code, called)
		}
		if h, ok := tc.host.(*fakeHost); ok && len(h.ran) != 0 {
			t.Errorf("%s: the tray ran", name)
		}
	}
	code := execute(context.Background(), options{noTray: true}, e, nil, func(context.Context, options, env) error {
		return errors.New("boom")
	})
	if code != 1 || !strings.Contains(errs.String(), "homebase: boom") {
		t.Errorf("code %d, stderr %q", code, errs.String())
	}
}

func TestSecondInstanceShowsNoTray(t *testing.T) {
	e, errs := testEnv()
	host := newFakeHost(true)
	// run returns before it reports the lock: the second-instance path.
	code := execute(context.Background(), options{}, e, host, func(context.Context, options, env) error {
		return errors.New("already running")
	})
	if code != 1 || len(host.ran) != 0 || !strings.Contains(errs.String(), "already running") {
		t.Errorf("code %d, tray ran %d, stderr %q", code, len(host.ran), errs.String())
	}
	code = execute(context.Background(), options{}, e, host, func(context.Context, options, env) error { return nil })
	if code != 0 || len(host.ran) != 0 {
		t.Errorf("code %d, tray ran %d", code, len(host.ran))
	}
}

func TestTrayQuitsWhenRunReturns(t *testing.T) {
	e, _ := testEnv()
	host := newFakeHost(true)
	finish := make(chan struct{})
	hub := events.NewHub(events.Options{})
	done := make(chan int, 1)
	go func() {
		done <- execute(context.Background(), options{}, e, host, func(ctx context.Context, _ options, e env) error {
			e.tray.acquired()
			wait := e.tray.attach(ctx, tray.Config{Apps: fakeApps{}, Events: hub,
				HomeURL: func() string { return "" }, Open: func(string) error { return nil }, Quit: func() {}})
			defer wait()
			<-finish
			return nil
		})
	}()
	select {
	case items := <-host.menu:
		if len(items) == 0 || items[0].Label != "HomeBase is running" {
			t.Errorf("menu %+v", items)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the controller never rendered the menu")
	}
	close(finish)
	select {
	case code := <-done:
		if code != 0 || host.quits != 1 {
			t.Errorf("code %d, quits %d", code, host.quits)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("execute did not return after run did")
	}
}

func TestRunStopsWhenTheTrayEnds(t *testing.T) {
	e, _ := testEnv()
	host := newFakeHost(true)
	close(host.leave)
	code := execute(context.Background(), options{}, e, host, func(ctx context.Context, _ options, e env) error {
		e.tray.acquired()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
			return errors.New("run was not cancelled")
		}
	})
	if code != 0 {
		t.Errorf("code %d", code)
	}
}

func TestTrayThatDoesNotShowLeavesRunAlone(t *testing.T) {
	e, errs := testEnv()
	host := newFakeHost(false)
	code := execute(context.Background(), options{}, e, host, func(ctx context.Context, _ options, e env) error {
		e.tray.acquired()
		select {
		case <-ctx.Done():
			return errors.New("run was cancelled")
		case <-time.After(100 * time.Millisecond):
			return nil
		}
	})
	if code != 0 || host.quits != 0 || !strings.Contains(errs.String(), "The tray did not start") {
		t.Errorf("code %d, quits %d, stderr %q", code, host.quits, errs.String())
	}
}

func TestAttachWithoutTrayDoesNothing(*testing.T) {
	var l *trayLink
	l.acquired()
	l.attach(context.Background(), tray.Config{})()
}
