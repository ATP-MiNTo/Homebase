package supervisor

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
	"github.com/ATP-MiNTo/HomeBase/server/internal/registry"
)

type issuer struct {
	mu      sync.Mutex
	issued  []string
	revoked []string
}

func (i *issuer) Issue(app string) string {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.issued = append(i.issued, app)
	return "token-" + app
}

func (i *issuer) Revoke(app string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.revoked = append(i.revoked, app)
}

func (i *issuer) lists() (issued, revoked []string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return append([]string{}, i.issued...), append([]string{}, i.revoked...)
}

// observer calls back into the manager from its methods, which would deadlock if the manager
// called it while holding its lock.
type observer struct {
	m      *Manager
	mu     sync.Mutex
	events []string
}

func (o *observer) AppRunning(id string) {
	o.m.List()
	o.m.Route(id)
	o.record("running " + id)
}

func (o *observer) AppStopped(id string) {
	o.m.List()
	o.record("stopped " + id)
}

func (o *observer) record(e string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, e)
}

func (o *observer) got() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string{}, o.events...)
}

func notifications() *manifest.Notifications {
	return &manifest.Notifications{Accepts: []string{"alert"}, Webhook: "/homebase/notify", From: []string{"other"}}
}

func TestHubTokenObserverAndReceivers(t *testing.T) {
	tokens := &issuer{}
	r := newRig(t, func(c *Config) { c.Tokens = tokens })
	obs := &observer{m: r.m}
	r.m.SetObserver(obs)
	record := filepath.Join(t.TempDir(), "rec")
	r.addWith(t, "web", 0, notifications(), "--hub-record", record)
	r.add(t, "plain", 0)
	ctx := context.Background()

	// Before the start: listed as a receiver, not running; an app without notifications is not.
	rc := r.m.Receivers()
	if len(rc) != 1 || rc[0].ID != "web" || rc[0].Running() || rc[0].Webhook != "/homebase/notify" || rc[0].Name != "App web" {
		t.Fatalf("receivers %+v", rc)
	}
	if _, ok := r.m.Receiver("plain"); ok {
		t.Fatal("app without notifications is a receiver")
	}
	if _, ok := r.m.Receiver("ghost"); ok {
		t.Fatal("unknown app is a receiver")
	}
	if v := r.app("web"); v.Notifications == nil || v.Notifications.Webhook != "/homebase/notify" || v.Notifications.From[0] != "other" {
		t.Fatalf("view %+v", v.Notifications)
	}
	if r.app("plain").Notifications != nil {
		t.Fatal("view has notifications for a plain app")
	}

	if err := r.m.Start(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Running)
	if issued, _ := tokens.lists(); len(issued) != 1 || issued[0] != "web" {
		t.Fatalf("issued %v", issued)
	}
	logs, _ := r.m.Logs(ctx, "web")
	if !contains(logs, "HOMEBASE_HUB_URL=http://127.0.0.1:4300/hub/v1") || !contains(logs, "hub token set") {
		t.Fatalf("env not passed: %v", logs)
	}
	p, ok := r.m.Receiver("web")
	if !ok || !p.Running() || p.Port != r.m.Route("web").Port {
		t.Fatalf("receiver %+v", p)
	}
	eventually(t, func() bool { return len(obs.got()) == 1 })
	if got := obs.got(); got[0] != "running web" {
		t.Fatalf("events %v", got)
	}

	if err := r.m.Stop(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Stopped)
	if _, revoked := tokens.lists(); len(revoked) != 1 || revoked[0] != "web" {
		t.Fatalf("revoked %v", revoked)
	}
	eventually(t, func() bool { return len(obs.got()) == 2 })
	if got := obs.got(); got[1] != "stopped web" {
		t.Fatalf("events %v", got)
	}
	if p, _ := r.m.Receiver("web"); p.Running() {
		t.Fatal("stopped app still has a port")
	}
}

// The test app verifies the hub's signature with the token it got in its environment and records
// the body, so it can stand in for a receiver in end-to-end tests.
func TestTestAppRecordsSignedHubMessages(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Tokens = &issuer{} })
	record := filepath.Join(t.TempDir(), "rec")
	r.addWith(t, "web", 0, notifications(), "--hub-record", record, "--hub-webhook", "/homebase/notify")
	if err := r.m.Start(context.Background(), "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Running)
	p, _ := r.m.Receiver("web")
	post := func(sig string) int {
		body := []byte(`{"title":"hi"}`)
		req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+itoa(p.Port)+"/homebase/notify", bytes.NewReader(body))
		req.Header.Set("X-HomeBase-Timestamp", "1700000000")
		if sig == "" {
			sig = hubrules.Signature("token-web", "1700000000", body)
		}
		req.Header.Set("X-HomeBase-Signature", sig)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("sha256=00"); code != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", code)
	}
	if code := post(""); code != http.StatusNoContent {
		t.Fatalf("good signature: %d", code)
	}
	if b, err := os.ReadFile(record); err != nil || string(b) != "{\"title\":\"hi\"}\n" {
		t.Fatalf("recorded %q %v", b, err)
	}
}

