package hub_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/hub"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

const signInPath = "/auth/launch#t=secret-one-time"

// openApp is an app's open endpoint: it verifies the signature and answers with answer.
type openApp struct {
	srv    *httptest.Server
	mu     sync.Mutex
	token  string
	status int
	answer string
	delay  time.Duration
	calls  int
	// seen is the last request that passed the signature check.
	headers http.Header
	body    string
	ts      string
}

func newOpenApp(t *testing.T, token string) *openApp {
	t.Helper()
	a := &openApp{token: token, status: http.StatusOK, answer: `{"path":"` + signInPath + `"}`}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls++
		ts := r.Header.Get("X-HomeBase-Timestamp")
		if r.Method != http.MethodPost || r.URL.Path != "/homebase/open" ||
			!hubrules.VerifySignature(a.token, ts, body, r.Header.Get("X-HomeBase-Signature")) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		a.headers, a.body, a.ts = r.Header.Clone(), string(body), ts
		if a.delay > 0 {
			time.Sleep(a.delay)
		}
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.answer)
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *openApp) port() int {
	u, _ := url.Parse(a.srv.URL)
	p, _ := strconv.Atoi(u.Port())
	return p
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// openRig is a hub whose log is kept, with one app "dash" that has a token and an open endpoint.
type openRig struct {
	*rig
	svc *hub.Service
	app *openApp
	log *lockedBuffer
}

func newOpenRig(t *testing.T) *openRig {
	t.Helper()
	r := newRig(t)
	token := r.tokens.Issue("dash")
	app := newOpenApp(t, token)
	r.apps.mu.Lock()
	r.apps.openers["dash"] = opener{port: app.port(), open: "/homebase/open"}
	r.apps.mu.Unlock()
	buf := &lockedBuffer{}
	svc := hub.New(hub.Config{Store: r.db, Apps: r.apps, Tokens: r.tokens, Log: slog.New(slog.NewTextHandler(buf, nil)),
		Clock: r.clock.Now, Rand: &testutil.Rand{}, Timeout: 300 * time.Millisecond})
	t.Cleanup(svc.Close)
	return &openRig{rig: r, svc: svc, app: app, log: buf}
}

func TestOpenPath(t *testing.T) {
	r := newOpenRig(t)
	got, err := r.svc.OpenPath(context.Background(), "dash")
	if err != nil || got != signInPath {
		t.Fatalf("%q %v", got, err)
	}
	h := r.app.headers
	if r.app.body != "{}" || h.Get("Content-Type") != "application/json" ||
		r.app.ts != strconv.FormatInt(r.clock.Now().Unix(), 10) {
		t.Fatalf("request: body %q ts %q headers %v", r.app.body, r.app.ts, h)
	}
	if r.log.String() != "" {
		t.Fatalf("a success logged %q", r.log.String())
	}
}

func TestOpenPathFailures(t *testing.T) {
	long := `{"path":"/` + strings.Repeat("a", 2048) + `"}`
	cases := []struct {
		name   string
		status int
		answer string
		reason string
	}{
		{"not 200", http.StatusNoContent, `{"path":"/x"}`, "HTTP 204"},
		{"server error", http.StatusInternalServerError, `{"path":"/x"}`, "HTTP 500"},
		{"bad json", 200, `not json`, "not valid JSON"},
		{"no path", 200, `{}`, "no valid path"},
		{"path not a string", 200, `{"path":5}`, "not valid JSON"},
		{"oversize", 200, `{"path":"/` + strings.Repeat("a", 4096) + `"}`, "too large"},
		{"double slash", 200, `{"path":"//evil.example/x#t=secret"}`, "no valid path"},
		{"absolute url", 200, `{"path":"https://evil.example/x#t=secret"}`, "no valid path"},
		{"no leading slash", 200, `{"path":"x#t=secret"}`, "no valid path"},
		{"control", 200, `{"path":"/x\u0000#t=secret"}`, "no valid path"},
		{"newline", 200, `{"path":"/x\nSet-Cookie: a=b#t=secret"}`, "no valid path"},
		{"space", 200, `{"path":"/x #t=secret"}`, "no valid path"},
		{"backslash", 200, `{"path":"/\\evil#t=secret"}`, "no valid path"},
		{"too long", 200, long, "no valid path"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newOpenRig(t)
			r.app.status, r.app.answer = c.status, c.answer
			got, err := r.svc.OpenPath(context.Background(), "dash")
			var oe *hub.OpenError
			if got != "" || !errors.As(err, &oe) || !strings.Contains(oe.Reason, c.reason) {
				t.Fatalf("%q %v", got, err)
			}
			logged := r.log.String()
			if !strings.Contains(logged, "app=dash") || !strings.Contains(logged, "level=WARN") ||
				strings.Contains(logged, "secret") || strings.Contains(logged, "evil") || strings.Contains(logged, "/x") {
				t.Fatalf("log: %s", logged)
			}
		})
	}
}

func TestOpenPathLogsNothingSecret(t *testing.T) {
	r := newOpenRig(t)
	token := r.app.token
	r.app.status, r.app.answer = 200, `{"path":"//secret-one-time"}`
	_, _ = r.svc.OpenPath(context.Background(), "dash")
	r.app.token = "another" // a bad signature too
	_, _ = r.svc.OpenPath(context.Background(), "dash")
	if logged := r.log.String(); strings.Contains(logged, token) || strings.Contains(logged, "secret-one-time") ||
		strings.Count(logged, "level=WARN") != 2 {
		t.Fatalf("log: %s", logged)
	}
}

func TestOpenPathNotAvailable(t *testing.T) {
	r := newOpenRig(t)
	r.apps.mu.Lock()
	r.apps.openers["gone"] = opener{port: r.app.port(), open: "/homebase/open"} // running, but no token
	delete(r.apps.openers, "dash")                                              // not running or no open path
	r.apps.mu.Unlock()
	for _, id := range []string{"dash", "gone", "unknown"} {
		if got, err := r.svc.OpenPath(context.Background(), id); got != "" || err == nil {
			t.Errorf("%s: %q %v", id, got, err)
		}
	}
	if r.app.calls != 0 {
		t.Fatalf("the app was called %d times", r.app.calls)
	}
	if !strings.Contains(r.log.String(), "no hub token") {
		t.Fatalf("log: %s", r.log.String())
	}
}

func TestOpenPathBadSignature(t *testing.T) {
	r := newOpenRig(t)
	r.app.token = "another"
	if _, err := r.svc.OpenPath(context.Background(), "dash"); err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("%v", err)
	}
}

func TestOpenPathTimeoutAndRedirect(t *testing.T) {
	r := newOpenRig(t)
	r.app.delay = time.Second
	start := time.Now()
	_, err := r.svc.OpenPath(context.Background(), "dash")
	if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(start) > 900*time.Millisecond {
		t.Fatalf("%v after %s", err, time.Since(start))
	}

	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/x")
		w.WriteHeader(http.StatusFound)
	}))
	defer redirected.Close()
	u, _ := url.Parse(redirected.URL)
	port, _ := strconv.Atoi(u.Port())
	r.apps.mu.Lock()
	r.apps.openers["dash"] = opener{port: port, open: "/homebase/open"}
	r.apps.mu.Unlock()
	if _, err := r.svc.OpenPath(context.Background(), "dash"); err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("redirect: %v", err)
	}
}

func TestOpenPathStopsWithRequest(t *testing.T) {
	r := newOpenRig(t)
	r.app.delay = time.Second
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.svc.OpenPath(ctx, "dash"); err == nil {
		t.Fatal("expected an error")
	}
}
