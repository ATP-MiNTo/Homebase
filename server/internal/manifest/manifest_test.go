package manifest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const valid = `{
  "protocol": 1,
  "id": "illusion",
  "name": "Project Illusion",
  "branch": "main",
  "start": {"unix": ["sh", "scripts/start.sh"], "windows": ["cmd", "/c", "scripts\\start.cmd"]},
  "health": "/health",
  "open": "/homebase/open",
  "requires": {"pnpm": ">=10", "node": ">=22.12"},
  "port": 4317,
  "notifications": {"accepts": ["task.done", "alert"], "webhook": "/homebase/notify", "from": ["prdashboards"]}
}`

func TestParseValid(t *testing.T) {
	m, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "illusion" || m.Name != "Project Illusion" || m.Branch != "main" || m.Health != "/health" || m.Open != "/homebase/open" || m.Port != 4317 {
		t.Fatalf("%+v", m)
	}
	if got := m.Start.For("windows"); len(got) != 3 || got[2] != `scripts\start.cmd` {
		t.Fatalf("windows: %v", got)
	}
	if got := m.Start.For("linux"); len(got) != 2 {
		t.Fatalf("unix: %v", got)
	}
	want := &Notifications{Accepts: []string{"task.done", "alert"}, Webhook: "/homebase/notify", From: []string{"prdashboards"}}
	if n := m.Notifications; n == nil || !slices.Equal(n.Accepts, want.Accepts) || n.Webhook != want.Webhook || !slices.Equal(n.From, want.From) {
		t.Fatalf("notifications: %+v", n)
	}
	if len(m.Requires) != 2 || m.Requires[0].Tool != "node" || m.Requires[0].Version != (Version{22, 12, 0}) || m.Requires[1].Tool != "pnpm" {
		t.Fatalf("requires: %+v", m.Requires)
	}
}

