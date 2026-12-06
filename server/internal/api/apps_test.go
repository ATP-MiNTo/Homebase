package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api"
	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/settings"
	"github.com/ATP-MiNTo/HomeBase/server/internal/supervisor"
)

type fakeApps struct {
	version  int64
	approved []string
	err      error
	lists    int
}

func (f *fakeApps) List() gen.AppList {
	f.lists++
	return gen.AppList{Version: f.version, AppsDir: "/apps", Apps: []gen.App{{Folder: "one", State: gen.Stopped}}}
}
func (f *fakeApps) Version() int64 { return f.version }
func (f *fakeApps) Approve(_ context.Context, id, fp string) error {
	f.approved = append(f.approved, id+"="+fp)
	return f.err
}
func (f *fakeApps) ForgetApproval(context.Context, string) error { return f.err }
func (f *fakeApps) Reveal(context.Context, string) error         { return f.err }

type fakeSettings struct{ dir string }

func (f *fakeSettings) Get(context.Context) (gen.Settings, error) {
	return gen.Settings{AppsDir: f.dir}, nil
}
func (f *fakeSettings) Put(_ context.Context, in gen.Settings) (gen.Settings, error) {
	if in.AppsDir == "bad" {
		return gen.Settings{}, &settings.InvalidError{Field: "appsDir", Reason: "use a full path"}
	}
	f.dir = in.AppsDir
	return in, nil
}

func TestAppsListETag(t *testing.T) {
	apps := &fakeApps{version: 4}
	r := newRig(t, func(c *api.Config) { c.Apps = apps })
	r.signIn(t)
	w := r.do(t, req{path: "/api/apps"})
	if w.Code != 200 || w.Header().Get("ETag") != `"v4"` || !strings.Contains(w.Body.String(), `"folder":"one"`) {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	hr, _ := http.NewRequest(http.MethodGet, "http://homebase.localhost:4300/api/apps", nil)
	hr.Host = "homebase.localhost:4300"
	hr.Header.Set("Sec-Fetch-Site", "same-origin")
	hr.Header.Set("Cookie", r.cookie)
	hr.Header.Set("If-None-Match", `W/"v4"`)
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, hr)
	if rec.Code != http.StatusNotModified || apps.lists != 1 {
		t.Fatalf("conditional: %d, lists %d", rec.Code, apps.lists)
	}
}

func TestApproveForgetRevealAndErrors(t *testing.T) {
	apps := &fakeApps{version: 1}
	r := newRig(t, func(c *api.Config) { c.Apps = apps })
	r.signIn(t)
	post := func(path, body string) (int, string) {
		w := r.do(t, req{method: http.MethodPost, path: path, body: body, origin: api.HomeOrigin, csrf: r.csrf})
		return w.Code, w.Body.String()
	}
	if code, body := post("/api/apps/one/approve", `{"fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`); code != 204 || apps.approved[0] != "one=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("approve %d %s", code, body)
	}
	if code, _ := post("/api/apps/one/approve", `{}`); code != 400 {
		t.Fatalf("missing fingerprint %d", code)
	}
	for err, want := range map[error]string{
		supervisor.ErrFingerprint: "fingerprint_changed", supervisor.ErrUnknownApp: "unknown_app",
		supervisor.ErrDuplicateID: "duplicate_id", supervisor.ErrBusy: "busy",
	} {
		apps.err = err
		if code, body := post("/api/apps/one/approve", `{"fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`); code < 400 || !strings.Contains(body, want) {
			t.Errorf("%v: %d %s", err, code, body)
		}
	}
	apps.err = nil
	w := r.do(t, req{method: http.MethodDelete, path: "/api/apps/one/approval", origin: api.HomeOrigin, csrf: r.csrf})
	if w.Code != 204 {
		t.Fatalf("forget %d %s", w.Code, w.Body)
	}
	if code, _ := post("/api/apps/one/reveal", ""); code != 204 {
		t.Fatalf("reveal %d", code)
	}
	apps.err = errors.New("no file manager")
	if code, body := post("/api/apps/one/reveal", ""); code != 500 || !strings.Contains(body, "reveal_failed") {
		t.Fatalf("reveal failure %d %s", code, body)
	}
}

func TestSettings(t *testing.T) {
	s := &fakeSettings{dir: "/apps"}
	r := newRig(t, func(c *api.Config) { c.Settings = s })
	r.signIn(t)
	if w := r.do(t, req{path: "/api/settings"}); w.Code != 200 || !strings.Contains(w.Body.String(), `"appsDir":"/apps"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w := r.do(t, req{method: http.MethodPut, path: "/api/settings", body: `{"appsDir":"/new"}`, origin: api.HomeOrigin, csrf: r.csrf})
	if w.Code != 200 || s.dir != "/new" {
		t.Fatalf("put %d %s", w.Code, w.Body)
	}
	w = r.do(t, req{method: http.MethodPut, path: "/api/settings", body: `{"appsDir":"bad"}`, origin: api.HomeOrigin, csrf: r.csrf})
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"appsDir"`) || !strings.Contains(w.Body.String(), "invalid_setting") {
		t.Fatalf("bad %d %s", w.Code, w.Body)
	}
}

func TestAppsEndpointsWithoutServiceAre501(t *testing.T) {
	r := newRig(t)
	r.signIn(t)
	for _, p := range []string{"/api/apps", "/api/settings"} {
		if w := r.do(t, req{path: p}); w.Code != http.StatusNotImplemented {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
