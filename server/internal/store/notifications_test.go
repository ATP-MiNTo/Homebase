package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

func msg(id, to string) store.NewNotification {
	return store.NewNotification{ID: id, From: "a", To: to, Type: "alert", Priority: "normal",
		Envelope: []byte(`{"title":"Title ` + id + `"}`)}
}

func ids(list []store.Notification) []string {
	var out []string
	for _, n := range list {
		out = append(out, n.ID)
	}
	return out
}

func TestNotificationsInsertListAndQueue(t *testing.T) {
	s, _, clock := open(t)
	ctx := context.Background()
	full, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m1", "b"), msg("m2", "c"), msg("m3", "b")}, 500)
	if err != nil || len(full) != 0 {
		t.Fatal(full, err)
	}
	if full, err := s.InsertNotifications(ctx, nil, 500); err != nil || full != nil {
		t.Fatal(full, err)
	}
	clock.Advance(time.Second)
	if _, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m4", "b")}, 500); err != nil {
		t.Fatal(err)
	}
	queued, err := s.QueuedFor(ctx, "b", 10)
	if err != nil || !slices.Equal(ids(queued), []string{"m1", "m3", "m4"}) {
		t.Fatal(ids(queued), err)
	}
	if q := queued[0]; q.Title != "Title m1" || q.Status != "queued" || q.Attempts != 0 || q.From != "a" || q.Type != "alert" ||
		!q.DeliveredAt.IsZero() || string(q.Envelope) != `{"title":"Title m1"}` {
		t.Fatalf("%+v", q)
	}
	if limited, _ := s.QueuedFor(ctx, "b", 2); len(limited) != 2 {
		t.Fatal(ids(limited))
	}
	all, err := s.ListNotifications(ctx, 3)
	if err != nil || !slices.Equal(ids(all), []string{"m4", "m3", "m2"}) {
		t.Fatal(ids(all), err)
	}
	// The log carries the title but not the envelope.
	for _, n := range all {
		if n.Title == "" || n.Envelope != nil {
			t.Fatalf("%+v", n)
		}
	}
	if all[0].Title != "Title m4" {
		t.Fatal(all[0].Title)
	}
}

func TestNotificationsMarkDeliveredAndAttempts(t *testing.T) {
	s, _, clock := open(t)
	ctx := context.Background()
	if _, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m1", "b"), msg("m2", "b"), msg("m3", "c")}, 500); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAttempt(ctx, "m1", "HTTP 500"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAttempt(ctx, "ghost", "x"); err == nil {
		t.Fatal("unknown id recorded")
	}
	clock.Advance(time.Minute)
	// m3 belongs to c: an ack from b must not touch it. m1 pushed counts one more attempt.
	done, err := s.MarkDelivered(ctx, "b", []string{"m1", "m3", "nope"}, clock.Now(), true)
	if err != nil || !slices.Equal(done, []string{"m1"}) {
		t.Fatal(done, err)
	}
	if done, err := s.MarkDelivered(ctx, "b", []string{"m1"}, clock.Now(), false); err != nil || len(done) != 0 {
		t.Fatalf("delivered twice: %v %v", done, err)
	}
	if done, err := s.MarkDelivered(ctx, "b", nil, clock.Now(), false); err != nil || done != nil {
		t.Fatal(done, err)
	}
	if done, err := s.MarkDelivered(ctx, "b", []string{"m2"}, clock.Now(), false); err != nil || len(done) != 1 {
		t.Fatal(done, err)
	}
	all, _ := s.ListNotifications(ctx, 10)
	by := map[string]store.Notification{}
	for _, n := range all {
		by[n.ID] = n
	}
	if m := by["m1"]; m.Status != "delivered" || m.Attempts != 2 || m.LastError != "HTTP 500" || !m.DeliveredAt.Equal(clock.Now()) {
		t.Fatalf("%+v", m)
	}
	if m := by["m2"]; m.Status != "delivered" || m.Attempts != 0 {
		t.Fatalf("%+v", m)
	}
	if m := by["m3"]; m.Status != "queued" {
		t.Fatalf("%+v", m)
	}
	if err := s.RecordAttempt(ctx, "m1", "late"); err == nil {
		t.Fatal("attempt recorded on a delivered message")
	}
	if q, _ := s.QueuedFor(ctx, "b", 10); len(q) != 0 {
		t.Fatal(ids(q))
	}
}

