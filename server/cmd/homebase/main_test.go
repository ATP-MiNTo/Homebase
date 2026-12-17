package main

import (
	"bytes"
	"io"
	"testing"
)

func TestParseFlags(t *testing.T) {
	o, err := parseFlags([]string{"--data-dir", "/tmp/x", "--no-browser"}, io.Discard)
	if err != nil || o.dataDir != "/tmp/x" || !o.noBrowser {
		t.Fatal(o, err)
	}
	if o, _ := parseFlags(nil, io.Discard); o.dataDir != defaultDataDir || o.noBrowser {
		t.Fatal(o)
	}
	if o, _ := parseFlags([]string{"--apps-dir", "/tmp/apps"}, io.Discard); o.appsDir != "/tmp/apps" {
		t.Fatalf("apps dir %q", o.appsDir)
	}
	if o, _ := parseFlags(nil, io.Discard); o.noTray {
		t.Error("the tray is on by default")
	}
	if o, err := parseFlags([]string{"--no-tray"}, io.Discard); err != nil || !o.noTray {
		t.Errorf("--no-tray: %+v, %v", o, err)
	}
	if _, err := parseFlags([]string{"extra"}, io.Discard); err == nil {
		t.Fatal("extra argument accepted")
	}
	if _, err := parseFlags([]string{"--port", "1"}, io.Discard); err == nil {
		t.Fatal("--port accepted; the port is fixed")
	}
}

func TestAskpassAnswers(t *testing.T) {
	cases := []struct {
		prompt, token, want string
		ok                  bool
	}{
		{"Username for 'https://github.com': ", "tok", "x-access-token", true},
		{"Password for 'https://x-access-token@github.com': ", "tok", "tok", true},
		{"Username for 'https://evil.example': ", "tok", "", false},
		{"Password for 'https://x-access-token@evil.example': ", "tok", "", false},
		{"Enter passphrase for key '/home/u/.ssh/id': ", "tok", "", false},
		{"Username for 'https://github.com': ", "", "", false},
		{"Username for 'https://github.com.evil.com': ", "tok", "", false},
		{"Password for 'https://x-access-token@github.com.evil.com': ", "tok", "", false},
		{"Username for 'https://github.comevil.net': ", "tok", "", false},
		{"Username for 'https://github.com:443': ", "tok", "", false},
		{"Password for 'https://x-access-token@github.com:443': ", "tok", "", false},
		{"Username for 'http://github.com': ", "tok", "", false},
		{"Password for 'http://x-access-token@github.com': ", "tok", "", false},
		{"Password for 'https://x-access-token@github.com':", "tok", "tok", true},
	}
	for _, c := range cases {
		got, ok := askpassAnswer(c.prompt, c.token)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v", c.prompt, got, ok)
		}
	}
}

func TestIsAskpass(t *testing.T) {
	if !isAskpass([]string{"Username for 'https://github.com': "}, "tok") {
		t.Fatal("git's call was not recognised")
	}
	for _, c := range []struct {
		args  []string
		token string
	}{{[]string{"p"}, ""}, {nil, "tok"}, {[]string{"--no-browser"}, ""}, {[]string{"a", "b"}, "tok"}, {[]string{"--no-browser"}, "tok"}, {[]string{"p"}, "tok"}} {
		if isAskpass(c.args, c.token) {
			t.Errorf("%v %q taken for askpass", c.args, c.token)
		}
	}
}

func TestAskpassWritesOnlyTheAnswer(t *testing.T) {
	t.Setenv("HOMEBASE_GIT_TOKEN", "secret-token")
	var out bytes.Buffer
	if code := askpass([]string{"Password for 'https://x-access-token@github.com': "}, &out); code != 0 || out.String() != "secret-token\n" {
		t.Fatalf("%d %q", code, out.String())
	}
	out.Reset()
	if code := askpass([]string{"Something else"}, &out); code == 0 || out.Len() != 0 {
		t.Fatalf("%d %q", code, out.String())
	}
	if code := askpass(nil, &out); code == 0 {
		t.Fatal("no prompt accepted")
	}
}

func TestLaunchURL(t *testing.T) {
	if got := launchURL("abc"); got != "http://homebase.localhost:4300/auth/launch#t=abc" {
		t.Fatal(got)
	}
}
