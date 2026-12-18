package hub_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hub"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

type opener struct {
	port int
	open string
}

type fakeApps struct {
	mu      sync.Mutex
	peers   map[string]hubrules.Peer
	openers map[string]opener
}

func (f *fakeApps) Opener(id string) (int, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.openers[id]
	return o.port, o.open, ok
}

func (f *fakeApps) Receivers() []hubrules.Peer {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []hubrules.Peer
	for _, p := range f.peers {
		out = append(out, p)
	}
	return out
}

func (f *fakeApps) Receiver(id string) (hubrules.Peer, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.peers[id]
	return p, ok
}

func (f *fakeApps) set(p hubrules.Peer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.peers[p.ID] = p
}

type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) Publish(event string, _ any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
	return nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// webhook is an app's endpoint: it checks the signature like a real receiver and records bodies.
type webhook struct {
	srv    *httptest.Server
	token  string
	mu     sync.Mutex
	status int // answer; 204 when zero
	// failFirst answers 503 to this many calls, then 204.
	failFirst int
	bodies    []string
	calls     int
	badSig    int
}

func newWebhook(t *testing.T, token string) *webhook {
	t.Helper()
	w := &webhook{token: token}
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.calls++
		ts := r.Header.Get("X-HomeBase-Timestamp")
		if r.Method != http.MethodPost || r.URL.Path != "/homebase/notify" || r.Header.Get("Content-Type") != "application/json" ||
			!hubrules.VerifySignature(w.token, ts, body, r.Header.Get("X-HomeBase-Signature")) || r.Header.Get("X-HomeBase-Message-Id") == "" {
			w.badSig++
			rw.WriteHeader(http.StatusUnauthorized)
			return
		}
		if w.calls <= w.failFirst {
			rw.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if w.status != 0 && w.status/100 != 2 {
			rw.WriteHeader(w.status)
			return
		}
		w.bodies = append(w.bodies, string(body))
		rw.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(w.srv.Close)
	return w
}

func (w *webhook) port() int {
	u, _ := url.Parse(w.srv.URL)
	p, _ := strconv.Atoi(u.Port())
	return p
}

func (w *webhook) setStatus(s int) {
	w.mu.Lock()
	w.status = s
	w.mu.Unlock()
}

func (w *webhook) got() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.bodies)
}

func (w *webhook) callCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

// addedCall is one call of the notices tracker.
type addedCall struct {
	at time.Time
	n  int
}

type fakeNotices struct {
	mu    sync.Mutex
	calls []addedCall
}

func (f *fakeNotices) Added(at time.Time, n int) {
	f.mu.Lock()
	f.calls = append(f.calls, addedCall{at, n})
	f.mu.Unlock()
}

// fakeUpdater records the requests and answers err.
type fakeUpdater struct {
	mu   sync.Mutex
	err  error
	reqs []string
}

func (f *fakeUpdater) RequestSelfUpdate(id, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, id+" "+version)
	return f.err
}

func (f *fakeUpdater) set(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *fakeUpdater) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reqs)
}

type rig struct {
	updater *fakeUpdater
	notices *fakeNotices
	svc     *hub.Service
	tokens  *hub.Tokens
	apps    *fakeApps
	db      *store.Store
	events  *recorder
	h       http.Handler
	clock   *testutil.Clock

	mu     sync.Mutex
	sleeps []time.Duration
	// onSleep runs in place of waiting, to change the world between two tries.
	onSleep func()
}

func (r *rig) delays() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sleeps)
}

