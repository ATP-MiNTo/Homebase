package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api"
	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/github"
)

type fakeGitHub struct {
	client    *auth.Client
	account   auth.Account
	session   string
	completed []string
	cloned    []string
	repos     []github.Repo
	q         string
	refresh   bool
	forgets   int
	err       error
	startErr  error
}

func (f *fakeGitHub) Client() (auth.Client, error) {
	if f.client == nil {
		return auth.Client{}, auth.ErrNotConfigured
	}
	return *f.client, nil
}
func (f *fakeGitHub) SetClient(c auth.Client) error { f.client = &c; return f.err }
func (f *fakeGitHub) CallbackURL() string           { return "http://127.0.0.1:4300/oauth/github/callback" }
func (f *fakeGitHub) Start(_ context.Context, key string) (string, error) {
	f.session = key
	return "https://github.com/login/oauth/authorize?state=s", f.startErr
}
func (f *fakeGitHub) Complete(_ context.Context, code, state, _ string) error {
	f.completed = append(f.completed, code+"/"+state)
	return f.err
}
func (f *fakeGitHub) SetPAT(context.Context, string) error { return f.err }
func (f *fakeGitHub) Account() (auth.Account, error)       { return f.account, nil }
func (f *fakeGitHub) SignOut() error                       { return f.err }
func (f *fakeGitHub) Repos(_ context.Context, q string, refresh bool) ([]github.Repo, error) {
	f.q, f.refresh = q, refresh
	return f.repos, f.err
}
func (f *fakeGitHub) Forget() { f.forgets++ }
func (f *fakeGitHub) Clone(owner, repo string) error {
	f.cloned = append(f.cloned, owner+"/"+repo)
	return f.err
}

func TestGitHubEndpoints(t *testing.T) {
	gh := &fakeGitHub{repos: []github.Repo{{Owner: "o", Name: "r", Private: true, Description: "d"}}}
	r := newRig(t, func(c *api.Config) { c.GitHub = gh })
	r.signIn(t)
	write := func(method, path, body string) (int, string) {
		w := r.do(t, req{method: method, path: path, body: body, origin: api.HomeOrigin, csrf: r.csrf})
		return w.Code, w.Body.String()
	}
	if w := r.do(t, req{path: "/api/setup"}); !strings.Contains(w.Body.String(), `"configured":false`) ||
		!strings.Contains(w.Body.String(), "127.0.0.1:4300/oauth/github/callback") {
		t.Fatalf("setup %s", w.Body)
	}
	if code, _ := write("PUT", "/api/setup/github", `{"clientId":"id","clientSecret":"s"}`); code != 204 {
		t.Fatalf("put setup %d", code)
	}
	if w := r.do(t, req{path: "/api/setup"}); !strings.Contains(w.Body.String(), `"clientId":"id"`) ||
		strings.Contains(w.Body.String(), `"s"`) {
		t.Fatalf("setup after put %s", w.Body)
	}
	if w := r.do(t, req{path: "/api/accounts"}); !strings.Contains(w.Body.String(), `"connected":false`) {
		t.Fatalf("accounts %s", w.Body)
	}
	gh.account = auth.Account{Connected: true, Method: "app", Login: "mona"}
	if w := r.do(t, req{path: "/api/accounts"}); !strings.Contains(w.Body.String(), `"login":"mona"`) {
		t.Fatalf("accounts %s", w.Body)
	}
	if code, _ := write("POST", "/api/oauth/complete", `{"code":"c","state":"s"}`); code != 204 || gh.completed[0] != "c/s" {
		t.Fatalf("complete %d %v", code, gh.completed)
	}
	if code, _ := write("POST", "/api/oauth/complete", `{"error":"access_denied","code":"c","state":"s2"}`); code != 204 || gh.completed[1] != "/s2" {
		t.Fatalf("denied complete keeps the code: %v", gh.completed)
	}
	if w := r.do(t, req{path: "/api/github/repos?q=x&refresh=true"}); w.Code != 200 || gh.q != "x" || !gh.refresh ||
		!strings.Contains(w.Body.String(), `"description":"d"`) {
		t.Fatalf("repos %d %s", w.Code, w.Body)
	}
	if code, _ := write("POST", "/api/clone", `{"owner":"o","repo":"r"}`); code != 202 || gh.cloned[0] != "o/r" {
		t.Fatalf("clone %d", code)
	}
	if code, _ := write("POST", "/api/clone", `{"owner":"o","repo":"r/../x"}`); code != 400 {
		t.Fatalf("bad repo name %d", code)
	}
	if code, _ := write("PUT", "/api/github/pat", `{"token":"ghp_aaaaaaaaaaaaaaaaaaaa"}`); code != 204 {
		t.Fatalf("pat %d", code)
	}
	if code, _ := write("DELETE", "/api/accounts/github", ""); code != 204 || gh.forgets != 4 {
		t.Fatalf("sign out %d, forgets %d", code, gh.forgets)
	}

	errs := []struct {
		err  error
		code string
		path string
	}{
		{auth.ErrNotConnected, "not_connected", "/api/github/repos"},
		{github.ErrBadCredentials, "not_connected", "/api/github/repos"},
		{&github.StatusError{Op: "x", Status: 500}, "upstream_error", "/api/github/repos"},
		{github.ErrBusy, "busy", "/api/clone"},
		{github.ErrFolderExists, "folder_exists", "/api/clone"},
		{auth.ErrInvalidState, "invalid_oauth_state", "/api/oauth/complete"},
		{auth.ErrExchange, "oauth_exchange_failed", "/api/oauth/complete"},
		{auth.ErrInsufficientScope, "invalid_token", "/api/github/pat"},
		{github.ErrBadCredentials, "invalid_token", "/api/github/pat"},
	}
	bodies := map[string]string{"/api/clone": `{"owner":"o","repo":"r"}`, "/api/oauth/complete": `{"code":"c","state":"s"}`,
		"/api/github/pat": `{"token":"ghp_aaaaaaaaaaaaaaaaaaaa"}`}
	for _, c := range errs {
		gh.err = c.err
		var body string
		if c.path == "/api/github/repos" {
			body = r.do(t, req{path: c.path}).Body.String()
		} else {
			m := "POST"
			if c.path == "/api/github/pat" {
				m = "PUT"
			}
			_, body = write(m, c.path, bodies[c.path])
		}
		if !strings.Contains(body, `"code":"`+c.code+`"`) {
			t.Errorf("%v on %s: %s", c.err, c.path, body)
		}
	}
	gh.err = errors.New("boom")
	if w := r.do(t, req{path: "/api/github/repos"}); w.Code != 500 || strings.Contains(w.Body.String(), "boom") {
		t.Fatalf("internal error leaked: %s", w.Body)
	}
}

