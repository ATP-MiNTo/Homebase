package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api"
	"github.com/ATP-MiNTo/HomeBase/server/internal/settings"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

func TestListNotifications(t *testing.T) {
	var db *store.Store
	r := newRig(t, func(c *api.Config) { db, c.Notifications = c.Store, c.Store })
	r.signIn(t)
	ctx := context.Background()
	if w := r.do(t, req{path: "/api/notifications"}); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"notifications":[]}` {
		t.Fatalf("empty: %d %s", w.Code, w.Body)
	}
	batch := []store.NewNotification{
		{ID: "m1", From: "a", To: "b", Type: "task.done", Priority: "normal", Envelope: []byte(`{"title":"First","body":"secret body","data":{"k":1}}`)},
		{ID: "m2", From: "a", To: "c", Type: "alert", Priority: "high", Envelope: []byte(`{"title":"Second"}`)},
	}
	if _, err := db.InsertNotifications(ctx, batch, 500); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordAttempt(ctx, "m1", "HTTP 500"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MarkDelivered(ctx, "c", []string{"m2"}, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	w := r.do(t, req{path: "/api/notifications?limit=10"})
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, body)
	}
	for _, want := range []string{`"id":"m1"`, `"id":"m2"`, `"from":"a"`, `"to":"b"`, `"type":"task.done"`, `"title":"First"`,
		`"status":"queued"`, `"status":"delivered"`, `"attempts":1`, `"lastError":"HTTP 500"`, `"createdAt":"`, `"deliveredAt":"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in %s", want, body)
		}
	}
	// The log shows titles only: not the body or data of a message.
	if strings.Contains(body, "secret body") || strings.Contains(body, `"data"`) || strings.Contains(body, "envelope") {
		t.Errorf("log leaks message content: %s", body)
	}
	if w := r.do(t, req{path: "/api/notifications?limit=1"}); strings.Count(w.Body.String(), `"id":`) != 1 {
		t.Errorf("limit: %s", w.Body)
	}
	for _, q := range []string{"limit=0", "limit=201", "limit=x"} {
		if w := r.do(t, req{path: "/api/notifications?" + q}); w.Code != 400 {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	if w := r.do(t, req{path: "/api/notifications", noCookie: true}); w.Code != 401 {
		t.Errorf("no session: %d", w.Code)
	}
}

func TestListNotificationsNotAvailable(t *testing.T) {
	r := newRig(t)
	r.signIn(t)
	if w := r.do(t, req{path: "/api/notifications"}); w.Code != http.StatusNotImplemented {
		t.Fatalf("%d", w.Code)
	}
}

func TestHubIsMountedOnTheLoopbackHostOnly(t *testing.T) {
	var seen []string
	hubH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Host+r.URL.Path)
		w.WriteHeader(http.StatusAccepted)
	})
	r := newRig(t, func(c *api.Config) { c.Hub = hubH })
	if w := r.do(t, req{host: "127.0.0.1:4300", path: "/hub/v1/receivers"}); w.Code != http.StatusAccepted {
		t.Fatalf("loopback: %d", w.Code)
	}
	if w := r.do(t, req{host: "127.0.0.1:4300", method: http.MethodPost, path: "/hub/v1/messages", body: `{}`}); w.Code != http.StatusAccepted {
		t.Fatalf("loopback post: %d", w.Code)
	}
	for _, host := range []string{"homebase.localhost:4300", "app.localhost:4300", "localhost:4300", "evil.example"} {
		if w := r.do(t, req{host: host, path: "/hub/v1/receivers"}); w.Code == http.StatusAccepted {
			t.Errorf("%s reaches the hub", host)
		}
	}
	// Other loopback paths are still misdirected, and the hub prefix needs its trailing slash.
	if w := r.do(t, req{host: "127.0.0.1:4300", path: "/hub/v1"}); w.Code != 421 {
		t.Errorf("/hub/v1: %d", w.Code)
	}
	if len(seen) != 2 {
		t.Fatalf("hub calls %v", seen)
	}
	// The page's session chain does not cover /hub: a request without a session reaches it.
	// The hub authenticates by itself.
	missing := newRig(t)
	if w := missing.do(t, req{host: "127.0.0.1:4300", path: "/hub/v1/receivers"}); w.Code != http.StatusNotImplemented || !strings.Contains(w.Body.String(), "not_implemented") {
		t.Errorf("no hub: %d %s", w.Code, w.Body)
	}
}

type fakeNotices struct {
	window int
	seen   []time.Time
	err    error
}

