package autostart

import (
	"strings"
	"testing"
)

func TestEscapeWindowsArg(t *testing.T) {
	cases := []struct{ in, want string }{
		{``, `""`},
		{`plain`, `plain`},
		{`C:\Users\me\homebase.exe`, `C:\Users\me\homebase.exe`},
		{`C:\Program Files\HomeBase\homebase.exe`, `"C:\Program Files\HomeBase\homebase.exe"`},
		{"with\ttab", "\"with\ttab\""},
		{`say "hi"`, `"say \"hi\""`},
		{`quote"inside`, `quote\"inside`},
		{`trail\`, `trail\`},
		{`C:\My Dir\`, `"C:\My Dir\\"`},
		{`a\\"b`, `a\\\\\"b`},
		{`a b\\"c`, `"a b\\\\\"c"`},
		{`--data-dir`, `--data-dir`},
	}
	for _, c := range cases {
		if got := EscapeWindowsArg(c.in); got != c.want {
			t.Errorf("EscapeWindowsArg(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

// parseWindowsArgs reads a command line the way CommandLineToArgvW does for arguments after the
// first: backslashes count only before a double quote, and a quote toggles grouping.
func parseWindowsArgs(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote, started := false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			n := 0
			for i < len(s) && s[i] == '\\' {
				n++
				i++
			}
			if i < len(s) && s[i] == '"' {
				cur.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					cur.WriteByte('"')
				} else {
					inQuote = !inQuote
				}
			} else {
				cur.WriteString(strings.Repeat(`\`, n))
				i--
			}
			started = true
		case c == '"':
			inQuote = !inQuote
			started = true
		case (c == ' ' || c == '\t') && !inQuote:
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteByte(c)
			started = true
		}
	}
	if started {
		out = append(out, cur.String())
	}
	return out
}

func TestRunValueRoundTrips(t *testing.T) {
	item := Item{
		Program: `C:\Program Files\Home Base\homebase.exe`,
		Args:    []string{"--no-browser", "--data-dir", `D:\My Data\`, "--apps-dir", `E:\a "b" c\\`, ""},
	}
	got := parseWindowsArgs(RenderRunValue(item))
	want := append([]string{item.Program}, item.Args...)
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("arg %d: %q, want %q", i, got[i], want[i])
		}
	}
	if v := RenderRunValue(Item{Program: `C:\h.exe`, Args: []string{"--no-browser"}}); v != `C:\h.exe --no-browser` {
		t.Errorf("%q", v)
	}
}

func TestRenderPlist(t *testing.T) {
	got := RenderPlist(Item{Program: "/Applications/Home & Base/homebase", Args: []string{"--no-browser", "--apps-dir", `/a/<b>"c"'d'`}})
	want := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>io.github.atp-minto.homebase</string>
	<key>ProgramArguments</key>
	<array>
		<string>/Applications/Home &amp; Base/homebase</string>
		<string>--no-browser</string>
		<string>--apps-dir</string>
		<string>/a/&lt;b&gt;&quot;c&quot;&apos;d&apos;</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "KeepAlive") {
		t.Error("the agent must not be restarted")
	}
}

func TestRenderPlistPath(t *testing.T) {
	got := RenderPlist(Item{Program: "/h", Args: []string{"--no-browser"}, Path: `/opt/homebrew/bin:/a&b:/c<d>`})
	want := "\t</array>\n\t<key>EnvironmentVariables</key>\n\t<dict>\n\t\t<key>PATH</key>\n" +
		"\t\t<string>/opt/homebrew/bin:/a&amp;b:/c&lt;d&gt;</string>\n\t</dict>\n\t<key>RunAtLoad</key>"
	if !strings.Contains(got, want) {
		t.Errorf("got:\n%s", got)
	}
	if strings.Contains(RenderPlist(Item{Program: "/h"}), "EnvironmentVariables") {
		t.Error("an empty Path must add no environment")
	}
	// Linux and Windows items ignore Path.
	it := Item{Program: "/h", Args: []string{"--no-browser"}}
	withPath := it
	withPath.Path = "/x"
	if RenderDesktop(it) != RenderDesktop(withPath) {
		t.Error("the desktop entry must not carry PATH")
	}
	if RenderRunValue(it) != RenderRunValue(withPath) {
		t.Error("the Run value must not carry PATH")
	}
	if err := (Item{Program: absPath("h"), Path: "a\nb"}).Validate(); err == nil {
		t.Error("control character in Path accepted")
	}
}

func TestDesktopExecArg(t *testing.T) {
	cases := []struct{ in, want string }{
		{``, `""`},
		{`/usr/bin/homebase`, `/usr/bin/homebase`},
		{`--no-browser`, `--no-browser`},
		{`/home/me/My Apps`, `"/home/me/My Apps"`},
		{`/tmp/a"b`, `"/tmp/a\\"b"`},
		{"/tmp/a`b", "\"/tmp/a\\\\`b\""},
		{`/tmp/$HOME`, `"/tmp/\\$HOME"`},
		{`/tmp/a\b`, `"/tmp/a\\\\b"`},
		{`/tmp/100%`, `/tmp/100%%`},
		{`/tmp/it's`, `"/tmp/it's"`},
		{`/tmp/a&b`, `"/tmp/a&b"`},
	}
	for _, c := range cases {
		if got := desktopExecArg(c.in); got != c.want {
			t.Errorf("desktopExecArg(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

// parseDesktopExec undoes what the Desktop Entry specification says a launcher does with an Exec
// value: the string escapes first, then the quoting rule, then %% to %.
func parseDesktopExec(v string) []string {
	v = strings.ReplaceAll(v, `\\`, `\`)
	var out []string
	var cur strings.Builder
	inQuote, started := false, false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case inQuote && c == '\\' && i+1 < len(v):
			i++
			cur.WriteByte(v[i])
		case c == '"':
			inQuote = !inQuote
			started = true
		case c == ' ' && !inQuote:
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		case c == '%' && i+1 < len(v) && v[i+1] == '%':
			i++
			cur.WriteByte('%')
			started = true
		default:
			cur.WriteByte(c)
			started = true
		}
	}
	if started {
		out = append(out, cur.String())
	}
	return out
}

func TestRenderDesktop(t *testing.T) {
	item := Item{
		Program: "/opt/Home Base/homebase",
		Args:    []string{"--no-browser", "--data-dir", `/data/a"b$c` + "`d" + `\e%f`, "--apps-dir", "/x y/'z'"},
	}
	got := RenderDesktop(item)
	for _, line := range []string{
		"[Desktop Entry]", "Type=Application", "Name=HomeBase",
		"X-GNOME-Autostart-enabled=true", "NoDisplay=true",
	} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q in\n%s", line, got)
		}
	}
	var exec string
	for _, l := range strings.Split(got, "\n") {
		if v, ok := strings.CutPrefix(l, "Exec="); ok {
			exec = v
		}
	}
	args := parseDesktopExec(exec)
	want := append([]string{item.Program}, item.Args...)
	if len(args) != len(want) {
		t.Fatalf("%q from %s", args, exec)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Errorf("arg %d: %q, want %q", i, args[i], want[i])
		}
	}
	if strings.Count(got, "\n") != 6 {
		t.Errorf("an argument broke the file's lines:\n%s", got)
	}
}

func TestItemValidate(t *testing.T) {
	cases := []struct {
		item Item
		ok   bool
	}{
		{Item{Program: absPath("bin", "homebase"), Args: []string{"--no-browser"}}, true},
		{Item{Program: "homebase"}, false},
		{Item{Program: ""}, false},
		{Item{Program: absPath("bin", "homebase"), Args: []string{"a\nExec=evil"}}, false},
		{Item{Program: absPath("bin", "home\x00base")}, false},
		{Item{Program: absPath("bin", "homebase"), Args: []string{"a\x7fb"}}, false},
	}
	for _, c := range cases {
		if err := c.item.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.item, err)
		}
	}
}