func newRig(t *testing.T) *rig {
	t.Helper()
	clock := testutil.NewClock()
	db, err := store.Open(filepath.Join(t.TempDir(), "data.db"), clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := &rig{updater: &fakeUpdater{}, notices: &fakeNotices{}, db: db, clock: clock, tokens: hub.NewTokens(&testutil.Rand{}), events: &recorder{},
		apps: &fakeApps{peers: map[string]hubrules.Peer{}, openers: map[string]opener{}}}
	r.svc = hub.New(hub.Config{Store: db, Apps: r.apps, Updater: r.updater, Tokens: r.tokens, Publisher: r.events, Notices: r.notices, Log: discard, Clock: clock.Now,
		Rand: &testutil.Rand{}, Timeout: 2 * time.Second,
		Sleep: func(ctx context.Context, d time.Duration) bool {
			r.mu.Lock()
			r.sleeps = append(r.sleeps, d)
			onSleep := r.onSleep
			r.mu.Unlock()
			if onSleep != nil {
				onSleep()
			}
			return ctx.Err() == nil
		}})
	t.Cleanup(r.svc.Close)
	r.h, err = r.svc.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type call struct {
	method, path, body, token string
	host                      string
	header                    map[string]string
}

func (r *rig) do(t *testing.T, c call) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if c.body != "" {
		body = strings.NewReader(c.body)
	}
	if c.method == "" {
		c.method = http.MethodGet
	}
	req := httptest.NewRequest(c.method, "http://x"+c.path, body)
	req.Host = c.host
	if req.Host == "" {
		req.Host = hub.Host
	}
	if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func (r *rig) send(t *testing.T, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	return r.do(t, call{method: http.MethodPost, path: "/hub/v1/messages", body: body, token: token})
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *rig) status(t *testing.T, id string) store.Notification {
	t.Helper()
	list, err := r.db.ListNotifications(context.Background(), 5000)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range list {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("message %s not stored", id)
	return store.Notification{}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v in %s", err, w.Body)
	}
	return v
}

type accepted struct {
	ID         string `json:"id"`
	Deliveries []struct {
		To, ID, Status string
	} `json:"deliveries"`
}

func peer(id string, port int, from ...string) hubrules.Peer {
	return hubrules.Peer{ID: id, Name: "App " + id, Accepts: []string{"task.done", "alert"}, Webhook: "/homebase/notify", From: from, Port: port}
}

func TestTokens(t *testing.T) {
	tk := hub.NewTokens(&testutil.Rand{})
	a, b := tk.Issue("a"), tk.Issue("b")
	if a == "" || a == b || len(a) != 43 {
		t.Fatalf("tokens %q %q", a, b)
	}
	if app, ok := tk.Lookup(a); !ok || app != "a" {
		t.Fatal("lookup a")
	}
	if _, ok := tk.Lookup(a + "x"); ok {
		t.Fatal("accepted a wrong token")
	}
	if _, ok := tk.Lookup(""); ok {
		t.Fatal("accepted an empty token")
	}
	a2 := tk.Issue("a")
	if _, ok := tk.Lookup(a); ok {
		t.Fatal("old token still valid after a new one")
	}
	if app, ok := tk.Lookup(a2); !ok || app != "a" {
		t.Fatal("lookup a2")
	}
	tk.Revoke("a")
	tk.Revoke("a")
	if _, ok := tk.Lookup(a2); ok {
		t.Fatal("revoked token valid")
	}
	if _, ok := tk.Lookup(b); !ok {
		t.Fatal("revoke touched another app")
	}
	broken := hub.NewTokens(strings.NewReader(""))
	if broken.Issue("x") != "" {
		t.Fatal("token without randomness")
	}
}

func TestAuthAndBrowserGuards(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("sender")
	cases := []struct {
		name string
		c    call
		want int
		code string
	}{
		{"no token", call{path: "/hub/v1/receivers"}, 401, "unauthenticated"},
		{"bad token", call{path: "/hub/v1/receivers", token: "nope"}, 401, "unauthenticated"},
		{"basic scheme", call{path: "/hub/v1/receivers", header: map[string]string{"Authorization": "Basic " + tok}}, 401, "unauthenticated"},
		{"bearer without token", call{path: "/hub/v1/receivers", header: map[string]string{"Authorization": "Bearer "}}, 401, "unauthenticated"},
		{"origin", call{path: "/hub/v1/receivers", token: tok, header: map[string]string{"Origin": "http://evil.example"}}, 403, "bad_origin"},
		{"origin before token", call{path: "/hub/v1/receivers", header: map[string]string{"Origin": "http://evil.example"}}, 403, "bad_origin"},
		{"sec-fetch-site", call{path: "/hub/v1/receivers", token: tok, header: map[string]string{"Sec-Fetch-Site": "same-site"}}, 403, "cross_site"},
		{"wrong host", call{path: "/hub/v1/receivers", token: tok, host: "homebase.localhost:4300"}, 421, "misdirected_host"},
		{"ok", call{path: "/hub/v1/receivers", token: tok, header: map[string]string{"Authorization": "bearer " + tok}}, 200, ""},
		{"unknown path", call{path: "/hub/v1/nothing", token: tok}, 404, "not_found"},
		{"get with body", call{path: "/hub/v1/receivers", token: tok, body: "{}"}, 400, "invalid_request"},
	}
	for _, c := range cases {
		w := r.do(t, c.c)
		if w.Code != c.want || (c.code != "" && !strings.Contains(w.Body.String(), `"code":"`+c.code+`"`)) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
		if c.want == 401 && w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s: no WWW-Authenticate", c.name)
		}
	}
	// A revoked token stops working at once.
	r.tokens.Revoke("sender")
	if w := r.do(t, call{path: "/hub/v1/receivers", token: tok}); w.Code != 401 {
		t.Fatalf("revoked token: %d", w.Code)
	}
}

func TestSchemaAndBodyLimits(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("sender")
	r.apps.set(peer("b", 0, "*"))
	bad := map[string]string{
		"not json":         `{`,
		"missing title":    `{"to":"b","type":"alert"}`,
		"extra field":      `{"to":"b","type":"alert","title":"t","from":"x"}`,
		"bad type":         `{"to":"b","type":"Alert","title":"t"}`,
		"bad to":           `{"to":"B!","type":"alert","title":"t"}`,
		"bad priority":     `{"to":"b","type":"alert","title":"t","priority":"urgent"}`,
		"data not object":  `{"to":"b","type":"alert","title":"t","data":[1]}`,
		"long title":       `{"to":"b","type":"alert","title":"` + strings.Repeat("a", 201) + `"}`,
		"long body":        `{"to":"b","type":"alert","title":"t","body":"` + strings.Repeat("a", 4001) + `"}`,
		"body over 64 KiB": `{"to":"b","type":"alert","title":"t","body":"` + strings.Repeat("a", 70<<10) + `"}`,
	}
	for name, body := range bad {
		w := r.send(t, tok, body)
		if w.Code != 400 && w.Code != 413 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	w := r.do(t, call{method: http.MethodPost, path: "/hub/v1/messages", body: `{}`, token: tok, header: map[string]string{"Content-Type": "text/plain"}})
	if w.Code != 415 {
		t.Errorf("content type: %d", w.Code)
	}
	// A title with a control character passes the schema and fails the rules.
	w = r.send(t, tok, `{"to":"b","type":"alert","title":"a\nb"}`)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "hub_invalid_message") || !strings.Contains(w.Body.String(), `"field":"title"`) {
		t.Errorf("control char: %d %s", w.Code, w.Body)
	}
	// data above 16 KiB passes the 64 KiB body limit and fails the rules.
	w = r.send(t, tok, `{"to":"b","type":"alert","title":"t","data":{"k":"`+strings.Repeat("a", 17<<10)+`"}}`)
	if w.Code != 422 || !strings.Contains(w.Body.String(), `"field":"data"`) {
		t.Errorf("big data: %d %s", w.Code, w.Body)
	}
}

func TestRateLimitPerApp(t *testing.T) {
	r := newRig(t)
	a, b := r.tokens.Issue("a"), r.tokens.Issue("b")
	limited := 0
	for range 40 {
		if w := r.do(t, call{path: "/hub/v1/receivers", token: a}); w.Code == 429 {
			limited++
			if w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "rate_limited") {
				t.Fatalf("429 without Retry-After or code: %v %s", w.Header(), w.Body)
			}
		}
	}
	if limited != 10 {
		t.Fatalf("limited %d of 40, want 10 (burst 30)", limited)
	}
	if w := r.do(t, call{path: "/hub/v1/receivers", token: b}); w.Code != 200 {
		t.Fatalf("another app is limited too: %d", w.Code)
	}
	r.clock.Advance(time.Second)
	if w := r.do(t, call{path: "/hub/v1/receivers", token: a}); w.Code != 200 {
		t.Fatalf("bucket did not refill: %d", w.Code)
	}
}