func TestParseDefaults(t *testing.T) {
	m, err := Parse([]byte(`{"protocol":1,"id":"a","name":"A","branch":"main","start":{"unix":["x"],"windows":["x"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Health != "/" || m.Open != "" || m.Port != 0 || m.Requires != nil || m.Notifications != nil {
		t.Fatalf("%+v", m)
	}
}

func TestParseNotificationsAny(t *testing.T) {
	m, err := Parse([]byte(`{"protocol":1,"id":"a","name":"A","branch":"main","start":{"unix":["x"],"windows":["x"]},
		"notifications":{"accepts":["alert"],"webhook":"/n","from":["*"]}}`))
	if err != nil || m.Notifications == nil || m.Notifications.From[0] != "*" {
		t.Fatalf("%+v %v", m.Notifications, err)
	}
	m, err = Parse([]byte(`{"protocol":1,"id":"a","name":"A","branch":"main","start":{"unix":["x"],"windows":["x"]},"notifications":null}`))
	if err != nil || m.Notifications != nil {
		t.Fatalf("null: %+v %v", m.Notifications, err)
	}
}

func TestParseErrors(t *testing.T) {
	base := func(repl ...string) string {
		s := `{"protocol":1,"id":"app","name":"App","branch":"main","start":{"unix":["sh"],"windows":["cmd"]}}`
		for i := 0; i+1 < len(repl); i += 2 {
			s = strings.Replace(s, repl[i], repl[i+1], 1)
		}
		return s
	}
	// notif replaces one key of a valid notifications block.
	notif := func(repl string) string {
		parts := map[string]string{"accepts": `"accepts":["a"]`, "webhook": `"webhook":"/n"`, "from": `"from":["*"]`}
		key, _, _ := strings.Cut(strings.TrimPrefix(repl, `"`), `"`)
		parts[key] = repl
		return base(`"start"`, `"notifications":{`+parts["accepts"]+`,`+parts["webhook"]+`,`+parts["from"]+`},"start"`)
	}
	manyTypes := func(n int) string {
		var out []string
		for i := range n {
			out = append(out, fmt.Sprintf(`"t%d"`, i))
		}
		return strings.Join(out, ",")
	}
	manyIDs := manyTypes
	cases := []struct {
		name, in, field, code string
	}{
		{"too large", `{"x":"` + strings.Repeat("a", MaxSize) + `"}`, "", CodeTooLarge},
		{"syntax", `{`, "", CodeSyntax},
		{"not object", `[]`, "", CodeType},
		{"trailing", base() + ` {}`, "", CodeTrailingValue},
		{"unknown", base(`"protocol":1`, `"protocol":1,"extra":true`), "extra", CodeUnknownField},
		{"no protocol", base(`"protocol":1,`, ``), "protocol", CodeMissing},
		{"protocol 2", base(`"protocol":1`, `"protocol":2`), "protocol", CodeProtocol},
		{"protocol string", base(`"protocol":1`, `"protocol":"1"`), "protocol", CodeProtocol},
		{"no id", base(`"id":"app",`, ``), "id", CodeMissing},
		{"id upper", base(`"app"`, `"App"`), "id", CodeID},
		{"id dash end", base(`"app"`, `"app-"`), "id", CodeID},
		{"id long", base(`"app"`, `"`+strings.Repeat("a", 33)+`"`), "id", CodeID},
		{"id reserved", base(`"app"`, `"homebase"`), "id", CodeID},
		{"id number", base(`"app"`, `5`), "id", CodeType},
		{"no name", base(`"name":"App",`, ``), "name", CodeMissing},
		{"name empty", base(`"App"`, `""`), "name", CodeName},
		{"name control", base(`"App"`, `"A\u0007"`), "name", CodeName},
		{"name long", base(`"App"`, `"`+strings.Repeat("é", 61)+`"`), "name", CodeName},
		{"no branch", base(`"branch":"main",`, ``), "branch", CodeMissing},
		{"branch bad", base(`"main"`, `"a..b"`), "branch", CodeBranch},
		{"no start", base(`,"start":{"unix":["sh"],"windows":["cmd"]}`, ``), "start", CodeMissing},
		{"no unix", base(`"unix":["sh"],`, ``), "start.unix", CodeMissing},
		{"no windows", base(`,"windows":["cmd"]`, ``), "start.windows", CodeMissing},
		{"unix empty", base(`["sh"]`, `[]`), "start.unix", CodeStart},
		{"windows empty arg", base(`["cmd"]`, `["cmd",""]`), "start.windows[1]", CodeStart},
		{"nul arg", base(`["sh"]`, `["s\u0000h"]`), "start.unix[0]", CodeStart},
		{"newline arg", base(`["sh"]`, `["a\nb"]`), "start.unix[0]", CodeStart},
		{"c1 control arg", base(`["sh"]`, `["a\u0085b"]`), "start.unix[0]", CodeStart},
		{"bidi arg", base(`["sh"]`, `["a\u202eb"]`), "start.unix[0]", CodeStart},
		{"zero width arg", base(`["sh"]`, `["a\u200bb"]`), "start.unix[0]", CodeStart},
		{"branch bidi", base(`"main"`, `"ma\u202ein"`), "branch", CodeBranch},
		{"branch zero width", base(`"main"`, `"ma\u200bin"`), "branch", CodeBranch},
		{"too many args", base(`["sh"]`, `[`+strings.Repeat(`"a",`, 32)+`"a"]`), "start.unix", CodeStart},
		{"health relative", base(`"start"`, `"health":"x","start"`), "health", CodeHealth},
		{"health double", base(`"start"`, `"health":"//evil","start"`), "health", CodeHealth},
		{"health long", base(`"start"`, `"health":"/`+strings.Repeat("a", 256)+`","start"`), "health", CodeHealth},
		{"open relative", base(`"start"`, `"open":"x","start"`), "open", CodeOpen},
		{"open double", base(`"start"`, `"open":"//evil","start"`), "open", CodeOpen},
		{"open long", base(`"start"`, `"open":"/`+strings.Repeat("a", 256)+`","start"`), "open", CodeOpen},
		{"open space", base(`"start"`, `"open":"/a b","start"`), "open", CodeOpen},
		{"open hash", base(`"start"`, `"open":"/a#b","start"`), "open", CodeOpen},
		{"open empty", base(`"start"`, `"open":"","start"`), "open", CodeOpen},
		{"open number", base(`"start"`, `"open":5,"start"`), "open", CodeType},
		{"requires bad", base(`"start"`, `"requires":{"node":"22"},"start"`), "requires.node", CodeRequires},
		{"requires parts", base(`"start"`, `"requires":{"node":">=1.2.3.4"},"start"`), "requires.node", CodeRequires},
		{"requires unknown", base(`"start"`, `"requires":{"python":">=3"},"start"`), "requires.python", CodeRequires},
		{"port low", base(`"start"`, `"port":80,"start"`), "port", CodePort},
		{"port homebase", base(`"start"`, `"port":4300,"start"`), "port", CodePort},
		{"port float", base(`"start"`, `"port":4317.5,"start"`), "port", CodePort},
		{"notifications type", base(`"start"`, `"notifications":[],"start"`), "notifications", CodeType},
		{"notifications unknown", base(`"start"`, `"notifications":{"x":1},"start"`), "x", CodeUnknownField},
		{"notifications no accepts", base(`"start"`, `"notifications":{"webhook":"/n","from":["*"]},"start"`), "notifications.accepts", CodeMissing},
		{"notifications accepts empty", notif(`"accepts":[]`), "notifications.accepts", CodeNotifications},
		{"notifications accepts 33", notif(`"accepts":[` + manyTypes(33) + `]`), "notifications.accepts", CodeNotifications},
		{"notifications accepts upper", notif(`"accepts":["a","Task"]`), "notifications.accepts[1]", CodeNotifications},
		{"notifications accepts dot end", notif(`"accepts":["a."]`), "notifications.accepts[0]", CodeNotifications},
		{"notifications accepts long", notif(`"accepts":["` + strings.Repeat("a", 65) + `"]`), "notifications.accepts[0]", CodeNotifications},
		{"notifications accepts twice", notif(`"accepts":["a","b","a"]`), "notifications.accepts[2]", CodeNotifications},
		{"notifications no webhook", base(`"start"`, `"notifications":{"accepts":["a"],"from":["*"]},"start"`), "notifications.webhook", CodeMissing},
		{"notifications webhook relative", notif(`"webhook":"n"`), "notifications.webhook", CodeNotifications},
		{"notifications webhook double", notif(`"webhook":"//n"`), "notifications.webhook", CodeNotifications},
		{"notifications webhook space", notif(`"webhook":"/a b"`), "notifications.webhook", CodeNotifications},
		{"notifications webhook long", notif(`"webhook":"/` + strings.Repeat("a", 256) + `"`), "notifications.webhook", CodeNotifications},
		{"notifications no from", base(`"start"`, `"notifications":{"accepts":["a"],"webhook":"/n"},"start"`), "notifications.from", CodeMissing},
		{"notifications from empty", notif(`"from":[]`), "notifications.from", CodeNotifications},
		{"notifications from 65", notif(`"from":[` + manyIDs(65) + `]`), "notifications.from", CodeNotifications},
		{"notifications from bad id", notif(`"from":["ok","Bad"]`), "notifications.from[1]", CodeNotifications},
		{"notifications from star mixed", notif(`"from":["a","*"]`), "notifications.from[1]", CodeNotifications},
		{"notifications from star first", notif(`"from":["*","a"]`), "notifications.from[0]", CodeNotifications},
		{"notifications from twice", notif(`"from":["a","a"]`), "notifications.from[1]", CodeNotifications},
		{"port high", base(`"start"`, `"port":70000,"start"`), "port", CodePort},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.in))
			if err == nil {
				t.Fatal("no error")
			}
			if err.Code != c.code || err.Field != c.field {
				t.Fatalf("got %s %q (%s), want %s %q", err.Code, err.Field, err.Message, c.code, c.field)
			}
			if err.Error() == "" {
				t.Fatal("empty message")
			}
		})
	}
}

func TestValidBranch(t *testing.T) {
	good := []string{"main", "release/1.2", "feat/a-b", "v1"}
	bad := []string{"", "@", "-x", "/a", "a/", "a.", "a..b", "a@{b", "a//b", "a b", "a~b", "a^b", "a:b", "a?b", "a*b", "a[b", `a\b`, ".a", "a/.b", "a.lock", "a/b.lock", "a\x01", strings.Repeat("a", 256)}
	for _, b := range good {
		if !ValidBranch(b) {
			t.Errorf("%q should be valid", b)
		}
	}
	for _, b := range bad {
		if ValidBranch(b) {
			t.Errorf("%q should be invalid", b)
		}
	}
}

func TestVersion(t *testing.T) {
	cases := map[string]Version{
		"git version 2.47.0.windows.1":      {2, 47, 0},
		"go version go1.27.4 windows/amd64": {1, 27, 4},
		"v22.12.0":                          {22, 12, 0},
		"10.28.0\n":                         {10, 28, 0},
		"tool 3.1":                          {3, 1, 0},
		"build 7 version 1.2.3":             {1, 2, 3},
		"x 1234567.1":                       {},
	}
	for in, want := range cases {
		got, ok := FindVersion(in)
		if want == (Version{}) {
			if ok {
				t.Errorf("%q: got %v, want none", in, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("%q: got %v %v, want %v", in, got, ok, want)
		}
	}
	if _, ok := FindVersion("no digits"); ok {
		t.Fatal("found a version in text without one")
	}
	if !(Version{22, 12, 0}).AtLeast(Version{22, 0, 0}) || (Version{21, 9, 9}).AtLeast(Version{22, 0, 0}) ||
		!(Version{1, 2, 3}).AtLeast(Version{1, 2, 3}) || (Version{1, 2, 2}).AtLeast(Version{1, 2, 3}) || (Version{1, 1, 9}).AtLeast(Version{1, 2, 0}) {
		t.Fatal("AtLeast")
	}
	if (Version{1, 2, 3}).String() != "1.2.3" {
		t.Fatal("String")
	}
	for _, s := range []string{"22", ">=", ">=a", ">=1..2", ">=+1", ">=1234567"} {
		if _, ok := parseMinimum(s); ok {
			t.Errorf("%q accepted", s)
		}
	}
}