func (f *fakeNotices) Window() int { return f.window }
func (f *fakeNotices) SetWindow(_ context.Context, m int) error {
	if f.err != nil {
		return f.err
	}
	if m != 10 && m != 60 {
		return &settings.InvalidError{Field: "notifyWindowMinutes", Reason: "use one of the stops"}
	}
	f.window = m
	return nil
}
func (f *fakeNotices) MarkSeen(_ context.Context, at time.Time) error {
	if f.err != nil {
		return f.err
	}
	f.seen = append(f.seen, at)
	return nil
}

func TestSettingsReportTheNotifyWindow(t *testing.T) {
	r := newRig(t, func(c *api.Config) { c.Settings = &fakeSettings{dir: "/apps"}; c.Notices = &fakeNotices{window: 45} })
	r.signIn(t)
	if w := r.do(t, req{path: "/api/settings"}); w.Code != 200 || !strings.Contains(w.Body.String(), `"notifyWindowMinutes":45`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	none := newRig(t, func(c *api.Config) { c.Settings = &fakeSettings{dir: "/apps"} })
	none.signIn(t)
	if w := none.do(t, req{path: "/api/settings"}); w.Code != 200 || !strings.Contains(w.Body.String(), `"notifyWindowMinutes":30`) {
		t.Fatalf("default: %d %s", w.Code, w.Body)
	}
}

func TestPutNotifyWindow(t *testing.T) {
	n := &fakeNotices{window: 30}
	r := newRig(t, func(c *api.Config) { c.Notices = n })
	r.signIn(t)
	put := func(body string) *httptest.ResponseRecorder {
		return r.do(t, req{method: http.MethodPut, path: "/api/settings/notify-window", body: body, origin: api.HomeOrigin, csrf: r.csrf})
	}
	if w := put(`{"minutes":60}`); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"minutes":60}` || n.window != 60 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w := put(`{"minutes":25}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_setting") || !strings.Contains(w.Body.String(), "notifyWindowMinutes") || n.window != 60 {
		t.Fatalf("outside the stops: %d %s", w.Code, w.Body)
	}
	for _, body := range []string{`{}`, `{"minutes":"60"}`, `{"minutes":60,"x":1}`} {
		if w := put(body); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if w := r.do(t, req{method: http.MethodPut, path: "/api/settings/notify-window", body: `{"minutes":10}`, origin: api.HomeOrigin}); w.Code != 403 {
		t.Errorf("without CSRF: %d", w.Code)
	}
	n.err = errors.New("disk")
	if w := put(`{"minutes":10}`); w.Code != 500 || strings.Contains(w.Body.String(), "disk") {
		t.Errorf("failure: %d %s", w.Code, w.Body)
	}
	none := newRig(t)
	none.signIn(t)
	if w := none.do(t, req{method: http.MethodPut, path: "/api/settings/notify-window", body: `{"minutes":10}`, origin: api.HomeOrigin, csrf: none.csrf}); w.Code != 501 {
		t.Errorf("no service: %d", w.Code)
	}
}

func TestMarkNotificationsSeen(t *testing.T) {
	n := &fakeNotices{}
	r := newRig(t, func(c *api.Config) { c.Notices = n })
	r.signIn(t)
	post := func(rq req) *httptest.ResponseRecorder {
		rq.method, rq.path = http.MethodPost, "/api/notifications/seen"
		return r.do(t, rq)
	}
	if w := post(req{origin: api.HomeOrigin, csrf: r.csrf}); w.Code != 204 || w.Body.Len() != 0 || len(n.seen) != 1 {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	if !n.seen[0].Equal(r.clock.Now()) {
		t.Errorf("seen at %v, not the server's now", n.seen[0])
	}
	if w := post(req{origin: api.HomeOrigin}); w.Code != 403 {
		t.Errorf("without CSRF: %d", w.Code)
	}
	if w := post(req{origin: api.HomeOrigin, csrf: r.csrf, noCookie: true}); w.Code != 401 {
		t.Errorf("no session: %d", w.Code)
	}
	if len(n.seen) != 1 {
		t.Errorf("a refused request marked seen: %d", len(n.seen))
	}
	n.err = errors.New("disk")
	if w := post(req{origin: api.HomeOrigin, csrf: r.csrf}); w.Code != 500 {
		t.Errorf("failure: %d", w.Code)
	}
	none := newRig(t)
	none.signIn(t)
	if w := none.do(t, req{method: http.MethodPost, path: "/api/notifications/seen", origin: api.HomeOrigin, csrf: none.csrf}); w.Code != 501 {
		t.Errorf("no service: %d", w.Code)
	}
}
