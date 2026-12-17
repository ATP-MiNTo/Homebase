package api_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api"
	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

type rig struct {
	h        http.Handler
	launcher *auth.Launcher
	cookie   string
	csrf     string
	proxied  []string
	clock    *testutil.Clock
}

func newRig(t *testing.T, mutate ...func(*api.Config)) *rig {
	t.Helper()
	clock := testutil.NewClock()
	rnd := &testutil.Rand{}
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "data.db"), clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	l, err := auth.NewLauncher(filepath.Join(dir, "launch.token"), 4300, clock.Now, rnd, discard)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{launcher: l, clock: clock}
	cfg := api.Config{
		Version:  "1.2.3",
		Sessions: auth.NewSessions(make([]byte, 32), clock.Now, rnd, db, discard),
		Launcher: l,
		Store:    db,
		Web:      fstest.MapFS{"index.html": {Data: []byte("<html>page</html>")}, "assets/a.js": {Data: []byte("x")}, ".hidden": {Data: []byte("hidden")}},
		Proxy: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			r.proxied = append(r.proxied, req.Host)
			w.WriteHeader(299)
		}),
		Log:   discard,
		Clock: clock.Now,
	}
	for _, m := range mutate {
		m(&cfg)
	}
	h, err := api.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.h = h
	return r
}

type req struct {
	method, host, path, body string
	origin, site, csrf       string
	noCookie                 bool
}

func (r *rig) do(t *testing.T, q req) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if q.body != "" {
		body = strings.NewReader(q.body)
	}
	if q.method == "" {
		q.method = http.MethodGet
	}
	hr := httptest.NewRequest(q.method, "http://x"+q.path, body)
	hr.Host = q.host
	if hr.Host == "" {
		hr.Host = "homebase.localhost:4300"
	}
	if q.body != "" {
		hr.Header.Set("Content-Type", "application/json")
	}
	if q.origin != "" {
		hr.Header.Set("Origin", q.origin)
	}
	site := q.site
	if site == "" {
		site = "same-origin"
	}
	hr.Header.Set("Sec-Fetch-Site", site)
	if q.csrf != "" {
		hr.Header.Set("X-HB-CSRF", q.csrf)
	}
	if r.cookie != "" && !q.noCookie {
		hr.Header.Set("Cookie", r.cookie)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, hr)
	return w
}

