package events_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
)

func read(t *testing.T, ch <-chan []byte) string {
	t.Helper()
	select {
	case b := <-ch:
		return string(b)
	case <-time.After(2 * time.Second):
		t.Fatal("no frame")
		return ""
	}
}

func TestPublishReachesEverySubscriberAndLastEventsAreReplayed(t *testing.T) {
	h := events.NewHub(events.Options{Replay: []string{events.Apps, events.AppStatus}})
	if err := h.Publish(events.AppStatus, map[string]any{"running": false}); err != nil {
		t.Fatal(err)
	}
	if err := h.Publish(events.Apps, map[string]int{"version": 1}); err != nil {
		t.Fatal(err)
	}
	if err := h.Publish(events.Apps, map[string]int{"version": 2}); err != nil {
		t.Fatal(err)
	}
	a := h.Subscribe()
	defer a.Close()
	if got := read(t, a.C); got != "event: app-status\ndata: {\"running\":false}\n\n" {
		t.Fatalf("replay status: %q", got)
	}
	if got := read(t, a.C); got != "event: apps\ndata: {\"version\":2}\n\n" {
		t.Fatalf("replay apps: %q", got)
	}
	b := h.Subscribe()
	defer b.Close()
	_, _ = read(t, b.C), read(t, b.C)
	if err := h.Publish(events.Apps, map[string]int{"version": 3}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*events.Subscription{a, b} {
		if got := read(t, s.C); !strings.Contains(got, `{"version":3}`) {
			t.Fatalf("%q", got)
		}
	}
	if h.Clients() != 2 {
		t.Fatalf("clients %d", h.Clients())
	}
}

func TestPublishRejectsUnencodablePayload(t *testing.T) {
	if err := events.NewHub(events.Options{Replay: []string{events.Apps, events.AppStatus}}).Publish("x", make(chan int)); err == nil {
		t.Fatal("expected an encoding error")
	}
}

func TestSlowSubscriberIsDroppedAndOthersKeepReceiving(t *testing.T) {
	h := events.NewHub(events.Options{Replay: []string{events.Apps, events.AppStatus}, Buffer: 2})
	slow, fast := h.Subscribe(), h.Subscribe()
	defer fast.Close()
	for i := range 3 {
		_ = h.Publish(events.Apps, map[string]int{"version": i})
		_ = read(t, fast.C)
	}
	select {
	case <-slow.Done():
	default:
		t.Fatal("the subscriber that never reads must be dropped")
	}
	select {
	case <-fast.Done():
		t.Fatal("a reading subscriber must stay")
	default:
	}
	if h.Clients() != 1 {
		t.Fatalf("clients %d", h.Clients())
	}
	slow.Close()
}

func TestCloseEndsStreamsAndRefusesNewOnes(t *testing.T) {
	h := events.NewHub(events.Options{Replay: []string{events.Apps, events.AppStatus}})
	s := h.Subscribe()
	h.Close()
	select {
	case <-s.Done():
	default:
		t.Fatal("close must end subscriptions")
	}
	late := h.Subscribe()
	select {
	case <-late.Done():
	default:
		t.Fatal("a closed hub hands out finished subscriptions")
	}
}

func TestServeHTTPStreamsHeadersEventsAndHeartbeat(t *testing.T) {
	h := events.NewHub(events.Options{Replay: []string{events.Apps, events.AppStatus}, Heartbeat: 20 * time.Millisecond})
	_ = h.Publish(events.Apps, map[string]int{"version": 5})
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	sc := bufio.NewScanner(resp.Body)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if strings.Contains(strings.Join(lines, "\n"), ": heartbeat") {
			break
		}
	}
	got := strings.Join(lines, "\n")
	if !strings.Contains(got, "event: apps\ndata: {\"version\":5}") || !strings.Contains(got, ": heartbeat") {
		t.Fatalf("stream %q", got)
	}

	waitClients(t, h, 1)
	_ = h.Publish(events.AppStatus, map[string]bool{"running": true})
	for sc.Scan() {
		if sc.Text() == `data: {"running":true}` {
			break
		}
	}
	cancel()
	waitClients(t, h, 0)
}