func TestOAuthNavigations(t *testing.T) {
	gh := &fakeGitHub{}
	r := newRig(t, func(c *api.Config) { c.GitHub = gh })
	r.signIn(t)
	w := r.do(t, req{path: "/oauth/github/start"})
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "https://github.com/login/oauth/authorize") ||
		gh.session == "" {
		t.Fatalf("start %d %v", w.Code, w.Header())
	}
	if w := r.do(t, req{path: "/oauth/github/start", noCookie: true}); w.Code != http.StatusUnauthorized {
		t.Fatalf("start without session %d", w.Code)
	}
	gh.startErr = auth.ErrNotConfigured
	if w := r.do(t, req{path: "/oauth/github/start"}); w.Header().Get("Location") != "/oauth/finish/?error=not_configured" {
		t.Fatalf("unconfigured start %v", w.Header())
	}
	cases := map[string]string{
		"/oauth/github/callback?code=abc&state=s_1":                       "http://homebase.localhost:4300/oauth/finish/?code=abc&state=s_1",
		"/oauth/github/callback?error=access_denied":                      "http://homebase.localhost:4300/oauth/finish/?error=access_denied",
		"/oauth/github/callback?error=access_denied&state=s_1":            "http://homebase.localhost:4300/oauth/finish/?error=access_denied&state=s_1",
		"/oauth/github/callback?error=access_denied&state=%3Cb%3E":        "http://homebase.localhost:4300/oauth/finish/?error=access_denied",
		"/oauth/github/callback?error=Bad%20Thing":                        "http://homebase.localhost:4300/oauth/finish/?error=invalid_callback",
		"/oauth/github/callback?code=%3Cscript%3E&state=s":                "http://homebase.localhost:4300/oauth/finish/?error=invalid_callback",
		"/oauth/github/callback?code=a&state=" + strings.Repeat("s", 200): "http://homebase.localhost:4300/oauth/finish/?error=invalid_callback",
	}
	for path, want := range cases {
		w := r.do(t, req{host: "127.0.0.1:4300", path: path, noCookie: true, site: "cross-site"})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != want {
			t.Errorf("%s: %d %s", path, w.Code, w.Header().Get("Location"))
		}
	}
	if len(gh.completed) != 0 {
		t.Fatal("callback completed the sign-in without a session")
	}
}
