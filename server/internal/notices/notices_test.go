package notices_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/notices"
	"github.com/ATP-MiNTo/HomeBase/server/internal/settings"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

var t0 = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

type fakeStore struct {
	mu      sync.Mutex
	values  map[string]string
	times   []time.Time
	since   time.Time
	queries int
	limit   int
	puts    int
	err     error
}

func (f *fakeStore) GetSetting(_ context.Context, key string, dst any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	raw, ok := f.values[key]
	if !ok {
		return store.ErrNotFound
	}
	return json.Unmarshal([]byte(raw), dst)
}

func (f *fakeStore) PutSetting(_ context.Context, key string, v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	raw, _ := json.Marshal(v)
	if f.values == nil {
		f.values = map[string]string{}
	}
	f.values[key] = string(raw)
	f.puts++
	return nil
}

func (f *fakeStore) NotificationTimesSince(_ context.Context, since time.Time, limit int) ([]time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries++
	f.since = since
	f.limit = limit
	// Like the real query: newest first, at most limit.
	out := append([]time.Time(nil), f.times...)
	slices.SortFunc(out, func(a, b time.Time) int { return b.Compare(a) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type recorder struct {
	mu     sync.Mutex
	events []string
	counts []int
}

func (r *recorder) Publish(event string, payload any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
	r.counts = append(r.counts, payload.(map[string]int)["count"])
	return nil
}

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }

func load(t *testing.T, fs *fakeStore) (*notices.Tracker, *recorder, *clock) {
	t.Helper()
	rec, clk := &recorder{}, &clock{t: t0}
	tr, err := notices.Load(context.Background(), notices.Config{Store: fs, Publisher: rec, Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return tr, rec, clk
}

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }

func TestLoadDefaultsAndOneQuery(t *testing.T) {
	fs := &fakeStore{times: []time.Time{t0.Add(-minutes(10)), t0.Add(-minutes(100)), t0.Add(-minutes(40))}}
	tr, _, _ := load(t, fs)
	if tr.Window() != 30 {
		t.Errorf("window %d", tr.Window())
	}
	if fs.queries != 1 || !fs.since.Equal(t0.Add(-notices.Retention)) {
		t.Errorf("%d queries since %v", fs.queries, fs.since)
	}
	// The unsorted input is sorted: only the 10 minute old one is inside the 30 minute window.
	if n, exp := tr.State(t0); n != 1 || !exp.Equal(t0.Add(minutes(20))) {
		t.Errorf("state %d %v", n, exp)
	}
	if n, exp := tr.State(t0.Add(minutes(20))); n != 0 || !exp.IsZero() {
		t.Errorf("after expiry %d %v", n, exp)
	}
}

func TestLoadReadsSavedValuesAndIgnoresInvalidWindow(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{{"45", 45}, {"25", 30}, {"0", 30}, {"-10", 30}} {
		fs := &fakeStore{values: map[string]string{store.SettingNotifyWindow: tc.raw}}
		tr, err := notices.Load(context.Background(), notices.Config{Store: fs, Now: (&clock{t0}).Now})
		if err != nil || tr.Window() != tc.want {
			t.Errorf("%s: %v %v", tc.raw, tr.Window(), err)
		}
	}
	seen := t0.Add(-minutes(5))
	fs := &fakeStore{values: map[string]string{}, times: []time.Time{t0.Add(-minutes(10)), t0.Add(-minutes(2))}}
	fs.values[store.SettingNotificationsSeen] = jsonInt(seen.UnixMilli())
	tr, _, _ := load(t, fs)
	if n, _ := tr.State(t0); n != 1 {
		t.Errorf("only what came after seen counts: %d", n)
	}
}

func jsonInt(v int64) string { b, _ := json.Marshal(v); return string(b) }

func TestLoadErrors(t *testing.T) {
	fs := &fakeStore{err: errors.New("disk")}
	if _, err := notices.Load(context.Background(), notices.Config{Store: fs}); err == nil {
		t.Fatal("a store error was ignored")
	}
	fs = &fakeStore{values: map[string]string{store.SettingNotifyWindow: "30", store.SettingNotificationsSeen: `"x"`}}
	if _, err := notices.Load(context.Background(), notices.Config{Store: fs}); err == nil {
		t.Fatal("a bad seen value was ignored")
	}
}

func TestAddedCountsPublishesAndKeepsOrder(t *testing.T) {
	tr, rec, clk := load(t, &fakeStore{})
	tr.Added(t0.Add(-minutes(5)), 2)
	tr.Added(t0.Add(-minutes(20)), 1) // older than the others: sorted in
	tr.Added(t0, 0)                   // nothing stored: nothing counted, no event
	if n, exp := tr.State(t0); n != 3 || !exp.Equal(t0.Add(-minutes(20)).Add(minutes(30))) {
		t.Errorf("state %d %v", n, exp)
	}
	if len(rec.counts) != 2 || rec.counts[0] != 2 || rec.counts[1] != 3 || rec.events[0] != events.News {
		t.Errorf("events %v %v", rec.events, rec.counts)
	}
	clk.t = t0.Add(minutes(16))
	if n, _ := tr.State(clk.t); n != 2 {
		t.Errorf("the oldest should have expired: %d", n)
	}
}

func TestWindowChange(t *testing.T) {
	fs := &fakeStore{}
	tr, rec, _ := load(t, fs)
	tr.Added(t0.Add(-minutes(50)), 1)
	tr.Added(t0.Add(-minutes(5)), 1)
	if n, _ := tr.State(t0); n != 1 {
		t.Fatalf("30 minutes: %d", n)
	}
	if err := tr.SetWindow(context.Background(), 60); err != nil {
		t.Fatal(err)
	}
	if n, exp := tr.State(t0); n != 2 || !exp.Equal(t0.Add(-minutes(50)).Add(minutes(60))) || tr.Window() != 60 {
		t.Errorf("60 minutes: %d %v", n, exp)
	}
	if fs.values[store.SettingNotifyWindow] != "60" || rec.counts[len(rec.counts)-1] != 2 {
		t.Errorf("saved %v, events %v", fs.values, rec.counts)
	}
	if err := tr.SetWindow(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	if n, _ := tr.State(t0); n != 1 {
		t.Errorf("10 minutes: %d", n)
	}
}

func TestInvalidWindow(t *testing.T) {
	fs := &fakeStore{}
	tr, rec, _ := load(t, fs)
	for _, m := range []int{0, 5, 25, 121, -30} {
		err := tr.SetWindow(context.Background(), m)
		var inv *settings.InvalidError
		if !errors.As(err, &inv) || inv.Field != "notifyWindowMinutes" || !errors.Is(err, settings.ErrInvalid) {
			t.Errorf("%d: %v", m, err)
		}
	}
	if fs.puts != 0 || len(rec.events) != 0 || tr.Window() != 30 {
		t.Errorf("an invalid window changed something: %d puts, %d events, window %d", fs.puts, len(rec.events), tr.Window())
	}
	for _, m := range notices.Stops {
		if err := tr.SetWindow(context.Background(), m); err != nil {
			t.Errorf("%d: %v", m, err)
		}
	}
	fs.err = errors.New("disk")
	if err := tr.SetWindow(context.Background(), 10); err == nil || tr.Window() != 120 {
		t.Errorf("a failed save changed the window: %v %d", err, tr.Window())
	}
}

func TestMarkSeen(t *testing.T) {
	fs := &fakeStore{}
	tr, rec, _ := load(t, fs)
	tr.Added(t0.Add(-minutes(5)), 2)
	if err := tr.MarkSeen(context.Background(), t0); err != nil {
		t.Fatal(err)
	}
	if n, exp := tr.State(t0); n != 0 || !exp.IsZero() {
		t.Errorf("after seen: %d %v", n, exp)
	}
	if fs.puts != 1 || fs.values[store.SettingNotificationsSeen] != jsonInt(t0.UnixMilli()) || rec.counts[len(rec.counts)-1] != 0 {
		t.Errorf("saved %v (%d puts), events %v", fs.values, fs.puts, rec.counts)
	}
	// A wider window does not bring the seen ones back; a newer one counts.
	if err := tr.SetWindow(context.Background(), 120); err != nil {
		t.Fatal(err)
	}
	tr.Added(t0.Add(time.Second), 1)
	if n, _ := tr.State(t0.Add(time.Minute)); n != 1 {
		t.Errorf("seen is not respected: %d", n)
	}
	// An earlier time never moves seen back.
	if err := tr.MarkSeen(context.Background(), t0.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if fs.values[store.SettingNotificationsSeen] != jsonInt(t0.UnixMilli()) {
		t.Errorf("seen moved back: %v", fs.values)
	}
	fs.err = errors.New("disk")
	if err := tr.MarkSeen(context.Background(), t0.Add(time.Hour)); err == nil {
		t.Error("a failed save was ignored")
	}
	if n, _ := tr.State(t0.Add(time.Minute)); n != 1 {
		t.Errorf("a failed save changed memory: %d", n)
	}
}

func TestPruning(t *testing.T) {
	tr, _, clk := load(t, &fakeStore{})
	tr.Added(t0.Add(-minutes(10)), 1)
	clk.t = t0.Add(3 * time.Hour)
	tr.Added(clk.t, 1) // prunes what is older than two hours
	// With a window that has long passed, only the new entry may remain.
	if n, _ := tr.State(clk.t.Add(-minutes(1))); n != 1 {
		t.Errorf("the old entry survived: %d", n)
	}
	if err := tr.SetWindow(context.Background(), 120); err != nil {
		t.Fatal(err)
	}
	if n, _ := tr.State(clk.t); n != 1 {
		t.Errorf("pruned entry is back: %d", n)
	}
}

func TestNilPublisherAndConcurrency(t *testing.T) {
	tr, err := notices.Load(context.Background(), notices.Config{Store: &fakeStore{}, Now: (&clock{t0}).Now})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			tr.Added(t0, 1)
			tr.State(t0)
			_ = tr.MarkSeen(context.Background(), t0.Add(-time.Minute))
			_ = tr.SetWindow(context.Background(), 20)
		})
	}
	wg.Wait()
	if n, _ := tr.State(t0); n != 8 {
		t.Errorf("%d", n)
	}
}

func TestTimesAreCappedAtMaxTimes(t *testing.T) {
	// Load: the store is asked for MaxTimes and the newest are kept.
	fs := &fakeStore{}
	for i := 0; i < notices.MaxTimes+50; i++ {
		fs.times = append(fs.times, t0.Add(-time.Duration(i)*time.Second))
	}
	tr, _, clk := load(t, fs)
	if fs.limit != notices.MaxTimes {
		t.Errorf("limit %d", fs.limit)
	}
	if n, _ := tr.State(t0); n != notices.MaxTimes {
		t.Errorf("after load %d", n)
	}
	// Added: the oldest are dropped, the newest stay.
	clk.t = t0.Add(time.Second)
	tr.Added(clk.t, 10)
	if n, _ := tr.State(clk.t); n != notices.MaxTimes {
		t.Errorf("after added %d", n)
	}
}
