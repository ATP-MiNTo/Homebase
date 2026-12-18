package hubrules

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidType(t *testing.T) {
	for in, want := range map[string]bool{
		"alert": true, "task.done": true, "a-b.c1": true, "": false, "Task": false, ".a": false,
		"a..b": false, "a.": false, "a b": false, strings.Repeat("a", 64): true, strings.Repeat("a", 65): false,
	} {
		if got := ValidType(in); got != want {
			t.Errorf("ValidType(%q) = %v", in, got)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := Message{To: "illusion", Type: "task.done", Title: "Build finished"}
	with := func(f func(*Message)) Message { m := ok; f(&m); return m }
	cases := []struct {
		name  string
		m     Message
		field string
	}{
		{"valid", ok, ""},
		{"valid full", Message{To: "*", Type: "alert", Priority: "high", Title: "é", Body: "a\nb\tc", Data: json.RawMessage(`{"k":[1]}`)}, ""},
		{"to empty", with(func(m *Message) { m.To = "" }), "to"},
		{"to upper", with(func(m *Message) { m.To = "App" }), "to"},
		{"type bad", with(func(m *Message) { m.Type = "Bad Type" }), "type"},
		{"priority bad", with(func(m *Message) { m.Priority = "urgent" }), "priority"},
		{"title empty", with(func(m *Message) { m.Title = "" }), "title"},
		{"title long", with(func(m *Message) { m.Title = strings.Repeat("é", 201) }), "title"},
		{"title 200", with(func(m *Message) { m.Title = strings.Repeat("é", 200) }), ""},
		{"title control", with(func(m *Message) { m.Title = "a\nb" }), "title"},
		{"title invalid utf8", with(func(m *Message) { m.Title = "a\xffb" }), "title"},
		{"body long", with(func(m *Message) { m.Body = strings.Repeat("a", 4001) }), "body"},
		{"body control", with(func(m *Message) { m.Body = "a\x00b" }), "body"},
		{"body invalid utf8", with(func(m *Message) { m.Body = "\xff" }), "body"},
		{"data array", with(func(m *Message) { m.Data = json.RawMessage(`[1]`) }), "data"},
		{"data null", with(func(m *Message) { m.Data = json.RawMessage(`null`) }), "data"},
		{"data string", with(func(m *Message) { m.Data = json.RawMessage(`"x"`) }), "data"},
		{"data big", with(func(m *Message) { m.Data = json.RawMessage(`{"k":"` + strings.Repeat("a", MaxDataBytes) + `"}`) }), "data"},
	}
	for _, c := range cases {
		err := Validate(c.m)
		switch {
		case c.field == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.field != "" && (err == nil || err.Field != c.field):
			t.Errorf("%s: got %v, want field %s", c.name, err, c.field)
		case err != nil && (!errors.Is(err, ErrInvalidMessage) || err.Error() == ""):
			t.Errorf("%s: Is/Error", c.name)
		}
	}
}

func TestNewEnvelope(t *testing.T) {
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("x", 3600))
	e := NewEnvelope(Message{Type: "alert", Title: "T", Data: json.RawMessage(`{"a":1}`)}, "id1", "a", "b", at)
	b, _ := json.Marshal(e)
	want := `{"version":1,"id":"id1","from":"a","to":"b","type":"alert","priority":"normal","title":"T","data":{"a":1},"createdAt":"2026-12-08T09:00:00Z"}`
	if string(b) != want {
		t.Fatalf("%s", b)
	}
	e = NewEnvelope(Message{Type: "alert", Title: "T", Priority: "high", Body: "x"}, "id1", "a", "b", at)
	if e.Priority != "high" || e.Body != "x" {
		t.Fatalf("%+v", e)
	}
}

func peers() []Peer {
	return []Peer{
		{ID: "illusion", Accepts: []string{"task.done", "alert"}, From: []string{"prdashboards"}, Port: 5000},
		{ID: "open", Accepts: []string{"alert"}, From: []string{"*"}},
		{ID: "prdashboards", Accepts: []string{"alert"}, From: []string{"*"}},
		{ID: "closed", Accepts: []string{"alert"}, From: []string{"nobody"}},
	}
}

func ids(ps []Peer) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return strings.Join(out, ",")
}