func TestHubTokenRevokedWhenStartCannotRun(t *testing.T) {
	tokens := &issuer{}
	r := newRig(t, func(c *Config) { c.Tokens = tokens })
	r.addWith(t, "web", 0, nil, "--exit", "3")
	if err := r.m.Start(context.Background(), "web"); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "web", gen.Failed)
	issued, revoked := tokens.lists()
	if len(issued) == 0 || len(revoked) < len(issued) {
		t.Fatalf("issued %v, revoked %v", issued, revoked)
	}
}

func TestNotificationsChangeNeedsApproval(t *testing.T) {
	r := newRig(t)
	r.addWith(t, "web", 0, notifications())
	r.m.mu.Lock()
	before := r.m.fingerprint(r.m.apps["web"])
	r.m.mu.Unlock()
	if r.app("web").State != gen.Stopped {
		t.Fatalf("state %s", r.app("web").State)
	}
	// The same app now lets everyone notify it: that is a new approval.
	e := r.m.apps["web"].entry
	changed := *e.Manifest
	changed.Notifications = &manifest.Notifications{Accepts: []string{"alert"}, Webhook: "/homebase/notify", From: []string{"*"}}
	e.Manifest = &changed
	r.m.Change(e, true)
	if got := r.app("web"); got.State != gen.NeedsApproval || got.Fingerprint == nil || *got.Fingerprint == before {
		t.Fatalf("%+v", got)
	}
	if rc := r.m.Receivers(); len(rc) != 0 {
		t.Fatalf("an unapproved app receives: %+v", rc)
	}
	// An app that loses its block keeps the fingerprint of one that never had it.
	plain := *e.Manifest
	plain.Notifications = nil
	e.Manifest = &plain
	r.m.Change(e, true)
	r.m.mu.Lock()
	none := r.m.fingerprint(r.m.apps["web"])
	r.m.mu.Unlock()
	if none == before || none == "" {
		t.Fatal("fingerprint")
	}
}

func TestReceiversSkipDuplicateIDs(t *testing.T) {
	r := newRig(t)
	r.addWith(t, "one", 0, notifications())
	// A second folder claims the same id.
	dup := registry.Entry{Folder: "two", HasManifest: true, Manifest: r.m.apps["one"].entry.Manifest}
	r.m.Change(dup, true)
	if rc := r.m.Receivers(); len(rc) != 0 {
		t.Fatalf("duplicate id receives: %+v", rc)
	}
	if _, ok := r.m.Receiver("one"); ok {
		t.Fatal("duplicate id is a receiver")
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		sleep10()
	}
	t.Fatal("timed out")
}

// setOpen gives app id an open path in its manifest, as homebase.json would.
func (r *rig) setOpen(id, open string) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	r.m.apps[id].entry.Manifest.Open = open
}

func TestOpener(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Tokens = &issuer{} })
	r.add(t, "dash", 0, "--open-path", "/homebase/open")
	r.add(t, "plain", 0)
	r.add(t, "slow", 0, "--delay", "2s")
	r.setOpen("dash", "/homebase/open")
	r.setOpen("slow", "/homebase/open")
	ctx := context.Background()

	// The view says which apps have an open path; the route carries it for the page's open route.
	if !*r.app("dash").OpensWithSignIn || *r.app("plain").OpensWithSignIn {
		t.Fatal("view: opensWithSignIn")
	}
	if rt := r.m.Route("dash"); !rt.HasOpen || rt.Address != "http://dash.localhost:4300" || r.m.Route("plain").HasOpen {
		t.Fatalf("route %+v", rt)
	}

	// Not running: nothing to call.
	if _, _, ok := r.m.Opener("dash"); ok {
		t.Fatal("stopped app has an opener")
	}
	if _, _, ok := r.m.Opener("ghost"); ok {
		t.Fatal("unknown app has an opener")
	}

	// Started but not ready.
	if err := r.m.Start(ctx, "slow"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := r.m.Opener("slow"); ok {
		t.Fatalf("app in state %s has an opener", r.app("slow").State)
	}

	// Running with and without an open path.
	for _, id := range []string{"dash", "plain"} {
		if err := r.m.Start(ctx, id); err != nil {
			t.Fatal(err)
		}
		r.wait(t, id, gen.Running)
	}
	port, open, ok := r.m.Opener("dash")
	if !ok || open != "/homebase/open" || port != r.m.Route("dash").Port || port == 0 {
		t.Fatalf("opener %d %q %v", port, open, ok)
	}
	if _, _, ok := r.m.Opener("plain"); ok {
		t.Fatal("app without an open path has an opener")
	}

	// The test app takes the signed call.
	body := []byte("{}")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	call := func(sig string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+itoa(port)+open, bytes.NewReader(body))
		req.Header.Set("X-HomeBase-Timestamp", ts)
		req.Header.Set("X-HomeBase-Signature", sig)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := call("sha256=00"); code != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", code)
	}
	if code, got := call(hubrules.Signature("token-dash", ts, body)); code != http.StatusOK || got != `{"path":"/signed-in#t=abc"}` {
		t.Fatalf("good signature: %d %s", code, got)
	}
	ts = strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	if code, _ := call(hubrules.Signature("token-dash", ts, body)); code != http.StatusUnauthorized {
		t.Fatalf("stale timestamp: %d", code)
	}

	// The approval ends: no call.
	if err := r.m.ForgetApproval(ctx, "dash"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := r.m.Opener("dash"); ok {
		t.Fatal("an app that is no longer approved has an opener")
	}
}