func TestReceiversFiltering(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("sender")
	r.apps.set(peer("zeta", 5000, "*"))
	r.apps.set(peer("alpha", 0, "sender", "other"))
	r.apps.set(peer("closed", 5001, "other"))
	r.apps.set(peer("sender", 5002, "*"))
	only := peer("onlyalert", 0, "*")
	only.Accepts = []string{"alert"}
	r.apps.set(only)

	type list struct {
		Receivers []struct {
			ID      string
			Name    string
			Accepts []string
			Running bool
		}
	}
	got := decode[list](t, r.do(t, call{path: "/hub/v1/receivers", token: tok}))
	var ids []string
	for _, x := range got.Receivers {
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids, []string{"alpha", "onlyalert", "zeta"}) {
		t.Fatalf("receivers %v", ids)
	}
	if got.Receivers[0].Running || !got.Receivers[2].Running || got.Receivers[2].Name != "App zeta" {
		t.Fatalf("%+v", got.Receivers)
	}
	got = decode[list](t, r.do(t, call{path: "/hub/v1/receivers?type=task.done", token: tok}))
	if len(got.Receivers) != 2 || got.Receivers[0].ID != "alpha" || got.Receivers[1].ID != "zeta" {
		t.Fatalf("filtered %+v", got)
	}
	if w := r.do(t, call{path: "/hub/v1/receivers?type=Bad", token: tok}); w.Code != 400 {
		t.Fatalf("bad type filter: %d", w.Code)
	}
	if got := decode[list](t, r.do(t, call{path: "/hub/v1/receivers?type=none", token: tok})); len(got.Receivers) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestSendDeliversWithSignature(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	token := r.tokens.Issue("illusion")
	hook := newWebhook(t, token)
	r.apps.set(peer("illusion", hook.port(), "sender"))

	w := r.send(t, sender, `{"to":"illusion","type":"task.done","title":"Build finished","body":"ok","priority":"high","data":{"n":12345678901234567890}}`)
	if w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	acc := decode[accepted](t, w)
	if len(acc.Deliveries) != 1 || acc.Deliveries[0].To != "illusion" || acc.Deliveries[0].Status != "delivering" || acc.Deliveries[0].ID != acc.ID || len(acc.ID) != 32 {
		t.Fatalf("%+v", acc)
	}
	eventually(t, "delivery", func() bool { return r.status(t, acc.ID).Status == "delivered" })
	n := r.status(t, acc.ID)
	if n.Attempts != 1 || n.LastError != "" || n.DeliveredAt.IsZero() || n.From != "sender" || n.To != "illusion" || n.Title != "Build finished" {
		t.Fatalf("%+v", n)
	}
	bodies := hook.got()
	if len(bodies) != 1 || hook.badSig != 0 {
		t.Fatalf("webhook got %v, bad signatures %d", bodies, hook.badSig)
	}
	var env map[string]any
	_ = json.Unmarshal([]byte(bodies[0]), &env)
	if env["from"] != "sender" || env["to"] != "illusion" || env["id"] != acc.ID || env["version"] != float64(1) || env["priority"] != "high" ||
		env["createdAt"] != "2026-11-24T09:00:00Z" || !strings.Contains(bodies[0], `"data":{"n":12345678901234567890}`) {
		t.Fatalf("%s", bodies[0])
	}
	if r.events.count() < 2 {
		t.Fatalf("events %v", r.events.events)
	}
	for _, e := range r.events.events {
		if e != events.Notification {
			t.Fatalf("event %s", e)
		}
	}
}

func TestSenderIsNeverTakenFromTheBody(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("sender")
	r.apps.set(peer("b", 0, "*"))
	if w := r.send(t, tok, `{"to":"b","type":"alert","title":"t","from":"admin"}`); w.Code != 400 {
		t.Fatalf("from in body: %d", w.Code)
	}
	acc := decode[accepted](t, r.send(t, tok, `{"to":"b","type":"alert","title":"t"}`))
	queued, err := r.db.QueuedFor(context.Background(), "b", 10)
	if err != nil || len(queued) != 1 || queued[0].ID != acc.ID || queued[0].From != "sender" ||
		!strings.Contains(string(queued[0].Envelope), `"from":"sender"`) {
		t.Fatalf("%+v %v", queued, err)
	}
}

func TestSendRules(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("sender")
	r.apps.set(peer("open", 0, "*"))
	r.apps.set(peer("closed", 0, "other"))
	r.apps.set(peer("sender", 0, "*"))
	cases := []struct {
		name, body string
		status     int
		code       string
	}{
		{"same app", `{"to":"sender","type":"alert","title":"t"}`, 422, "hub_same_app"},
		{"unknown", `{"to":"ghost","type":"alert","title":"t"}`, 404, "hub_unknown_receiver"},
		{"not allowed", `{"to":"closed","type":"alert","title":"t"}`, 403, "hub_sender_not_allowed"},
		{"type not accepted", `{"to":"open","type":"other","title":"t"}`, 422, "hub_type_not_accepted"},
		{"broadcast to nobody", `{"to":"*","type":"other","title":"t"}`, 422, "hub_no_receivers"},
		{"ok", `{"to":"open","type":"alert","title":"t"}`, 202, ""},
	}
	for _, c := range cases {
		w := r.send(t, tok, c.body)
		if w.Code != c.status || (c.code != "" && !strings.Contains(w.Body.String(), `"code":"`+c.code+`"`)) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	list, _ := r.db.ListNotifications(context.Background(), 100)
	if len(list) != 1 {
		t.Fatalf("a refused message was stored: %d rows", len(list))
	}
}

func TestBroadcastStoresAllInOneAndDelivers(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	hooks := map[string]*webhook{}
	for _, id := range []string{"a", "b"} {
		tok := r.tokens.Issue(id)
		hooks[id] = newWebhook(t, tok)
		r.apps.set(peer(id, hooks[id].port(), "*"))
	}
	r.apps.set(peer("stopped", 0, "*"))
	r.apps.set(peer("closed", 5999, "other"))

	acc := decode[accepted](t, r.send(t, sender, `{"to":"*","type":"alert","title":"all"}`))
	if len(acc.Deliveries) != 3 || acc.ID != acc.Deliveries[0].ID {
		t.Fatalf("%+v", acc)
	}
	want := map[string]string{"a": "delivering", "b": "delivering", "stopped": "queued"}
	ids := map[string]bool{}
	for _, d := range acc.Deliveries {
		if want[d.To] != d.Status {
			t.Errorf("%s: %s", d.To, d.Status)
		}
		ids[d.ID] = true
	}
	if len(ids) != 3 {
		t.Fatal("receivers share a message id")
	}
	for id, h := range hooks {
		eventually(t, id+" webhook", func() bool { return len(h.got()) == 1 })
		var env struct{ To string }
		_ = json.Unmarshal([]byte(h.got()[0]), &env)
		if env.To != id {
			t.Errorf("%s got a message to %s", id, env.To)
		}
	}
	// The stopped receiver's copy waits in its inbox.
	stoppedTok := r.tokens.Issue("stopped")
	type inbox struct {
		Messages []struct{ ID, To, Title string }
	}
	in := decode[inbox](t, r.do(t, call{path: "/hub/v1/inbox", token: stoppedTok}))
	if len(in.Messages) != 1 || in.Messages[0].To != "stopped" || in.Messages[0].Title != "all" {
		t.Fatalf("%+v", in)
	}
}

func TestRetriesThenInboxThenAck(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	recvTok := r.tokens.Issue("illusion")
	hook := newWebhook(t, recvTok)
	hook.setStatus(500)
	r.apps.set(peer("illusion", hook.port(), "sender"))

	acc := decode[accepted](t, r.send(t, sender, `{"to":"illusion","type":"alert","title":"t"}`))
	eventually(t, "four tries", func() bool { return r.status(t, acc.ID).Attempts == 4 })
	eventually(t, "three waits", func() bool { return len(r.delays()) == 3 })
	if d := r.delays(); !slices.Equal(d, []time.Duration{time.Second, 4 * time.Second, 15 * time.Second}) {
		t.Fatalf("delays %v", d)
	}
	n := r.status(t, acc.ID)
	if n.Status != "queued" || n.LastError != "HTTP 500" || hook.callCount() != 4 {
		t.Fatalf("%+v calls %d", n, hook.callCount())
	}
	// The row stays in the inbox, and acknowledging it is for its receiver only.
	type inbox struct{ Messages []struct{ ID string } }
	in := decode[inbox](t, r.do(t, call{path: "/hub/v1/inbox?limit=10", token: recvTok}))
	if len(in.Messages) != 1 || in.Messages[0].ID != acc.ID {
		t.Fatalf("%+v", in)
	}
	if other := decode[inbox](t, r.do(t, call{path: "/hub/v1/inbox", token: sender})); len(other.Messages) != 0 {
		t.Fatalf("sender sees the receiver's inbox: %+v", other)
	}
	ack := func(tok, body string) []string {
		w := r.do(t, call{method: http.MethodPost, path: "/hub/v1/inbox/ack", body: body, token: tok})
		if w.Code != 200 {
			t.Fatalf("ack: %d %s", w.Code, w.Body)
		}
		return decode[struct{ Acknowledged []string }](t, w).Acknowledged
	}
	if got := ack(sender, `{"ids":["`+acc.ID+`"]}`); len(got) != 0 {
		t.Fatalf("a foreign ack changed %v", got)
	}
	if got := ack(recvTok, `{"ids":["`+acc.ID+`","unknown"]}`); !slices.Equal(got, []string{acc.ID}) {
		t.Fatalf("ack %v", got)
	}
	if got := ack(recvTok, `{"ids":["`+acc.ID+`"]}`); len(got) != 0 {
		t.Fatalf("second ack %v", got)
	}
	if n := r.status(t, acc.ID); n.Status != "delivered" {
		t.Fatalf("%+v", n)
	}
	if in := decode[inbox](t, r.do(t, call{path: "/hub/v1/inbox", token: recvTok})); len(in.Messages) != 0 {
		t.Fatalf("%+v", in)
	}
	for _, bad := range []string{`{"ids":[]}`, `{"ids":[""]}`, `{}`, `{"ids":["a"],"x":1}`} {
		if w := r.do(t, call{method: http.MethodPost, path: "/hub/v1/inbox/ack", body: bad, token: recvTok}); w.Code != 400 {
			t.Errorf("ack %s: %d", bad, w.Code)
		}
	}
	if w := r.do(t, call{path: "/hub/v1/inbox?limit=201", token: recvTok}); w.Code != 400 {
		t.Errorf("limit 201: %d", w.Code)
	}
}

func TestRetrySucceedsAfterFailures(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	hook := newWebhook(t, r.tokens.Issue("b"))
	hook.failFirst = 2
	r.apps.set(peer("b", hook.port(), "*"))
	acc := decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"t"}`))
	eventually(t, "delivery", func() bool { return r.status(t, acc.ID).Status == "delivered" })
	n := r.status(t, acc.ID)
	if n.Attempts != 3 || n.LastError != "HTTP 503" || hook.callCount() != 3 || len(hook.got()) != 1 {
		t.Fatalf("%+v calls %d", n, hook.callCount())
	}
	if d := r.delays(); !slices.Equal(d, []time.Duration{time.Second, 4 * time.Second}) {
		t.Fatalf("delays %v", d)
	}
}

func TestUnreachableReceiverKeepsMessagesQueued(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	r.tokens.Issue("b")
	closed := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(closed.URL)
	port, _ := strconv.Atoi(u.Port())
	closed.Close()
	r.apps.set(peer("b", port, "*"))
	first := decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"1"}`))
	second := decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"2"}`))
	eventually(t, "tries", func() bool { return r.status(t, first.ID).Attempts == 4 })
	n := r.status(t, first.ID)
	if n.Status != "queued" || n.LastError != "could not connect" {
		t.Fatalf("%+v", n)
	}
	// The message behind it is left alone instead of spending four tries of its own.
	time.Sleep(50 * time.Millisecond)
	if m := r.status(t, second.ID); m.Status != "queued" || m.Attempts > 4 {
		t.Fatalf("%+v", m)
	}
}

func TestRetryResolvesTheReceiverAgain(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	hook := newWebhook(t, r.tokens.Issue("b"))
	closed := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(closed.URL)
	dead, _ := strconv.Atoi(u.Port())
	closed.Close()
	r.apps.set(peer("b", dead, "*"))
	// The receiver restarts on another port while the first try waits to be repeated.
	r.mu.Lock()
	r.onSleep = func() { r.apps.set(peer("b", hook.port(), "*")) }
	r.mu.Unlock()
	acc := decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"t"}`))
	eventually(t, "delivery", func() bool { return r.status(t, acc.ID).Status == "delivered" })
	if n := r.status(t, acc.ID); n.Attempts != 2 || len(hook.got()) != 1 {
		t.Fatalf("%+v", n)
	}
}

