package auth_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/github"
	"github.com/ATP-MiNTo/HomeBase/server/internal/secrets"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

// fakeGitHub answers the token endpoint and GET /user.
type fakeGitHub struct {
	mu       sync.Mutex
	forms    []url.Values
	token    func(form url.Values) (int, map[string]any)
	scopes   string // X-OAuth-Scopes; "-" for none
	reject   bool
	userHits int
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/token":
		_ = r.ParseForm()
		f.forms = append(f.forms, r.PostForm)
		status, body := f.token(r.PostForm)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	case "/user":
		f.userHits++
		if f.reject || r.Header.Get("Authorization") == "Bearer bad" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.scopes != "-" {
			w.Header().Set("X-OAuth-Scopes", f.scopes)
		}
		_, _ = w.Write([]byte(`{"login":"mona","avatar_url":"https://avatars.example/m"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type ghRig struct {
	g     *auth.GitHub
	fake  *fakeGitHub
	sec   *secrets.Memory
	clock *testutil.Clock
}

func newGHRig(t *testing.T) *ghRig {
	t.Helper()
	fake := &fakeGitHub{scopes: "-", token: func(url.Values) (int, map[string]any) {
		return 200, map[string]any{"access_token": "ghu_1", "refresh_token": "ghr_1", "expires_in": 28800}
	}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clock := testutil.NewClock()
	sec := secrets.NewMemory()
	g := auth.NewGitHub(auth.GitHubConfig{Secrets: sec, States: db, HTTP: srv.Client(),
		API:       &github.Client{HTTP: srv.Client(), APIBase: srv.URL},
		Endpoints: auth.Endpoints{Authorize: srv.URL + "/authorize", Token: srv.URL + "/token"},
		Clock:     clock.Now, Rand: &testutil.Rand{}, Port: 4300})
	return &ghRig{g: g, fake: fake, sec: sec, clock: clock}
}

func (r *ghRig) start(t *testing.T, session string) url.Values {
	t.Helper()
	target, err := r.g.Start(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(target)
	return u.Query()
}

func TestGitHubSignInFlow(t *testing.T) {
	r := newGHRig(t)
	if _, err := r.g.Start(ctx, "s"); !errors.Is(err, auth.ErrNotConfigured) {
		t.Fatalf("unconfigured start: %v", err)
	}
	if err := r.g.SetClient(auth.Client{ClientID: " id ", ClientSecret: ""}); !errors.Is(err, auth.ErrNotConfigured) {
		t.Fatal("empty secret accepted")
	}
	if err := r.g.SetClient(auth.Client{ClientID: " id ", ClientSecret: "sec"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := r.g.Client(); c.ClientID != "id" {
		t.Fatalf("client %+v", c)
	}
	q := r.start(t, "s")
	if q.Get("client_id") != "id" || q.Get("redirect_uri") != "http://127.0.0.1:4300/oauth/github/callback" ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("scope") != "" {
		t.Fatalf("authorize query %v", q)
	}
	// A state of another session is refused and spent.
	if err := r.g.Complete(ctx, "c", q.Get("state"), "other"); !errors.Is(err, auth.ErrInvalidState) {
		t.Fatalf("other session: %v", err)
	}
	if err := r.g.Complete(ctx, "c", q.Get("state"), "s"); !errors.Is(err, auth.ErrInvalidState) {
		t.Fatalf("reused state: %v", err)
	}
	q = r.start(t, "s")
	if err := r.g.Complete(ctx, "c", q.Get("state"), "s"); err != nil {
		t.Fatal(err)
	}
	form := r.fake.forms[0]
	if form.Get("code") != "c" || form.Get("code_verifier") == "" || form.Get("client_secret") != "sec" {
		t.Fatalf("exchange form %v", form)
	}
	a, err := r.g.Account()
	if err != nil || !a.Connected || a.Method != auth.MethodApp || a.Login != "mona" || a.AvatarURL == "" {
		t.Fatalf("account %+v %v", a, err)
	}
	if tok, method, err := r.g.Access(ctx); tok != "ghu_1" || method != auth.MethodApp || err != nil {
		t.Fatalf("access %q %q %v", tok, method, err)
	}
	// An expired state is refused.
	q = r.start(t, "s")
	r.clock.Advance(auth.StateTTL)
	if err := r.g.Complete(ctx, "c", q.Get("state"), "s"); !errors.Is(err, auth.ErrInvalidState) {
		t.Fatalf("expired state: %v", err)
	}
}

func TestGitHubExchangeFailures(t *testing.T) {
	r := newGHRig(t)
	_ = r.g.SetClient(auth.Client{ClientID: "id", ClientSecret: "sec"})
	q := r.start(t, "s")
	if err := r.g.Complete(ctx, "", q.Get("state"), "s"); !errors.Is(err, auth.ErrExchange) {
		t.Fatalf("empty code: %v", err)
	}
	r.fake.token = func(url.Values) (int, map[string]any) { return 200, map[string]any{"error": "bad_verification_code"} }
	q = r.start(t, "s")
	if err := r.g.Complete(ctx, "c", q.Get("state"), "s"); !errors.Is(err, auth.ErrExchange) {
		t.Fatalf("refused code: %v", err)
	}
	if a, _ := r.g.Account(); a.Connected || a.Login != "" {
		t.Fatal("signed in after a failure")
	}
}

func TestGitHubRefreshRotatesAndMarksReconnect(t *testing.T) {
	r := newGHRig(t)
	_ = r.g.SetClient(auth.Client{ClientID: "id", ClientSecret: "sec"})
	q := r.start(t, "s")
	if err := r.g.Complete(ctx, "c", q.Get("state"), "s"); err != nil {
		t.Fatal(err)
	}
	r.fake.token = func(f url.Values) (int, map[string]any) {
		if f.Get("grant_type") != "refresh_token" || f.Get("refresh_token") != "ghr_1" {
			return 200, map[string]any{"error": "bad_refresh_token"}
		}
		return 200, map[string]any{"access_token": "ghu_2", "refresh_token": "ghr_2", "expires_in": 28800}
	}
	r.clock.Advance(8 * time.Hour)
	if tok, _, err := r.g.Access(ctx); tok != "ghu_2" || err != nil {
		t.Fatalf("refresh: %q %v", tok, err)
	}
	if tok, _, _ := r.g.Access(ctx); tok != "ghu_2" || len(r.fake.forms) != 2 {
		t.Fatal("refreshed again while valid")
	}
	// The stored refresh token is now ghr_2, which the fake rejects.
	r.clock.Advance(8 * time.Hour)
	if _, _, err := r.g.Access(ctx); !errors.Is(err, auth.ErrNeedsReconnect) {
		t.Fatalf("bad refresh: %v", err)
	}
	if a, _ := r.g.Account(); a.Connected || a.Login != "mona" {
		t.Fatalf("account after rejected refresh %+v", a)
	}
	if r.g.GitToken(ctx) != "" {
		t.Fatal("git got a token that needs a reconnect")
	}
}

func TestGitHubPAT(t *testing.T) {
	r := newGHRig(t)
	if err := r.g.SetPAT(ctx, "bad"); !errors.Is(err, github.ErrBadCredentials) {
		t.Fatalf("bad token: %v", err)
	}
	r.fake.scopes = "read:org, gist"
	if err := r.g.SetPAT(ctx, "ghp_x"); !errors.Is(err, auth.ErrInsufficientScope) {
		t.Fatalf("classic without repo: %v", err)
	}
	r.fake.scopes = "repo, read:org"
	if err := r.g.SetPAT(ctx, " ghp_x "); err != nil {
		t.Fatal(err)
	}
	if tok, method, _ := r.g.Access(ctx); tok != "ghp_x" || method != auth.MethodPAT {
		t.Fatalf("pat access %q %q", tok, method)
	}
	r.g.MarkRejected()
	if a, _ := r.g.Account(); a.Connected {
		t.Fatal("rejected token still connected")
	}
	r.fake.scopes = "-" // fine-grained
	if err := r.g.SetPAT(ctx, "github_pat_y"); err != nil {
		t.Fatal(err)
	}
	raw, _ := r.sec.Get(secrets.GitHubToken)
	if strings.Contains(string(raw), "ghp_x") {
		t.Fatal("old token kept")
	}
	if err := r.g.SignOut(); err != nil {
		t.Fatal(err)
	}
	if err := r.g.SignOut(); err != nil {
		t.Fatal("second sign-out failed")
	}
	if _, _, err := r.g.Access(ctx); !errors.Is(err, auth.ErrNotConnected) {
		t.Fatalf("access after sign-out: %v", err)
	}
}