func TestResolve(t *testing.T) {
	cases := []struct {
		name, sender, to, typ string
		want                  string
		err                   error
	}{
		{"direct", "prdashboards", "illusion", "task.done", "illusion", nil},
		{"direct wildcard", "x", "open", "alert", "open", nil},
		{"self", "open", "open", "alert", "", ErrSameApp},
		{"unknown", "x", "ghost", "alert", "", ErrUnknownTo},
		{"not allowed", "x", "illusion", "alert", "", ErrNotAllowed},
		{"not accepted", "prdashboards", "illusion", "other", "", ErrNotAccepted},
		{"broadcast skips the sender and closed apps", "open", "*", "alert", "prdashboards", nil},
		{"broadcast sorted", "prdashboards", "*", "alert", "illusion,open", nil},
		{"broadcast none", "other", "*", "task.done", "", ErrNoReceivers},
	}
	for _, c := range cases {
		got, err := Resolve(peers(), c.sender, c.to, c.typ)
		if !errors.Is(err, c.err) || ids(got) != c.want {
			t.Errorf("%s: got %q, %v; want %q, %v", c.name, ids(got), err, c.want, c.err)
		}
	}
}

func TestVisibleAndEligible(t *testing.T) {
	p := peers()[0]
	if !Visible(p, "prdashboards") || Visible(p, "other") || Visible(p, "illusion") {
		t.Fatal("Visible")
	}
	if !p.Running() || peers()[1].Running() {
		t.Fatal("Running")
	}
	if !Eligible(p, "prdashboards", "alert") || Eligible(p, "prdashboards", "nope") || Eligible(p, "other", "alert") {
		t.Fatal("Eligible")
	}
}

func TestRetryDelay(t *testing.T) {
	var got []time.Duration
	for a := 1; ; a++ {
		d, more := RetryDelay(a)
		if !more {
			if a != 4 {
				t.Fatalf("stopped at %d", a)
			}
			break
		}
		got = append(got, d)
	}
	if len(got) != 3 || got[0] != time.Second || got[1] != 4*time.Second || got[2] != 15*time.Second {
		t.Fatalf("%v", got)
	}
	if _, more := RetryDelay(0); more {
		t.Fatal("attempt 0")
	}
}

func TestSignature(t *testing.T) {
	body := []byte(`{"a":1}`)
	sig := Signature("tok", "1700000000", body)
	if !strings.HasPrefix(sig, "sha256=") || len(sig) != 7+64 {
		t.Fatal(sig)
	}
	if !VerifySignature("tok", "1700000000", body, sig) {
		t.Fatal("valid signature refused")
	}
	for _, bad := range []struct {
		tok, ts string
		body    []byte
		sig     string
	}{
		{"other", "1700000000", body, sig}, {"tok", "1700000001", body, sig}, {"tok", "1700000000", []byte("x"), sig},
		{"tok", "1700000000", body, ""}, {"tok", "1700000000", body, strings.TrimPrefix(sig, "sha256=")},
	} {
		if VerifySignature(bad.tok, bad.ts, bad.body, bad.sig) {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestValidOpenPath(t *testing.T) {
	for in, want := range map[string]bool{
		"/": true, "/auth/launch#t=abc": true, "/a?b=c#d": true, "/" + strings.Repeat("a", 2047): true,
		"/" + strings.Repeat("a", 2048): false, "": false, "a": false, "//evil": false, "//": false,
		"https://x": false, "/a b": false, "/a\tb": false, "/a\nb": false, "/a\x00b": false, "/a\x7fb": false,
		"/a\u0085b": false, "/a\\b": false, "/a\u00a0b": false, "/é": true,
	} {
		if got := ValidOpenPath(in); got != want {
			t.Errorf("ValidOpenPath(%q) = %v", in, got)
		}
	}
}

func TestUpdateTooSoonError(t *testing.T) {
	for wait, want := range map[time.Duration]string{
		90*time.Second + time.Millisecond: "an update was installed for this app a few minutes ago; try again in 1m30s",
		time.Second:                       "an update was installed for this app a few minutes ago; try again in 1s",
	} {
		if got := (&UpdateTooSoonError{Wait: wait}).Error(); got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	}
}