func TestOrderedDeliveryAndFlushOnRunning(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	hook := newWebhook(t, r.tokens.Issue("b"))
	// Not running yet: every message is queued.
	r.apps.set(peer("b", 0, "*"))
	var ids []string
	for i := range 5 {
		acc := decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"m`+strconv.Itoa(i)+`"}`))
		if acc.Deliveries[0].Status != "queued" {
			t.Fatalf("%+v", acc)
		}
		ids = append(ids, acc.ID)
		r.clock.Advance(time.Millisecond)
	}
	if hook.callCount() != 0 {
		t.Fatal("delivered to an app that is not running")
	}
	// It starts: the queued messages are loaded once and pushed in order.
	r.apps.set(peer("b", hook.port(), "*"))
	r.svc.AppRunning("b")
	eventually(t, "flush", func() bool { return len(hook.got()) == 5 })
	for i, body := range hook.got() {
		if !strings.Contains(body, `"title":"m`+strconv.Itoa(i)+`"`) {
			t.Fatalf("out of order: %v", hook.got())
		}
	}
	eventually(t, "statuses", func() bool { return r.status(t, ids[4]).Status == "delivered" })
	// A second running event does not send anything twice.
	r.svc.AppRunning("b")
	time.Sleep(50 * time.Millisecond)
	if len(hook.got()) != 5 {
		t.Fatalf("redelivered: %d", len(hook.got()))
	}
}

func TestStoppedReceiverIsNotCalled(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	hook := newWebhook(t, r.tokens.Issue("b"))
	r.apps.set(peer("b", hook.port(), "*"))
	acc := decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"1"}`))
	eventually(t, "delivery", func() bool { return r.status(t, acc.ID).Status == "delivered" })
	r.tokens.Revoke("b")
	r.svc.AppStopped("b")
	r.apps.set(peer("b", 0, "*"))
	acc = decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"2"}`))
	if acc.Deliveries[0].Status != "queued" {
		t.Fatalf("%+v", acc)
	}
	time.Sleep(50 * time.Millisecond)
	if len(hook.got()) != 1 || r.status(t, acc.ID).Status != "queued" {
		t.Fatal("a stopped app was called")
	}
}

func TestInboxFullAndBroadcast(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	r.apps.set(peer("full", 0, "*"))
	r.apps.set(peer("room", 0, "*"))
	batch := make([]store.NewNotification, hubrules.MaxQueuedPerReceiver)
	for i := range batch {
		batch[i] = store.NewNotification{ID: "fill" + strconv.Itoa(i), From: "x", To: "full", Type: "alert", Priority: "normal", Envelope: []byte(`{"title":"x"}`)}
	}
	if _, err := r.db.InsertNotifications(context.Background(), batch, hubrules.MaxQueuedPerReceiver); err != nil {
		t.Fatal(err)
	}
	w := r.send(t, sender, `{"to":"full","type":"alert","title":"t"}`)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "hub_inbox_full") {
		t.Fatalf("direct: %d %s", w.Code, w.Body)
	}
	acc := decode[accepted](t, r.send(t, sender, `{"to":"*","type":"alert","title":"t"}`))
	got := map[string]string{}
	for _, d := range acc.Deliveries {
		got[d.To] = d.Status
	}
	if got["full"] != "inbox_full" || got["room"] != "queued" || len(got) != 2 || acc.ID == "" {
		t.Fatalf("%+v", acc)
	}
	for _, d := range acc.Deliveries {
		if d.To == "full" && d.ID != "" {
			t.Fatal("a refused delivery has an id")
		}
	}
}

func TestCloseDoesNotWaitForRetries(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	hook := newWebhook(t, r.tokens.Issue("b"))
	hook.setStatus(500)
	r.apps.set(peer("b", hook.port(), "*"))
	acc := decode[accepted](t, r.send(t, sender, `{"to":"b","type":"alert","title":"t"}`))
	eventually(t, "first failure", func() bool { return r.status(t, acc.ID).Attempts >= 1 })
	done := make(chan struct{})
	go func() { r.svc.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs")
	}
	// After Close nothing is accepted by a worker; the message stays queued.
	if n := r.status(t, acc.ID); n.Status != "queued" {
		t.Fatalf("%+v", n)
	}
}

func TestSendTellsNoticesAfterTheInsert(t *testing.T) {
	r := newRig(t)
	sender := r.tokens.Issue("sender")
	r.apps.set(peer("a", 0, "*"))
	r.apps.set(peer("b", 0, "*"))
	if w := r.send(t, sender, `{"to":"*","type":"alert","title":"t"}`); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := r.notices.calls; len(got) != 1 || got[0].n != 2 || !got[0].at.Equal(r.clock.Now()) {
		t.Fatalf("%+v", got)
	}
	// A refused message is not stored and is not counted.
	r.send(t, sender, `{"to":"nobody","type":"alert","title":"t"}`)
	r.send(t, sender, `{"to":"a","type":"alert"}`)
	if len(r.notices.calls) != 1 {
		t.Fatalf("%+v", r.notices.calls)
	}
}

func (r *rig) update(t *testing.T, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	return r.do(t, call{method: http.MethodPost, path: "/hub/v1/self/update", body: body, token: token})
}

func TestSelfUpdateAccepted(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("illusion")
	w := r.update(t, tok, `{"version":"1.2.3"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// The app is the token's, never one from the request.
	if got := r.updater.got(); len(got) != 1 || got[0] != "illusion 1.2.3" {
		t.Fatalf("requests: %v", got)
	}
}

