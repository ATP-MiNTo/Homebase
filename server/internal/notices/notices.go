// Package notices tracks which notifications between apps count as new, for the tray's dot. It is
// an in-memory tracker: the times of the last two hours of notifications are read once at start,
// the hub reports each new batch, and nothing polls. A notification is new while it is younger
// than the window and newer than the last time the owner opened Notifications.
package notices

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/settings"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

// Retention is how long a notification time is kept. It is the longest window.
const Retention = 2 * time.Hour

// MaxTimes is the most notification times kept: the newest ones.
const MaxTimes = 1000

// DefaultWindow is the window in minutes when none is saved or the saved one is not allowed.
const DefaultWindow = 30

// Stops are the allowed windows in minutes.
var Stops = []int{10, 15, 20, 30, 45, 60, 90, 120}

// FieldWindow is the settings field that SetWindow reports as invalid.
const FieldWindow = "notifyWindowMinutes"

// Store is what the tracker keeps in SQLite. *store.Store implements it.
type Store interface {
	GetSetting(ctx context.Context, key string, dst any) error
	PutSetting(ctx context.Context, key string, v any) error
	NotificationTimesSince(ctx context.Context, since time.Time, limit int) ([]time.Time, error)
}

// Publisher sends SSE events.
type Publisher interface {
	Publish(event string, payload any) error
}

// Config wires a Tracker. Store is required.
type Config struct {
	Store     Store
	Publisher Publisher
	Log       *slog.Logger
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// Tracker is safe for concurrent use.
type Tracker struct {
	cfg Config

	// wmu orders the changes that write to the database, so events keep the order of the changes.
	wmu sync.Mutex
	mu  sync.Mutex
	// window is in minutes; seen is when Notifications was last opened (zero: never).
	window int
	seen   time.Time
	// times are the notification times, oldest first, at most MaxTimes.
	times []time.Time
}

// Load reads the window, the seen time and the notifications of the last Retention, with one new
// query, and returns the tracker.
func Load(ctx context.Context, cfg Config) (*Tracker, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	t := &Tracker{cfg: cfg, window: DefaultWindow}
	var minutes int
	switch err := cfg.Store.GetSetting(ctx, store.SettingNotifyWindow, &minutes); {
	case err == nil:
		if slices.Contains(Stops, minutes) {
			t.window = minutes
		}
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	var seenMs int64
	switch err := cfg.Store.GetSetting(ctx, store.SettingNotificationsSeen, &seenMs); {
	case err == nil:
		t.seen = time.UnixMilli(seenMs)
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	// The store returns the newest MaxTimes first; the tracker keeps them oldest first.
	times, err := cfg.Store.NotificationTimesSince(ctx, cfg.Now().Add(-Retention), MaxTimes)
	if err != nil {
		return nil, err
	}
	slices.Reverse(times)
	slices.SortFunc(times, time.Time.Compare)
	t.times = times
	t.capTimes()
	return t, nil
}

// Window returns the window in minutes.
func (t *Tracker) Window() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.window
}

// State returns how many notifications are new at now and the moment the count next drops, the
// zero time when it is 0.
func (t *Tracker) State(now time.Time) (count int, expires time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state(now)
}

func (t *Tracker) state(now time.Time) (int, time.Time) {
	w := time.Duration(t.window) * time.Minute
	from := now.Add(-w)
	if t.seen.After(from) {
		from = t.seen
	}
	// times is sorted: the new ones are a suffix.
	i := sort.Search(len(t.times), func(i int) bool { return t.times[i].After(from) })
	if i == len(t.times) {
		return 0, time.Time{}
	}
	return len(t.times) - i, t.times[i].Add(w)
}

// Added records n notifications stored at at.
func (t *Tracker) Added(at time.Time, n int) {
	if n <= 0 {
		return
	}
	t.mu.Lock()
	i, _ := slices.BinarySearchFunc(t.times, at, func(e, target time.Time) int {
		// Insert after equal times: the common case appends.
		if e.After(target) {
			return 1
		}
		return -1
	})
	t.times = slices.Insert(t.times, i, slices.Repeat([]time.Time{at}, n)...)
	t.prune(t.cfg.Now())
	t.capTimes()
	count, _ := t.state(t.cfg.Now())
	t.mu.Unlock()
	t.publish(count)
}

// prune drops the times older than Retention.
func (t *Tracker) prune(now time.Time) {
	cut := now.Add(-Retention)
	i := sort.Search(len(t.times), func(i int) bool { return !t.times[i].Before(cut) })
	if i > 0 {
		t.times = slices.Delete(t.times, 0, i)
	}
}

// capTimes drops the oldest times beyond MaxTimes.
func (t *Tracker) capTimes() {
	if extra := len(t.times) - MaxTimes; extra > 0 {
		t.times = slices.Delete(t.times, 0, extra)
	}
}

// MarkSeen saves that the owner has seen every notification up to at.
func (t *Tracker) MarkSeen(ctx context.Context, at time.Time) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	t.mu.Lock()
	if at.Before(t.seen) {
		at = t.seen
	}
	t.mu.Unlock()
	if err := t.cfg.Store.PutSetting(ctx, store.SettingNotificationsSeen, at.UnixMilli()); err != nil {
		return err
	}
	t.mu.Lock()
	t.seen = at
	count, _ := t.state(t.cfg.Now())
	t.mu.Unlock()
	t.publish(count)
	return nil
}

// SetWindow saves how many minutes a notification counts as new. A value that is not one of Stops
// is a *settings.InvalidError.
func (t *Tracker) SetWindow(ctx context.Context, minutes int) error {
	if !slices.Contains(Stops, minutes) {
		return &settings.InvalidError{Field: FieldWindow, Reason: "use one of 10, 15, 20, 30, 45, 60, 90 or 120 minutes"}
	}
	t.wmu.Lock()
	defer t.wmu.Unlock()
	if err := t.cfg.Store.PutSetting(ctx, store.SettingNotifyWindow, minutes); err != nil {
		return err
	}
	t.mu.Lock()
	t.window = minutes
	count, _ := t.state(t.cfg.Now())
	t.mu.Unlock()
	t.publish(count)
	return nil
}

func (t *Tracker) publish(count int) {
	if t.cfg.Publisher == nil {
		return
	}
	if err := t.cfg.Publisher.Publish(events.News, map[string]int{"count": count}); err != nil {
		t.cfg.Log.Error("publish", "err", err)
	}
}
