package tray

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
)

// Defaults of Config.
const (
	DefaultInterval    = 200 * time.Millisecond
	DefaultResubscribe = time.Second
	DefaultStopTimeout = 30 * time.Second
)

// Apps is the supervisor as the tray uses it. The list is built from memory.
type Apps interface {
	List() gen.AppList
	StopAll(ctx context.Context)
}

// Subscriber is the events hub.
type Subscriber interface {
	Subscribe(topics ...string) *events.Subscription
}

// News is the tracker of new notifications (package notices).
type News interface {
	// State returns how many notifications are new at now and when the count next drops, the zero
	// time when it is 0.
	State(now time.Time) (count int, expires time.Time)
}

// NotificationsFragment is added to the launch URL's fragment to open the Notifications drawer.
const NotificationsFragment = "&open=notifications"

// Config wires a Controller. Apps, Events, HomeURL, Open and Quit are required.
type Config struct {
	Apps   Apps
	Events Subscriber
	// News counts the new notifications; nil counts none.
	News News
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// HomeURL returns the page's launch URL, which ends in a fragment with a token. It is never
	// logged.
	HomeURL func() string
	Open    func(url string) error
	// Quit ends HomeBase the way POST /api/quit does.
	Quit func()
	Log  *slog.Logger
	// Interval is the shortest time between two renders.
	Interval time.Duration
	// Resubscribe is the wait before following the hub again after it dropped the subscription.
	Resubscribe time.Duration
	// StopTimeout bounds "Stop all apps".
	StopTimeout time.Duration
	// StopExtra is added to StopTimeout, read when "Stop all apps" is clicked: the time an app
	// still needs to finish installing an update. Nil adds nothing.
	StopExtra func() time.Duration
}

// Controller keeps a UI in step with the app list and runs the menu's actions.
type Controller struct {
	cfg Config
	ui  UI

	mu       sync.Mutex
	list     gen.AppList
	last     View
	rendered bool
	// expiry fires when the count of new notifications next drops. One timer, re-armed by render.
	expiry *time.Timer

	quitting atomic.Bool
	stopping atomic.Bool
	stops    sync.WaitGroup
}

// NewController returns a controller for ui.
func NewController(cfg Config, ui UI) *Controller {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.Resubscribe <= 0 {
		cfg.Resubscribe = DefaultResubscribe
	}
	if cfg.StopTimeout <= 0 {
		cfg.StopTimeout = DefaultStopTimeout
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	expiry := time.NewTimer(time.Hour)
	expiry.Stop()
	return &Controller{cfg: cfg, ui: ui, expiry: expiry}
}

// Run renders the tray and follows the hub with one subscription until ctx ends. Frames that
// change the list arrive in bursts; they are coalesced into one render per Interval, and a render
// that equals the last one changes nothing on screen. A dropped subscription is replaced.
func (c *Controller) Run(ctx context.Context) {
	c.ui.SetOnClick(c.click)
	defer c.stops.Wait()
	defer c.expiry.Stop()
	for {
		sub := c.cfg.Events.Subscribe()
		c.render()
		if !c.follow(ctx, sub) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.cfg.Resubscribe):
		}
	}
}

// follow returns true when the subscription ended and false when ctx did.
func (c *Controller) follow(ctx context.Context, sub *events.Subscription) bool {
	defer sub.Close()
	var timer *time.Timer
	var fire <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-sub.Done():
			return true
		case f := <-sub.C:
			if fire == nil && changesList(f) {
				timer = time.NewTimer(c.cfg.Interval)
				fire = timer.C
			}
		case <-fire:
			fire = nil
			c.render()
		case <-c.expiry.C:
			c.render()
		}
	}
}

// changesList reports whether an SSE frame is one the tray depends on: the app list, an app's
// state or the count of new notifications. A notification frame is not: the delivery log changing
// says nothing about what is new.
func changesList(frame []byte) bool {
	for _, event := range []string{events.Apps, events.AppStatus, events.News} {
		if bytes.HasPrefix(frame, []byte("event: "+event+"\n")) {
			return true
		}
	}
	return false
}

func (c *Controller) render() {
	list := c.cfg.Apps.List()
	now := c.cfg.Now()
	var news int
	var expires time.Time
	if c.cfg.News != nil {
		news, expires = c.cfg.News.State(now)
	}
	v := Build(list, news, c.quitting.Load())
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = list
	// One timer, replaced on every render: the dot and the count drop when the window runs out.
	c.expiry.Stop()
	if !expires.IsZero() {
		c.expiry.Reset(max(expires.Sub(now), 0))
	}
	if c.rendered && v.Equal(c.last) {
		return
	}
	if !c.rendered || v.State != c.last.State || v.Dot != c.last.Dot {
		c.ui.SetIcon(v.State, v.Dot)
	}
	if !c.rendered || v.Tooltip != c.last.Tooltip {
		c.ui.SetTooltip(v.Tooltip)
	}
	c.ui.SetMenu(v.Items)
	c.last, c.rendered = v, true
}

func (c *Controller) click(id string) {
	switch id {
	case IDOpenHome:
		c.open(c.cfg.HomeURL())
	case IDNotifications:
		c.open(c.cfg.HomeURL() + NotificationsFragment)
	case IDStopAll:
		c.stopAll()
	case IDQuit:
		c.quitting.Store(true)
		c.render()
		c.cfg.Quit()
	default:
		if appID, ok := AppID(id); ok {
			c.openApp(appID)
		}
	}
}

// openApp opens an app at its plain address. The open route with an app's sign-in link is not
// used: it sits behind the session middleware, which refuses Sec-Fetch-Site none, the value of a
// navigation that starts outside the browser.
func (c *Controller) openApp(id string) {
	c.mu.Lock()
	var addr string
	for _, a := range c.list.Apps {
		if a.Id != nil && *a.Id == id && a.Address != nil {
			addr = *a.Address
			break
		}
	}
	c.mu.Unlock()
	if addr != "" {
		c.open(addr)
	}
}

func (c *Controller) open(url string) {
	if err := c.cfg.Open(url); err != nil {
		c.cfg.Log.Warn("tray could not open the browser", "err", err)
	}
}

// stopAll stops every app in a goroutine, so the tray stays responsive, and ignores a second
// click while one is running.
func (c *Controller) stopAll() {
	if !c.stopping.CompareAndSwap(false, true) {
		return
	}
	c.stops.Go(func() {
		defer c.stopping.Store(false)
		limit := c.cfg.StopTimeout
		if c.cfg.StopExtra != nil {
			limit += c.cfg.StopExtra()
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		c.cfg.Apps.StopAll(ctx)
	})
}
