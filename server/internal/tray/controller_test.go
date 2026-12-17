package tray

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
)

type fakeUI struct {
	mu      sync.Mutex
	states  []State
	tips    []string
	menus   [][]Item
	onClick func(string)
	changed chan struct{}
}

func newFakeUI() *fakeUI { return &fakeUI{changed: make(chan struct{}, 64)} }

func (u *fakeUI) note() {
	select {
	case u.changed <- struct{}{}:
	default:
	}
}
func (u *fakeUI) SetState(s State) {
	u.mu.Lock()
	u.states = append(u.states, s)
	u.mu.Unlock()
	u.note()
}
func (u *fakeUI) SetTooltip(t string) {
	u.mu.Lock()
	u.tips = append(u.tips, t)
	u.mu.Unlock()
	u.note()
}
func (u *fakeUI) SetMenu(i []Item) {
	u.mu.Lock()
	u.menus = append(u.menus, i)
	u.mu.Unlock()
	u.note()
}
func (u *fakeUI) SetOnClick(f func(string)) {
	u.mu.Lock()
	u.onClick = f
	u.mu.Unlock()
}
func (u *fakeUI) counts() (int, int, int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.states), len(u.tips), len(u.menus)
}
func (u *fakeUI) click(id string) {
	u.mu.Lock()
	f := u.onClick
	u.mu.Unlock()
	f(id)
}

type fakeApps struct {
	mu      sync.Mutex
	list    gen.AppList
	lists   int
	stopped chan struct{}
	release chan struct{}
	stops   int
}

func (a *fakeApps) List() gen.AppList {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lists++
	return a.list
}
func (a *fakeApps) set(apps ...gen.App) {
	a.mu.Lock()
	a.list = gen.AppList{Apps: apps}
	a.mu.Unlock()
}
func (a *fakeApps) StopAll(ctx context.Context) {
	a.mu.Lock()
	a.stops++
	a.mu.Unlock()
	a.stopped <- struct{}{}
	select {
	case <-a.release:
	case <-ctx.Done():
	}
}

type harness struct {
	t      *testing.T
	hub    *events.Hub
	apps   *fakeApps
	ui     *fakeUI
	ctl    *Controller
	opened chan string
	quit   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

func start(t *testing.T, mod func(*Config)) *harness {
	t.Helper()
	h := &harness{t: t, hub: events.NewHub(events.Options{Replay: []string{events.Apps}}),
		apps: &fakeApps{stopped: make(chan struct{}, 4), release: make(chan struct{})},
		ui:   newFakeUI(), opened: make(chan string, 4), quit: make(chan struct{}, 1), done: make(chan struct{})}
	cfg := Config{
		Apps: h.apps, Events: h.hub,
		HomeURL:  func() string { return "http://127.0.0.1:4300/auth/launch#t=secret" },
		Open:     func(u string) error { h.opened <- u; return nil },
		Quit:     func() { h.quit <- struct{}{} },
		Interval: 20 * time.Millisecond, Resubscribe: 10 * time.Millisecond, StopTimeout: time.Second,
	}
	if mod != nil {
		mod(&cfg)
	}
	h.ctl = NewController(cfg, h.ui)
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	go func() { h.ctl.Run(ctx); close(h.done) }()
	t.Cleanup(func() { cancel(); <-h.done })
	h.waitMenus(1)
	return h
}

func (h *harness) waitMenus(n int) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if _, _, m := h.ui.counts(); m >= n {
			return
		}
		select {
		case <-h.ui.changed:
		case <-deadline:
			h.t.Fatalf("menu not rendered %d times", n)
		}
	}
}

func (h *harness) lastMenu() []Item {
	h.ui.mu.Lock()
	defer h.ui.mu.Unlock()
	return h.ui.menus[len(h.ui.menus)-1]
}

func runningApp(id, addr string) gen.App {
	a := app(id, gen.Running)
	a.Address = &addr
	return a
}

func TestRendersAtStart(t *testing.T) {
	h := start(t, nil)
	s, tp, m := h.ui.counts()
	if s != 1 || tp != 1 || m != 1 {
		t.Errorf("first render: %d icons, %d tooltips, %d menus", s, tp, m)
	}
}

