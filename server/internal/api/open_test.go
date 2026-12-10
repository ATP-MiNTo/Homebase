package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api"
	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/supervisor"
)

type fakeOpen struct {
	routes map[string]supervisor.Route
	path   string
	err    error
	calls  []string
}

func (f *fakeOpen) Route(id string) supervisor.Route { return f.routes[id] }

func (f *fakeOpen) OpenPath(_ context.Context, id string) (string, error) {
	f.calls = append(f.calls, id)
	return f.path, f.err
}

func newOpenFake() *fakeOpen {
	return &fakeOpen{path: "/auth/launch#t=one-time", routes: map[string]supervisor.Route{
		"dash":     {Known: true, Name: "Dash", State: gen.Running, Port: 4317, Direct: true, Address: "http://127.0.0.1:4317", HasOpen: true},
		"proxied":  {Known: true, Name: "Proxied", State: gen.Running, Port: 5000, Address: "http://proxied.localhost:4300", HasOpen: true},
		"plain":    {Known: true, Name: "Plain", State: gen.Running, Port: 4318, Direct: true, Address: "http://127.0.0.1:4318"},
		"building": {Known: true, Name: "Builder", State: gen.Building, Address: "http://127.0.0.1:4319", HasOpen: true},
		"updating": {Known: true, Name: "Updater", State: gen.Updating, Address: "http://127.0.0.1:4320", HasOpen: true},
		"stopped":  {Known: true, Name: "Stopped", State: gen.Stopped, Address: "http://127.0.0.1:4321", HasOpen: true},
	}}
}

func TestOpenRoute(t *testing.T) {
	f := newOpenFake()
	r := newRig(t, func(c *api.Config) { c.Open = f })
	r.signIn(t)

	redirects := map[string]string{
		"dash":    "http://127.0.0.1:4317/auth/launch#t=one-time",
		"proxied": "http://proxied.localhost:4300/auth/launch#t=one-time",
		"plain":   "http://127.0.0.1:4318",
		"stopped": "http://127.0.0.1:4321",
	}
	for id, want := range redirects {
		w := r.do(t, req{path: "/api/apps/" + id + "/open"})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != want || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
			t.Errorf("%s: %d %v %q", id, w.Code, w.Header(), w.Body)
		}
	}
	// Only a running app with an open path is called.
	if len(f.calls) != 2 || f.calls[0] == "plain" || f.calls[1] == "plain" {
		t.Errorf("open calls %v", f.calls)
	}

	for _, id := range []string{"building", "updating"} {
		w := r.do(t, req{path: "/api/apps/" + id + "/open"})
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<meta http-equiv="refresh" content="1">`) ||
			!strings.Contains(w.Body.String(), "Starting") || w.Header().Get("Location") != "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v %s", id, w.Code, w.Header(), w.Body)
		}
	}
	if len(f.calls) != 2 {
		t.Errorf("a starting app was called: %v", f.calls)
	}

	if w := r.do(t, req{path: "/api/apps/ghost/open"}); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "unknown_app") {
		t.Errorf("unknown: %d %s", w.Code, w.Body)
	}
}

func TestOpenRouteFailureGoesToThePlainAddress(t *testing.T) {
	f := newOpenFake()
	f.err = errors.New("HTTP 500")
	r := newRig(t, func(c *api.Config) { c.Open = f })
	r.signIn(t)
	w := r.do(t, req{path: "/api/apps/dash/open"})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "http://127.0.0.1:4317" || strings.Contains(w.Body.String(), "one-time") {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
}

func TestOpenRouteChecks(t *testing.T) {
	f := newOpenFake()
	r := newRig(t, func(c *api.Config) { c.Open = f })
	r.signIn(t)
	cases := []struct {
		name string
		q    req
		code int
	}{
		{"no session", req{path: "/api/apps/dash/open", noCookie: true}, http.StatusUnauthorized},
		{"cross site", req{path: "/api/apps/dash/open", site: "cross-site"}, http.StatusForbidden},
		{"same site", req{path: "/api/apps/dash/open", site: "same-site"}, http.StatusForbidden},
		{"typed address", req{path: "/api/apps/dash/open", site: "none"}, http.StatusForbidden},
		{"loopback host", req{host: "127.0.0.1:4300", path: "/api/apps/dash/open"}, http.StatusMisdirectedRequest},
		{"post", req{method: http.MethodPost, path: "/api/apps/dash/open", origin: api.HomeOrigin, csrf: r.csrf}, http.StatusNotFound},
	}
	for _, c := range cases {
		if w := r.do(t, c.q); w.Code != c.code || w.Header().Get("Location") != "" {
			t.Errorf("%s: %d %v %s", c.name, w.Code, w.Header(), w.Body)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("refused requests called the app: %v", f.calls)
	}
}

func TestOpenRouteWithoutServiceIs501(t *testing.T) {
	r := newRig(t)
	r.signIn(t)
	if w := r.do(t, req{path: "/api/apps/dash/open"}); w.Code != http.StatusNotImplemented {
		t.Fatalf("%d", w.Code)
	}
}
