package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api"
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