func TestSelfUpdateProblems(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("illusion")
	for _, c := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not a desktop run", hubrules.ErrNotDesktopRun, 409, "hub_not_desktop_run"},
		{"not approved", hubrules.ErrUpdateNotApproved, 403, "hub_update_not_approved"},
		{"not ready", hubrules.ErrRunNotReady, 409, "hub_run_not_ready"},
		{"in progress", hubrules.ErrUpdateInProgress, 409, "hub_update_in_progress"},
		{"too soon", &hubrules.UpdateTooSoonError{Wait: 90*time.Second + time.Millisecond}, 429, "hub_update_too_soon"},
		{"wrapped", errors.Join(errors.New("x"), hubrules.ErrRunNotReady), 409, "hub_run_not_ready"},
	} {
		r.updater.set(c.err)
		w := r.update(t, tok, `{"version":"1"}`)
		if w.Code != c.status || !strings.Contains(w.Body.String(), `"code":"`+c.code+`"`) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
		if retry := w.Header().Get("Retry-After"); (c.status == 429) != (retry != "") || (retry != "" && retry != "91") {
			t.Errorf("%s: Retry-After %q", c.name, retry)
		}
	}
}

func TestSelfUpdateGuards(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("illusion")
	ok := `{"version":"1.0"}`
	for _, c := range []struct {
		name string
		c    call
		want int
	}{
		{"no token", call{method: http.MethodPost, path: "/hub/v1/self/update", body: ok}, 401},
		{"origin", call{method: http.MethodPost, path: "/hub/v1/self/update", body: ok, token: tok, header: map[string]string{"Origin": "http://evil.example"}}, 403},
		{"sec-fetch-site", call{method: http.MethodPost, path: "/hub/v1/self/update", body: ok, token: tok, header: map[string]string{"Sec-Fetch-Site": "same-site"}}, 403},
		{"wrong host", call{method: http.MethodPost, path: "/hub/v1/self/update", body: ok, token: tok, host: "homebase.localhost:4300"}, 421},
		{"wrong content type", call{method: http.MethodPost, path: "/hub/v1/self/update", body: ok, token: tok, header: map[string]string{"Content-Type": "text/plain"}}, 415},
	} {
		if w := r.do(t, c.c); w.Code != c.want {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	if got := r.updater.got(); len(got) != 0 {
		t.Fatalf("a refused request reached the updater: %v", got)
	}
}

func TestSelfUpdateSchema(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("illusion")
	for name, body := range map[string]string{
		"not json":      `{`,
		"empty":         `{}`,
		"no digits":     `{"version":"latest"}`,
		"leading v":     `{"version":"v1.2"}`,
		"trailing dot":  `{"version":"1."}`,
		"suffix":        `{"version":"1.2.3-beta"}`,
		"path":          `{"version":"../1"}`,
		"too long":      `{"version":"` + strings.Repeat("1", 33) + `"}`,
		"number":        `{"version":1}`,
		"extra field":   `{"version":"1","path":"C:\\x.exe"}`,
		"program given": `{"version":"1","args":["--x"]}`,
	} {
		if w := r.update(t, tok, body); w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := r.update(t, tok, `{"version":"`+strings.Repeat("1", 32)+`"}`); w.Code != 202 {
		t.Errorf("32 characters: %d %s", w.Code, w.Body)
	}
	// Over 1 KiB is refused with 413 before the schema looks at it, while a route with a 64 KiB
	// limit still takes it.
	big := `{"version":"1","x":"` + strings.Repeat("a", 2<<10) + `"}`
	if w := r.update(t, tok, big); w.Code != 413 {
		t.Errorf("2 KiB body: %d %s", w.Code, w.Body)
	}
	if got := r.updater.got(); len(got) != 1 {
		t.Fatalf("refused requests reached the updater: %v", got)
	}
}

func TestSelfUpdateRateLimited(t *testing.T) {
	r := newRig(t)
	tok := r.tokens.Issue("illusion")
	limited := false
	for range 200 {
		if r.update(t, tok, `{"version":"1"}`).Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("the hub rate limit does not apply to self/update")
	}
}
