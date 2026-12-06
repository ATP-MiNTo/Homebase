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
	}
	for _, c := range cases {
		got, ok := askpassAnswer(c.prompt, c.token)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v", c.prompt, got, ok)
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