// signIn runs the launch flow and keeps the cookie and CSRF token.
func (r *rig) signIn(t *testing.T) {
	t.Helper()
	w := r.do(t, req{method: http.MethodPost, path: "/api/session", origin: api.HomeOrigin,
		body: `{"launchToken":"` + r.launcher.Current() + `"}`})
	if w.Code != http.StatusNoContent {
		t.Fatalf("create session: %d %s", w.Code, w.Body)
	}
	c := w.Result().Cookies()
	if len(c) != 1 || c[0].Name != "hb_session" || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode || c[0].Domain != "" {
		t.Fatalf("cookie %+v", c)
	}
	r.cookie = "hb_session=" + c[0].Value
	w = r.do(t, req{path: "/api/session"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"version":"1.2.3"`) {
		t.Fatalf("get session: %d %s", w.Code, w.Body)
	}
	r.csrf = w.Body.String()[strings.Index(w.Body.String(), `"csrf":"`)+8:]
	r.csrf = r.csrf[:strings.Index(r.csrf, `"`)]
}

func TestLaunchFlowAndTokenIsOneTime(t *testing.T) {
	r := newRig(t)
	token := r.launcher.Current()
	r.signIn(t)
	w := r.do(t, req{method: http.MethodPost, path: "/api/session", origin: api.HomeOrigin, body: `{"launchToken":"` + token + `"}`, noCookie: true})
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_launch_token") {
		t.Fatalf("reused token: %d %s", w.Code, w.Body)
	}
}

func TestHostRouting(t *testing.T) {
	r := newRig(t)
	cases := []struct {
		host, method, path string
		want               int
	}{
		{"homebase.localhost:4300", "GET", "/", 200},
		{"HOMEBASE.localhost:4300", "GET", "/anything/route", 200},
		{"127.0.0.1:4300", "GET", "/", 421},
		{"127.0.0.1:4300", "GET", "/api/apps", 421},
		{"127.0.0.1:4300", "GET", "/auth/launch", 303},
		{"localhost:4300", "GET", "/", 421},
		{"evil.example", "GET", "/", 421},
		{"app.localhost:4300", "GET", "/x", 299},
		{"a.b.localhost:4300", "GET", "/x", 421},
	}
	for _, c := range cases {
		w := r.do(t, req{host: c.host, method: c.method, path: c.path})
		if w.Code != c.want {
			t.Errorf("%s %s %s: %d, want %d", c.host, c.method, c.path, w.Code, c.want)
		}
	}
	if len(r.proxied) != 1 || r.proxied[0] != "app.localhost:4300" {
		t.Fatalf("proxied %v", r.proxied)
	}
	w := r.do(t, req{host: "127.0.0.1:4300", path: "/auth/launch"})
	if got := w.Header().Get("Location"); got != "http://homebase.localhost:4300/auth/launch" {
		t.Fatal(got)
	}
}

func TestLoopbackSessionCreate(t *testing.T) {
	r := newRig(t)
	w := r.do(t, req{host: "127.0.0.1:4300", method: http.MethodPost, path: "/api/session", origin: "http://127.0.0.1:4300",
		body: `{"launchToken":"` + r.launcher.Current() + `"}`})
	if w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRequestChecks(t *testing.T) {
	r := newRig(t)
	r.signIn(t)
	cases := []struct {
		name string
		q    req
		want int
		code string
	}{
		{"no session", req{path: "/api/session", noCookie: true}, 401, "unauthenticated"},
		{"cross site read", req{path: "/api/session", site: "cross-site"}, 403, "cross_site"},
		{"write bad origin", req{method: "POST", path: "/api/sessions/revoke-all", origin: "http://evil.example", csrf: r.csrf}, 403, "bad_origin"},
		{"write loopback origin", req{method: "POST", path: "/api/sessions/revoke-all", origin: "http://127.0.0.1:4300", csrf: r.csrf}, 403, "bad_origin"},
		{"write app origin", req{method: "POST", path: "/api/sessions/revoke-all", origin: "http://app.localhost:4300", csrf: r.csrf}, 403, "bad_origin"},
		{"write no csrf", req{method: "POST", path: "/api/sessions/revoke-all", origin: api.HomeOrigin}, 403, "bad_csrf"},
		{"write bad csrf", req{method: "POST", path: "/api/sessions/revoke-all", origin: api.HomeOrigin, csrf: "x"}, 403, "bad_csrf"},
		{"options", req{method: "OPTIONS", path: "/api/apps"}, 405, "cors_not_allowed"},
		{"unknown field", req{method: "PUT", path: "/api/settings", origin: api.HomeOrigin, csrf: r.csrf, body: `{"appsDir":"/x","extra":1}`}, 400, "invalid_body"},
		{"two values", req{method: "PUT", path: "/api/settings", origin: api.HomeOrigin, csrf: r.csrf, body: `{"appsDir":"/x"} {}`}, 400, "invalid_body"},
		{"too large", req{method: "PUT", path: "/api/settings", origin: api.HomeOrigin, csrf: r.csrf, body: `{"appsDir":"` + strings.Repeat("a", 70000) + `"}`}, 413, "body_too_large"},
		{"bad path param", req{method: "POST", path: "/api/apps/BAD_ID/start", origin: api.HomeOrigin, csrf: r.csrf}, 400, "invalid_body"},
		{"bad query", req{path: "/api/github/repos?q=" + strings.Repeat("a", 101)}, 400, "invalid_request"},
		{"unknown api", req{path: "/api/nope"}, 404, "not_found"},
	}
	for _, c := range cases {
		w := r.do(t, c.q)
		if w.Code != c.want || !strings.Contains(w.Body.String(), `"code":"`+c.code+`"`) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
}

func TestRevokeAllSignsOut(t *testing.T) {
	r := newRig(t)
	r.signIn(t)
	w := r.do(t, req{method: "POST", path: "/api/sessions/revoke-all", origin: api.HomeOrigin, csrf: r.csrf})
	if w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := r.do(t, req{path: "/api/session"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("still signed in: %d", w.Code)
	}
}

func TestSecurityHeadersAndStatic(t *testing.T) {
	r := newRig(t)
	r.signIn(t)
	w := r.do(t, req{path: "/"})
	h := w.Header()
	if !strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'; script-src 'self'") ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" ||
		h.Get("Cross-Origin-Opener-Policy") != "same-origin" || h.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("headers %v", h)
	}
	if !strings.Contains(w.Body.String(), "page") {
		t.Fatal("index not served")
	}
	if w := r.do(t, req{path: "/api/session"}); w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("api response cacheable")
	}
	if w := r.do(t, req{path: "/assets/a.js"}); !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("asset not immutable")
	}
	if w := r.do(t, req{path: "/missing.js"}); w.Code != 404 {
		t.Fatalf("missing asset %d", w.Code)
	}
	if w := r.do(t, req{path: "/.hidden"}); w.Code != 404 || strings.Contains(w.Body.String(), "hidden") {
		t.Fatal("dot file")
	}
}

func TestNotBuiltPage(t *testing.T) {
	r := newRig(t, func(c *api.Config) { c.Web = fstest.MapFS{} })
	if w := r.do(t, req{path: "/"}); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d", w.Code)
	}
}

func TestQuitRunsAfterResponse(t *testing.T) {
	quit := make(chan struct{})
	r := newRig(t, func(c *api.Config) { c.Quit = func() { close(quit) } })
	r.signIn(t)
	w := r.do(t, req{method: "POST", path: "/api/quit", origin: api.HomeOrigin, csrf: r.csrf})
	if w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	<-quit
}