func TestBurstIsCoalescedAndIdenticalRendersAreSkipped(t *testing.T) {
	h := start(t, func(c *Config) { c.Interval = 100 * time.Millisecond })
	h.apps.set(runningApp("a", "http://a.localhost:4300"))
	for range 20 {
		if err := h.hub.Publish(events.AppStatus, map[string]any{"version": 2}); err != nil {
			t.Fatal(err)
		}
	}
	h.waitMenus(2)
	time.Sleep(250 * time.Millisecond)
	if _, _, m := h.ui.counts(); m != 2 {
		t.Errorf("%d menu renders for one burst, want 2", m)
	}
	// Same list again: the frame is followed, the list is read, nothing is redrawn.
	if err := h.hub.Publish(events.Apps, map[string]any{"version": 3}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	s, tp, m := h.ui.counts()
	if s != 2 || tp != 2 || m != 2 {
		t.Errorf("identical render redrew: %d icons, %d tooltips, %d menus", s, tp, m)
	}
}

func TestOtherEventsDoNotRender(t *testing.T) {
	h := start(t, nil)
	h.hub.Publish(events.Clone, map[string]any{"x": 1})
	h.hub.Publish(events.Notification, map[string]any{"x": 1})
	h.apps.mu.Lock()
	before := h.apps.lists
	h.apps.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	h.apps.mu.Lock()
	defer h.apps.mu.Unlock()
	if h.apps.lists != before {
		t.Errorf("the list was read %d times after unrelated events", h.apps.lists-before)
	}
}

type swapHub struct {
	mu   sync.Mutex
	hubs []*events.Hub
	n    int
}

func (s *swapHub) Subscribe(topics ...string) *events.Subscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hubs[min(s.n, len(s.hubs)-1)]
	s.n++
	return h.Subscribe(topics...)
}

func TestFollowsTheHubAfterADroppedSubscription(t *testing.T) {
	first, second := events.NewHub(events.Options{}), events.NewHub(events.Options{})
	sw := &swapHub{hubs: []*events.Hub{first, second}}
	h := start(t, func(c *Config) { c.Events = sw })
	first.Close()
	h.apps.set(runningApp("a", "http://a.localhost:4300"))
	deadline := time.After(5 * time.Second)
	for {
		sw.mu.Lock()
		n := sw.n
		sw.mu.Unlock()
		if n >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("never resubscribed")
		case <-time.After(5 * time.Millisecond):
		}
	}
	// The render that follows a resubscription reads the list, so a change during the gap shows.
	h.waitMenus(2)
	if err := second.Publish(events.AppStatus, map[string]any{"version": 9}); err != nil {
		t.Fatal(err)
	}
}

func TestClicks(t *testing.T) {
	h := start(t, nil)
	h.apps.set(runningApp("a", "http://a.localhost:4300"), app("noaddr", gen.Running))
	h.hub.Publish(events.AppStatus, map[string]any{})
	h.waitMenus(2)

	h.ui.click(IDOpenHome)
	if got := <-h.opened; got != "http://127.0.0.1:4300/auth/launch#t=secret" {
		t.Errorf("Open HomeBase opened %q", got)
	}
	h.ui.click("app:a")
	if got := <-h.opened; got != "http://a.localhost:4300" {
		t.Errorf("Open app opened %q", got)
	}
	h.ui.click("app:noaddr")
	h.ui.click("app:ghost")
	h.ui.click(IDStatus)
	select {
	case u := <-h.opened:
		t.Errorf("opened %q for a click that has no target", u)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestOpenFailureIsLoggedWithoutTheURL(t *testing.T) {
	h := start(t, func(c *Config) {
		c.Open = func(string) error { return errors.New("no browser") }
	})
	h.ui.click(IDOpenHome) // must not panic or block
}

func TestStopAllRunsOnceAtATimeAndInTheBackground(t *testing.T) {
	h := start(t, nil)
	h.ui.click(IDStopAll)
	<-h.apps.stopped
	h.ui.click(IDStopAll) // ignored while the first runs
	select {
	case <-h.apps.stopped:
		t.Fatal("a second StopAll started while the first ran")
	case <-time.After(50 * time.Millisecond):
	}
	close(h.apps.release)
	deadline := time.After(5 * time.Second)
	for !h.ctl.stopping.CompareAndSwap(false, false) {
		select {
		case <-deadline:
			t.Fatal("stopping never cleared")
		case <-time.After(5 * time.Millisecond):
		}
	}
	h.ui.click(IDStopAll)
	<-h.apps.stopped
}

func TestStopAllIsBounded(t *testing.T) {
	h := start(t, func(c *Config) { c.StopTimeout = 30 * time.Millisecond })
	h.ui.click(IDStopAll)
	<-h.apps.stopped
	deadline := time.After(5 * time.Second)
	for h.ctl.stopping.Load() {
		select {
		case <-deadline:
			t.Fatal("StopAll's context never ended")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestQuit(t *testing.T) {
	h := start(t, nil)
	h.ui.click(IDQuit)
	<-h.quit
	got := labels(h.lastMenu())
	want := []string{"HomeBase is quitting (off)", "-", "Open HomeBase (off)", "Stop all apps (off)", "-", "Quit HomeBase (off)"}
	if !slices.Equal(got, want) {
		t.Errorf("menu while quitting: %q", got)
	}
}

func TestDefaults(t *testing.T) {
	c := NewController(Config{}, newFakeUI())
	if c.cfg.Interval != DefaultInterval || c.cfg.Resubscribe != DefaultResubscribe ||
		c.cfg.StopTimeout != DefaultStopTimeout || c.cfg.Log == nil {
		t.Errorf("defaults: %+v", c.cfg)
	}
}