func TestNotificationsInboxCap(t *testing.T) {
	s, _, _ := open(t)
	ctx := context.Background()
	if _, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m1", "b"), msg("m2", "b")}, 2); err != nil {
		t.Fatal(err)
	}
	full, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m3", "b"), msg("m4", "c"), msg("m5", "b")}, 2)
	if err != nil || !slices.Equal(full, []string{"b"}) {
		t.Fatal(full, err)
	}
	all, _ := s.ListNotifications(ctx, 10)
	if len(all) != 3 {
		t.Fatalf("stored %v", ids(all))
	}
	// A batch that fills the cap itself stops at it.
	full, err = s.InsertNotifications(ctx, []store.NewNotification{msg("m6", "c"), msg("m7", "c")}, 2)
	if err != nil || !slices.Equal(full, []string{"c"}) {
		t.Fatal(full, err)
	}
	if q, _ := s.QueuedFor(ctx, "c", 10); !slices.Equal(ids(q), []string{"m4", "m6"}) {
		t.Fatal(ids(q))
	}
	// Delivered messages free the room.
	if _, err := s.MarkDelivered(ctx, "b", []string{"m1"}, time.Now(), false); err != nil {
		t.Fatal(err)
	}
	if full, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m8", "b")}, 2); err != nil || len(full) != 0 {
		t.Fatal(full, err)
	}
}

func TestNotificationsTrim(t *testing.T) {
	s, _, clock := open(t)
	ctx := context.Background()
	// One old queued message and more delivered ones than are kept.
	if _, err := s.InsertNotifications(ctx, []store.NewNotification{msg("old", "z")}, 500); err != nil {
		t.Fatal(err)
	}
	var batch []store.NewNotification
	var all []string
	for i := range store.KeepDelivered + 20 {
		id := fmt.Sprintf("d%04d", i)
		all = append(all, id)
		batch = append(batch, msg(id, "b"))
	}
	clock.Advance(store.QueuedMaxAge + time.Hour)
	if _, err := s.InsertNotifications(ctx, batch[:600], 5000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertNotifications(ctx, batch[600:], 5000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkDelivered(ctx, "b", all, clock.Now(), true); err != nil {
		t.Fatal(err)
	}
	// Any insert trims.
	if _, err := s.InsertNotifications(ctx, []store.NewNotification{msg("new", "b")}, 5000); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListNotifications(ctx, 5000)
	if err != nil {
		t.Fatal(err)
	}
	delivered, queued := 0, 0
	for _, n := range list {
		switch n.ID {
		case "old":
			t.Fatal("queued message older than 7 days kept")
		case "new":
			queued++
		default:
			delivered++
		}
	}
	if delivered != store.KeepDelivered || queued != 1 {
		t.Fatalf("delivered %d, queued %d", delivered, queued)
	}
	// All rows share one second, so the newest by insert order are kept: the last ones.
	if slices.Contains(ids(list), "d0000") || !slices.Contains(ids(list), all[len(all)-1]) {
		t.Fatal("trim kept the wrong delivered rows")
	}
}

func TestNotificationTimesSince(t *testing.T) {
	s, _, clock := open(t)
	ctx := context.Background()
	start := clock.Now()
	if got, err := s.NotificationTimesSince(ctx, start, 10); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	if _, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m1", "b"), msg("m2", "c")}, 500); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Hour)
	if _, err := s.InsertNotifications(ctx, []store.NewNotification{msg("m3", "b")}, 500); err != nil {
		t.Fatal(err)
	}
	got, err := s.NotificationTimesSince(ctx, start, 10)
	if err != nil || len(got) != 3 || !got[2].Equal(start.Truncate(time.Second)) || !got[0].Equal(start.Add(time.Hour).Truncate(time.Second)) {
		t.Fatalf("all: %v %v", got, err)
	}
	if got, err := s.NotificationTimesSince(ctx, start.Add(time.Minute), 10); err != nil || len(got) != 1 {
		t.Fatalf("since a minute later: %v %v", got, err)
	}
	// The limit keeps the newest: only the one an hour later.
	if got, err := s.NotificationTimesSince(ctx, start, 1); err != nil || len(got) != 1 || !got[0].Equal(start.Add(time.Hour).Truncate(time.Second)) {
		t.Fatalf("limit 1: %v %v", got, err)
	}
}
