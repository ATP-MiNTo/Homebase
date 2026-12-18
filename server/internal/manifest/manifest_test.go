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

func withDesktop(desktop string) []byte {
	return []byte(`{"protocol":1,"id":"a","name":"A","branch":"main","start":{"unix":["x"],"windows":["x"]},"desktop":` + desktop + `}`)
}

func TestParseDesktop(t *testing.T) {
	good := []struct{ in, win, mac, linux string }{
		{`{"windows":"%LOCALAPPDATA%\\Programs\\Illusion\\illusion.exe"}`, `%LOCALAPPDATA%\Programs\Illusion\illusion.exe`, "", ""},
		{`{"windows":"%localappdata%\\programs\\Illusion\\Illusion.EXE"}`, `%localappdata%\programs\Illusion\Illusion.EXE`, "", ""},
		{`{"windows":"%ProgramFiles%\\Illusion\\illusion.exe"}`, `%ProgramFiles%\Illusion\illusion.exe`, "", ""},
		{`{"windows":"%PROGRAMFILES%\\illusion.exe"}`, `%PROGRAMFILES%\illusion.exe`, "", ""},
		{`{"macos":"/Applications/Project Illusion.app/Contents/MacOS/illusion"}`, "", "/Applications/Project Illusion.app/Contents/MacOS/illusion", ""},
		{`{"macos":"~/Applications/Illusion.app/Contents/MacOS/illusion"}`, "", "~/Applications/Illusion.app/Contents/MacOS/illusion", ""},
		{`{"windows":"%ProgramFiles%\\a.exe","macos":"/Applications/A.app/Contents/MacOS/a"}`, `%ProgramFiles%\a.exe`, "/Applications/A.app/Contents/MacOS/a", ""},

		{`{"windows":"%LOCALAPPDATA%\\Illusion\\Illusion.exe"}`, `%LOCALAPPDATA%\Illusion\Illusion.exe`, "", ""},
		{`{"linux":"/usr/bin/illusion"}`, "", "", "/usr/bin/illusion"},
		{`{"linux":"/opt/Illusion/illusion"}`, "", "", "/opt/Illusion/illusion"},
		{`{"linux":"/opt/Illusion/bin/illusion"}`, "", "", "/opt/Illusion/bin/illusion"},
		{`{"linux":"~/.local/bin/Illusion"}`, "", "", "~/.local/bin/Illusion"},
		{`{"linux":"~/Applications/Illusion.AppImage"}`, "", "", "~/Applications/Illusion.AppImage"},
		{`{"windows":"%ProgramFiles%\\a.exe","macos":"/Applications/A.app/Contents/MacOS/a","linux":"/usr/bin/a"}`, `%ProgramFiles%\a.exe`, "/Applications/A.app/Contents/MacOS/a", "/usr/bin/a"},
	}
	for _, c := range good {
		m, err := Parse(withDesktop(c.in))
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if m.Desktop.Windows != c.win || m.Desktop.MacOS != c.mac || m.Desktop.Linux != c.linux {
			t.Errorf("%s: %+v", c.in, m.Desktop)
		}
	}
	m, err := Parse(withDesktop(`{"windows":"%ProgramFiles%\\a.exe","macos":"/Applications/A.app/Contents/MacOS/a"}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Desktop.For("windows") != `%ProgramFiles%\a.exe` || m.Desktop.For("darwin") != "/Applications/A.app/Contents/MacOS/a" || m.Desktop.For("linux") != "" || m.Desktop.For("plan9") != "" {
		t.Fatalf("For: %+v", m.Desktop)
	}
	lin, err := Parse(withDesktop(`{"linux":"/usr/bin/a"}`))
	if err != nil || lin.Desktop.For("linux") != "/usr/bin/a" || lin.Desktop.For("darwin") != "" {
		t.Fatalf("linux only: %+v %v", lin.Desktop, err)
	}
	none, err := Parse([]byte(`{"protocol":1,"id":"a","name":"A","branch":"main","start":{"unix":["x"],"windows":["x"]}}`))
	if err != nil || none.Desktop != (Desktop{}) || none.Desktop.For("windows") != "" {
		t.Fatalf("%+v %v", none.Desktop, err)
	}
}

func TestParseDesktopUpdate(t *testing.T) {
	cases := []struct {
		in     string
		update bool
	}{
		{`{"linux":"/usr/bin/a"}`, false},
		{`{"linux":"/usr/bin/a","update":null}`, false},
		{`{"linux":"/usr/bin/a","update":"homebase"}`, true},
		{`{"windows":"%ProgramFiles%\\a.exe","update":"homebase"}`, true},
	}
	for _, c := range cases {
		m, err := Parse(withDesktop(c.in))
		if err != nil || m.Desktop.Update != c.update {
			t.Errorf("%s: %+v %v", c.in, m.Desktop, err)
		}
	}
}

func TestParseDesktopErrors(t *testing.T) {
	long := strings.Repeat("a", 250)
	cases := []struct{ name, in, field, code string }{
		{"empty object", `{}`, "desktop", CodeDesktop},
		{"unknown key", `{"freebsd":"/usr/bin/a"}`, "freebsd", CodeUnknownField},
		{"not an object", `"x"`, "desktop", CodeType},
		{"windows type", `{"windows":3}`, "desktop.windows", CodeType},
		{"update only", `{"update":"homebase"}`, "desktop", CodeDesktop},
		{"update wrong value", `{"linux":"/usr/bin/a","update":"yes"}`, "desktop.update", CodeDesktop},
		{"update case", `{"linux":"/usr/bin/a","update":"HomeBase"}`, "desktop.update", CodeDesktop},
		{"update true", `{"linux":"/usr/bin/a","update":true}`, "desktop.update", CodeDesktop},
		{"update object", `{"linux":"/usr/bin/a","update":{}}`, "desktop.update", CodeDesktop},
		{"update number", `{"linux":"/usr/bin/a","update":1}`, "desktop.update", CodeDesktop},
		{"win no prefix", `{"windows":"C:\\Program Files\\a.exe"}`, "desktop.windows", CodeDesktop},
		{"win other var", `{"windows":"%APPDATA%\\Programs\\a.exe"}`, "desktop.windows", CodeDesktop},
		{"win localappdata other var", `{"windows":"%LOCALAPPDATA%\\%TEMP%\\a.exe"}`, "desktop.windows", CodeDesktop},
		{"win not exe", `{"windows":"%ProgramFiles%\\a.bat"}`, "desktop.windows", CodeDesktop},
		{"win only .exe", `{"windows":"%ProgramFiles%\\.exe"}`, "desktop.windows", CodeDesktop},
		{"win dotdot", `{"windows":"%ProgramFiles%\\..\\a.exe"}`, "desktop.windows", CodeDesktop},
		{"win forward slash", `{"windows":"%ProgramFiles%\\a/b.exe"}`, "desktop.windows", CodeDesktop},
		{"win all forward", `{"windows":"%ProgramFiles%/a.exe"}`, "desktop.windows", CodeDesktop},
		{"win second percent", `{"windows":"%ProgramFiles%\\%TEMP%\\a.exe"}`, "desktop.windows", CodeDesktop},
		{"win empty segment", `{"windows":"%ProgramFiles%\\\\a.exe"}`, "desktop.windows", CodeDesktop},
		{"win too long", `{"windows":"%ProgramFiles%\\` + long + `\\` + long + `.exe"}`, "desktop.windows", CodeDesktop},
		{"win control", `{"windows":"%ProgramFiles%\\a\u0001.exe"}`, "desktop.windows", CodeDesktop},
		{"win bidi", `{"windows":"%ProgramFiles%\\a\u202e.exe"}`, "desktop.windows", CodeDesktop},
		{"win drive colon", `{"windows":"%ProgramFiles%\\a:b.exe"}`, "desktop.windows", CodeDesktop},
		{"mac relative", `{"macos":"Applications/A.app/Contents/MacOS/a"}`, "desktop.macos", CodeDesktop},
		{"mac other root", `{"macos":"/opt/A.app/Contents/MacOS/a"}`, "desktop.macos", CodeDesktop},
		{"mac not app", `{"macos":"/Applications/A/Contents/MacOS/a"}`, "desktop.macos", CodeDesktop},
		{"mac empty app name", `{"macos":"/Applications/.app/Contents/MacOS/a"}`, "desktop.macos", CodeDesktop},
		{"mac too deep", `{"macos":"/Applications/A.app/Contents/MacOS/x/a"}`, "desktop.macos", CodeDesktop},
		{"mac too shallow", `{"macos":"/Applications/A.app/Contents/MacOS"}`, "desktop.macos", CodeDesktop},
		{"mac empty file", `{"macos":"/Applications/A.app/Contents/MacOS/"}`, "desktop.macos", CodeDesktop},
		{"mac wrong folder", `{"macos":"/Applications/A.app/Contents/Resources/a"}`, "desktop.macos", CodeDesktop},
		{"mac dotdot name", `{"macos":"/Applications/../A.app/Contents/MacOS/a"}`, "desktop.macos", CodeDesktop},
		{"mac dotdot file", `{"macos":"/Applications/A.app/Contents/MacOS/.."}`, "desktop.macos", CodeDesktop},
		{"mac double slash", `{"macos":"/Applications//A.app/Contents/MacOS/a"}`, "desktop.macos", CodeDesktop},
		{"mac control", `{"macos":"/Applications/A.app/Contents/MacOS/a\nb"}`, "desktop.macos", CodeDesktop},
		{"mac too long", `{"macos":"/Applications/A.app/Contents/MacOS/` + strings.Repeat("a", 520) + `"}`, "desktop.macos", CodeDesktop},
		{"linux type", `{"linux":3}`, "desktop.linux", CodeType},
		{"linux empty", `{"linux":""}`, "desktop.linux", CodeDesktop},
		{"linux relative", `{"linux":"usr/bin/a"}`, "desktop.linux", CodeDesktop},
		{"linux other root", `{"linux":"/usr/local/bin/a"}`, "desktop.linux", CodeDesktop},
		{"linux prefix case", `{"linux":"/Usr/bin/a"}`, "desktop.linux", CodeDesktop},
		{"linux usr/bin bare", `{"linux":"/usr/bin/"}`, "desktop.linux", CodeDesktop},
		{"linux usr/bin deeper", `{"linux":"/usr/bin/x/a"}`, "desktop.linux", CodeDesktop},
		{"linux opt one segment", `{"linux":"/opt/a"}`, "desktop.linux", CodeDesktop},
		{"linux opt bare", `{"linux":"/opt/"}`, "desktop.linux", CodeDesktop},
		{"linux opt empty segment", `{"linux":"/opt/a//b"}`, "desktop.linux", CodeDesktop},
		{"linux opt trailing slash", `{"linux":"/opt/a/"}`, "desktop.linux", CodeDesktop},
		{"linux dotdot", `{"linux":"/opt/a/../b"}`, "desktop.linux", CodeDesktop},
		{"linux dot", `{"linux":"/opt/a/./b"}`, "desktop.linux", CodeDesktop},
		{"linux dotdot file", `{"linux":"/usr/bin/.."}`, "desktop.linux", CodeDesktop},
		{"linux local bin deeper", `{"linux":"~/.local/bin/x/a"}`, "desktop.linux", CodeDesktop},
		{"linux applications deeper", `{"linux":"~/Applications/x/a"}`, "desktop.linux", CodeDesktop},
		{"linux local bin dotdot", `{"linux":"~/.local/bin/.."}`, "desktop.linux", CodeDesktop},
		{"linux tilde other user", `{"linux":"~bob/.local/bin/a"}`, "desktop.linux", CodeDesktop},
		{"linux tilde bare", `{"linux":"~/a"}`, "desktop.linux", CodeDesktop},
		{"linux backslash", `{"linux":"/opt/a\\b"}`, "desktop.linux", CodeDesktop},
		{"linux percent", `{"linux":"/opt/%HOME%/a"}`, "desktop.linux", CodeDesktop},
		{"linux too long", `{"linux":"/opt/a/` + strings.Repeat("a", 520) + `"}`, "desktop.linux", CodeDesktop},
		{"linux control", `{"linux":"/usr/bin/a\nb"}`, "desktop.linux", CodeDesktop},
		{"linux bidi", `{"linux":"/usr/bin/a\u202eb"}`, "desktop.linux", CodeDesktop},
		{"mac tilde other user", `{"macos":"~root/Applications/A.app/Contents/MacOS/a"}`, "desktop.macos", CodeDesktop},
	}
	for _, c := range cases {
		_, err := Parse(withDesktop(c.in))
		if err == nil || err.Code != c.code || err.Field != c.field {
			t.Errorf("%s: got %+v", c.name, err)
		}
	}
}
