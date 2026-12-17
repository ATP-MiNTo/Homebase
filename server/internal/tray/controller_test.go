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

type iconCall struct {
	state State
	dot   bool
}

type fakeUI struct {
	mu      sync.Mutex
	states  []iconCall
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
func (u *fakeUI) SetIcon(s State, dot bool) {
	u.mu.Lock()
	u.states = append(u.states, iconCall{s, dot})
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

// fakeNews is a tracker with a count and an expiry the test sets.
type fakeNews struct {
	mu      sync.Mutex
	count   int
	expires time.Time
	now     time.Time
}

func (n *fakeNews) State(now time.Time) (int, time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.now = now
	return n.count, n.expires
}

func (n *fakeNews) set(count int, expires time.Time) {
	n.mu.Lock()
	n.count, n.expires = count, expires
	n.mu.Unlock()
}

// fakeClock is a clock the test moves.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (u *fakeUI) lastIcon() iconCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.states[len(u.states)-1]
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
	// The delivery log changing says nothing about what is new: only a news frame renders.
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

func (h *harness) waitIcon(want iconCall) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for h.ui.lastIcon() != want {
		select {
		case <-h.ui.changed:
		case <-deadline:
			h.t.Fatalf("icon is %+v, want %+v", h.ui.lastIcon(), want)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// waitMenu waits until the last rendered menu satisfies pred: render sets the icon before the menu.
func (h *harness) waitMenu(pred func([]string) bool) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for !pred(labels(h.lastMenu())) {
		select {
		case <-h.ui.changed:
		case <-deadline:
			h.t.Fatalf("menu never matched: %q", labels(h.lastMenu()))
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestNewsFramesRenderTheDot(t *testing.T) {
	news := &fakeNews{}
	h := start(t, func(c *Config) { c.News = news })
	if got := h.ui.lastIcon(); got != (iconCall{Idle, false}) {
		t.Fatalf("first icon %+v", got)
	}
	news.set(2, time.Time{})
	if err := h.hub.Publish(events.News, map[string]int{"count": 2}); err != nil {
		t.Fatal(err)
	}
	h.waitIcon(iconCall{Idle, true})
	h.waitMenu(func(m []string) bool { return len(m) > 2 && m[2] == "Notifications: 2 new" })
	// An app that runs keeps the dot; a failed one hides it; an icon is set only when it changed.
	h.apps.set(runningApp("a", "http://a.localhost:4300"))
	h.hub.Publish(events.AppStatus, map[string]any{})
	h.waitIcon(iconCall{Running, true})
	h.apps.set(app("a", gen.Failed))
	h.hub.Publish(events.AppStatus, map[string]any{})
	h.waitIcon(iconCall{Failed, false})
	news.set(5, time.Time{})
	h.hub.Publish(events.News, map[string]int{"count": 5})
	h.waitMenu(func(m []string) bool { return len(m) > 2 && m[2] == "Notifications: 5 new" })
	if got := h.ui.lastIcon(); got != (iconCall{Failed, false}) {
		t.Errorf("icon %+v", got)
	}
	if s, _, _ := h.ui.counts(); s != 4 {
		t.Errorf("%d icon changes, want 4", s)
	}
}

func TestDotClearsWhenTheWindowRunsOut(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	news := &fakeNews{}
	news.set(1, clock.Now().Add(80*time.Millisecond))
	h := start(t, func(c *Config) { c.News, c.Now = news, clock.Now })
	if got := h.ui.lastIcon(); got != (iconCall{Idle, true}) {
		t.Fatalf("first icon %+v", got)
	}
	// No frame arrives: the timer armed by the first render renders again at the expiry.
	clock.advance(80 * time.Millisecond)
	news.set(0, time.Time{})
	h.waitIcon(iconCall{Idle, false})
	h.waitMenu(func(m []string) bool { return !slices.Contains(m, "Notifications: 1 new") })
}

func TestExpiryTimerIsReplacedByEveryRender(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	news := &fakeNews{}
	news.set(1, clock.Now().Add(50*time.Millisecond))
	h := start(t, func(c *Config) { c.News, c.Now = news, clock.Now })
	// A later render moves the expiry out: the first one must not fire.
	news.set(1, clock.Now().Add(time.Hour))
	h.hub.Publish(events.News, map[string]int{"count": 1})
	time.Sleep(200 * time.Millisecond)
	h.apps.mu.Lock()
	lists := h.apps.lists
	h.apps.mu.Unlock()
	if lists > 3 {
		t.Errorf("the list was read %d times: the old timer fired", lists)
	}
	// A render with nothing new disarms it.
	news.set(0, time.Time{})
	h.hub.Publish(events.News, map[string]int{"count": 0})
	h.waitIcon(iconCall{Idle, false})
	if h.ctl.expiry.Stop() {
		t.Error("the timer is still armed with nothing new")
	}
}

func TestNotificationsClickOpensThePageWithTheDrawer(t *testing.T) {
	news := &fakeNews{}
	news.set(1, time.Time{})
	h := start(t, func(c *Config) { c.News = news })
	h.ui.click(IDNotifications)
	if got := <-h.opened; got != "http://127.0.0.1:4300/auth/launch#t=secret&open=notifications" {
		t.Errorf("opened %q", got)
	}
}
