package store_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

func open(t *testing.T) (*store.Store, string, *testutil.Clock) {
	t.Helper()
	clock := testutil.NewClock()
	path := filepath.Join(t.TempDir(), "data.db")
	s, err := store.Open(path, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path, clock
}

func TestMigrateFromEmptyAndReopen(t *testing.T) {
	s, path, clock := open(t)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN
		('settings','apps','runs','sessions','oauth_states','schema_migrations')`).Scan(&n); err != nil || n != 6 {
		t.Fatalf("tables: %d %v", n, err)
	}
	_ = s.Close()
	s2, err := store.Open(path, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	_ = s2.Close()
}

func TestSettings(t *testing.T) {
	s, _, _ := open(t)
	ctx := context.Background()
	var dir string
	if err := s.GetSetting(ctx, store.SettingAppsDir, &dir); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	for _, v := range []string{"/a", "/b"} {
		if err := s.PutSetting(ctx, store.SettingAppsDir, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.GetSetting(ctx, store.SettingAppsDir, &dir); err != nil || dir != "/b" {
		t.Fatal(dir, err)
	}
}

func TestAppsAndApproval(t *testing.T) {
	s, _, clock := open(t)
	ctx := context.Background()
	if err := s.RecordSeen(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSeen(ctx, []store.SeenApp{{Folder: "one", ID: "a"}, {Folder: "two"}}); err != nil {
		t.Fatal(err)
	}
	first := clock.Now()
	clock.Advance(time.Hour)
	if err := s.RecordSeen(ctx, []store.SeenApp{{Folder: "one", ID: "b"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, "one", "fp"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLastGood(ctx, "one", "c1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRollback(ctx, "one", "c0"); err != nil {
		t.Fatal(err)
	}
	apps, err := s.LoadApps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := apps["one"]
	if len(apps) != 2 || a.ID != "b" || a.ApprovedFingerprint != "fp" || !a.ApprovedAt.Equal(clock.Now()) ||
		a.LastGoodCommit != "c1" || a.RollbackCommit != "c0" || !a.FirstSeenAt.Equal(first) {
		t.Fatalf("%+v", apps)
	}
	if err := s.ForgetApproval(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	apps, _ = s.LoadApps(ctx)
	if apps["one"].ApprovedFingerprint != "" || !apps["one"].ApprovedAt.IsZero() {
		t.Fatal("approval kept")
	}
	if err := s.Approve(ctx, "missing", "fp"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestRunsTrimEndAndOrphans(t *testing.T) {
	s, _, clock := open(t)
	ctx := context.Background()
	_ = s.RecordSeen(ctx, []store.SeenApp{{Folder: "one"}, {Folder: "two"}})
	var last int64
	for i := range store.KeepRuns + 5 {
		clock.Advance(time.Second)
		id, err := s.InsertRun(ctx, store.Run{Folder: "one", PID: 100 + i, Port: 5000, StartedAt: clock.Now(), UpdateOutcome: "none"})
		if err != nil {
			t.Fatal(err)
		}
		last = id
	}
	other, _ := s.InsertRun(ctx, store.Run{Folder: "two", PID: 9, Port: 6000, StartedAt: clock.Now(), UpdateOutcome: "none"})
	runs, err := s.ListRuns(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != store.KeepRuns || runs[0].ID != last {
		t.Fatalf("kept %d, newest %d", len(runs), runs[0].ID)
	}
	if err := s.MarkReady(ctx, last, clock.Now()); err != nil {
		t.Fatal(err)
	}
	code := 3
	if err := s.EndRun(ctx, last, clock.Now(), &code); err != nil {
		t.Fatal(err)
	}
	if err := s.EndRun(ctx, last, clock.Now(), &code); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("ended twice")
	}
	open, err := s.OpenRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != store.KeepRuns {
		t.Fatalf("open runs: %d", len(open))
	}
	ids := make([]int64, 0, len(open))
	for _, r := range open {
		ids = append(ids, r.ID)
	}
	if err := s.EndRuns(ctx, nil, clock.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.EndRuns(ctx, ids, clock.Now()); err != nil {
		t.Fatal(err)
	}
	if open, _ := s.OpenRuns(ctx); len(open) != 0 {
		t.Fatalf("still open: %d", len(open))
	}
	latest, err := s.LatestRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if latest["one"].ID != last || *latest["one"].ExitCode != 3 || latest["one"].ReadyAt.IsZero() || latest["two"].ID != other || latest["two"].ExitCode != nil {
		t.Fatalf("%+v", latest)
	}
}

func TestSessionsAndOAuthStates(t *testing.T) {
	s, _, clock := open(t)
	ctx := context.Background()
	h := sha256.Sum256([]byte("id"))
	now := clock.Now()
	if err := s.InsertSession(ctx, store.Session{IDHash: h, CreatedAt: now, LastIssuedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SlideSession(ctx, h, now, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSessions(ctx, now)
	if err != nil || len(got) != 1 || !got[0].ExpiresAt.Equal(now.Add(2*time.Hour)) {
		t.Fatal(got, err)
	}
	if err := s.DeleteSession(ctx, h); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAllSessions(ctx); err != nil {
		t.Fatal(err)
	}
	st := store.OAuthState{Hash: h, Provider: "github", SessionKey: "k", ExpiresAt: now.Add(time.Minute)}
	if err := s.InsertOAuthState(ctx, st, now); err != nil {
		t.Fatal(err)
	}
	if v, err := s.ConsumeOAuthState(ctx, h); err != nil || v.SessionKey != "k" {
		t.Fatal(v, err)
	}
	if _, err := s.ConsumeOAuthState(ctx, h); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("consumed twice")
	}
}