func waitClients(t *testing.T, h *events.Hub, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for h.Clients() != n {
		if time.Now().After(deadline) {
			t.Fatalf("clients %d, want %d", h.Clients(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServeHTTPEndsWhenHubCloses(t *testing.T) {
	h := events.NewHub(events.Options{Replay: []string{events.Apps, events.AppStatus}})
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	waitClients(t, h, 1)
	h.Close()
	done := make(chan struct{})
	go func() {
		_, _ = bufio.NewReader(resp.Body).ReadString(0)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream still open after Close")
	}
}

type failingWriter struct {
	httptest.ResponseRecorder
}

func (f *failingWriter) Write([]byte) (int, error) { return 0, http.ErrHandlerTimeout }

func TestServeHTTPStopsOnWriteError(t *testing.T) {
	h := events.NewHub(events.Options{Replay: []string{events.Apps, events.AppStatus}})
	w := &failingWriter{ResponseRecorder: *httptest.NewRecorder()}
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/events", nil))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler must return when the connection is gone")
	}
}

func TestTopicsSnapshotsAndHasTopic(t *testing.T) {
	h := events.NewHub(events.Options{})
	h.SetSnapshot(func(topic string) (string, any, bool) {
		if topic == "none" {
			return "", nil, false
		}
		return events.Log, map[string]any{"id": topic, "reset": true}, true
	})
	a := h.Subscribe("app1", "none")
	b := h.Subscribe()
	if !h.HasTopic("app1") || h.HasTopic("app2") {
		t.Fatal("HasTopic")
	}
	if got := string(<-a.C); got != "event: log\ndata: {\"id\":\"app1\",\"reset\":true}\n\n" {
		t.Fatalf("snapshot frame %q", got)
	}
	_ = h.PublishTopic("app1", events.Log, map[string]int{"n": 1})
	_ = h.PublishTopic("app2", events.Log, map[string]int{"n": 2})
	if len(a.C) != 1 || len(b.C) != 0 {
		t.Fatalf("topic routing: a=%d b=%d", len(a.C), len(b.C))
	}
	_ = h.Publish(events.Clone, map[string]int{"n": 3})
	c := h.Subscribe()
	if len(c.C) != 0 {
		t.Fatal("clone event replayed without being in Replay")
	}
	a.Close()
	if h.HasTopic("app1") {
		t.Fatal("topic kept after close")
	}
}

func TestParseTopics(t *testing.T) {
	got := events.ParseTopics("a,b,,A,../x,a," + strings.Repeat("x,", 0) + "c")
	if strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("%v", got)
	}
	var many []string
	for i := range 30 {
		many = append(many, "a"+strconv.Itoa(i))
	}
	if len(events.ParseTopics(strings.Join(many, ","))) != events.MaxTopics {
		t.Fatal("not capped")
	}
}

// A snapshot that calls back into code that publishes (like the supervisor taking its lock while
// another goroutine publishes under it) must not deadlock, and a frame published while the
// snapshot is built must follow it.
func TestSnapshotRunsOutsideHubLock(t *testing.T) {
	h := events.NewHub(events.Options{})
	inSnap, release := make(chan struct{}), make(chan struct{})
	h.SetSnapshot(func(string) (string, any, bool) {
		close(inSnap)
		<-release
		return events.Log, map[string]any{"snap": true}, true
	})
	got := make(chan *events.Subscription, 1)
	go func() { got <- h.Subscribe("app1") }()
	<-inSnap
	pub := make(chan struct{})
	go func() {
		_ = h.PublishTopic("app1", events.Log, map[string]int{"n": 1})
		_ = h.Clients()
		close(pub)
	}()
	select {
	case <-pub:
	case <-time.After(2 * time.Second):
		t.Fatal("publish blocked while a snapshot was being built")
	}
	close(release)
	var s *events.Subscription
	select {
	case s = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("subscribe did not return")
	}
	first, second := string(<-s.C), string(<-s.C)
	if !strings.Contains(first, `"snap":true`) || !strings.Contains(second, `"n":1`) {
		t.Fatalf("order: %q then %q", first, second)
	}
	_ = h.PublishTopic("app1", events.Log, map[string]int{"n": 2})
	if !strings.Contains(string(<-s.C), `"n":2`) {
		t.Fatal("live frame after subscribe")
	}
}
