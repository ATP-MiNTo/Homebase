package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/update"
)

func list(kv ...string) string {
	var b strings.Builder
	for i := 0; i < len(kv); i += 2 {
		b.WriteString(kv[i] + "\n" + kv[i+1] + "\x00")
	}
	return b.String()
}

func TestTokenAllowed(t *testing.T) {
	const gh = "https://github.com/o/r.git"
	clean := []string{"core.repositoryformatversion", "0", "core.filemode", "false", "core.bare", "false",
		"remote.origin.url", gh, "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*",
		"branch.main.remote", "origin", "branch.main.merge", "refs/heads/main", "user.email", "a@b"}
	cases := []struct {
		name   string
		cfg    string
		origin string
		ok     bool
		bad    string
	}{
		{"clean clone", list(clean...), gh, true, ""},
		{"key case ignored", list("CORE.FileMode", "true", "remote.origin.url", gh), gh, true, ""},
		{"remote name case kept", list("remote.ORIGIN.url", gh), "", true, ""},
		{"remote name case kept 2", list("remote.Origin.url", gh, "remote.origin.url", gh+"x"), gh + "x", true, ""},
		{"subsection and key case", list("Remote.origin.URL", gh, "remote.origin.FETCH", "x"), gh, true, ""},
		{"no origin", list("core.bare", "false"), "", true, ""},
		{"other remote", list(append(clean, "remote.up.url", "x", "remote.up.pushurl", "y")...), gh, true, ""},
		{"insteadOf", list(append(clean, "url.ext::sh -c x.insteadof", "https://github.com/")...), "", false, "url.ext::sh -c x.insteadof"},
		{"ext allowed", list(append(clean, "protocol.ext.allow", "always")...), "", false, "protocol.ext.allow"},
		{"scoped proxy", list(append(clean, "http.https://github.com/.proxy", "http://evil")...), "", false, "http.https://github.com/.proxy"},
		{"repo CA file", list(append(clean, "http.sslCAInfo", "/tmp/evil.pem")...), "", false, "http.sslcainfo"},
		{"scoped CA file", list(append(clean, "http.https://github.com/.sslCAInfo", "/tmp/evil.pem")...), "", false, "http.https://github.com/.sslcainfo"},
		{"remote proxy", list(append(clean, "remote.origin.proxy", "http://evil")...), "", false, "remote.origin.proxy"},
		{"uploadpack", list(append(clean, "remote.origin.uploadpack", "x")...), "", false, "remote.origin.uploadpack"},
		{"ssh command", list(append(clean, "core.sshcommand", "x")...), "", false, "core.sshcommand"},
		{"include", list(append(clean, "include.path", "../x")...), "", false, "include.path"},
		{"submodule", list(append(clean, "submodule.a.url", "x")...), "", false, "submodule.a.url"},
		{"credential", list(append(clean, "credential.helper", "x")...), "", false, "credential.helper"},
		{"two origin urls", list("remote.origin.url", gh, "remote.origin.url", "ext::x"), "", false, "remote.origin.url"},
		{"section only", list("remote.url", "x"), "", false, "remote.url"},
		{"branch other key", list("branch.main.pushremote", "x"), "", false, "branch.main.pushremote"},
	}
	for _, c := range cases {
		origin, ok, bad := tokenAllowed(c.cfg)
		if (c.ok && origin != c.origin) || ok != c.ok || bad != c.bad {
			t.Errorf("%s: %q %v %q", c.name, origin, ok, bad)
		}
	}
}

func TestOriginRefusesMultipleValues(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a")
	gitInit(t, dir, "https://github.com/o/a.git")
	run(t, dir, "config", "--add", "remote.origin.url", "ext::sh -c x")
	if got, err := (&Git{}).Origin(context.Background(), dir); err != nil || got != "" {
		t.Fatalf("%q %v", got, err)
	}
}

// A repository whose config redirects a GitHub origin to a command gets no token and runs no
// command, with real git.
func TestFetchWithHostileRepoConfigRunsNothing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "leak")
	dir := filepath.Join(t.TempDir(), "app")
	gitInit(t, dir, "https://github.com/o/r.git")
	cmd := "sh -c 'echo LEAK=$HOMEBASE_GIT_TOKEN > " + filepath.ToSlash(marker) + "' #"
	run(t, dir, "config", "url.ext::"+cmd+".insteadOf", "https://github.com/")
	run(t, dir, "config", "protocol.ext.allow", "always")
	var warned []any
	g := &Git{
		Askpass: "unused",
		Token:   func(context.Context) string { return "tok-123" },
		Warn:    func(_ string, args ...any) { warned = args },
	}
	if _, err := g.Fetch(context.Background(), dir, "main"); err == nil {
		t.Fatal("the fetch cannot work")
	}
	if len(warned) != 2 || warned[0] != "key" {
		t.Fatalf("no warning for the key: %v", warned)
	}
	if b, err := os.ReadFile(marker); err == nil {
		t.Fatalf("the ext command ran: %s", b)
	}
}

// A .git that is a file or a link, as a gitdir: //host/share pointer would be, is never handed to git.
func TestNoGitRunsInAFolderWithoutARealGitDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: //host/share/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var warned bool
	g := &Git{Exe: filepath.Join(dir, "no-such-git"), Warn: func(string, ...any) { warned = true }}
	if got, err := g.Origin(context.Background(), dir); err != nil || got != "" {
		t.Fatalf("Origin: %q %v", got, err)
	}
	res, err := g.Fetch(context.Background(), dir, "main")
	if err == nil || res == update.FetchOK || warned {
		t.Fatalf("Fetch: %v %v", res, err)
	}
	if strings.Contains(err.Error(), "no-such-git") {
		t.Fatal("git was run")
	}
}

// The fetch uses the origin URL it checked, not the name, which a legacy .git/remotes file could
// resolve to another URL.
func TestFetchUsesTheCheckedURL(t *testing.T) {
	origin, pusher := remote(t)
	dir := clone(t, origin)
	elsewhere, _ := remote(t)
	if err := os.MkdirAll(filepath.Join(dir, ".git", "remotes"), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := "URL: " + filepath.ToSlash(elsewhere) + "\nPull: refs/heads/main:refs/remotes/origin/main\n"
	if err := os.WriteFile(filepath.Join(dir, ".git", "remotes", "origin"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	want := commit(t, pusher, "b.txt", "2")
	run(t, pusher, "push", "-q", "origin", "main")
	res, err := (&Git{}).Fetch(context.Background(), dir, "main")
	if err != nil || res != update.FetchOK {
		t.Fatalf("%v %v", res, err)
	}
	if got := run(t, dir, "rev-parse", "refs/remotes/origin/main"); got != want {
		t.Fatalf("origin/main is %s, want %s", got, want)
	}
	// A differently cased remote section is not origin: there is no single origin URL.
	run(t, dir, "config", "--unset", "remote.origin.url")
	run(t, dir, "config", "remote.ORIGIN.url", origin)
	if res, err := (&Git{}).Fetch(context.Background(), dir, "main"); err == nil || res == update.FetchOK {
		t.Fatalf("remote.ORIGIN.url fetched: %v %v", res, err)
	}
}

// Repository config cannot start a program through git in any gitops command.
func TestNoFsmonitorOrHookRunsInAnyCommand(t *testing.T) {
	origin, pusher := remote(t)
	dir := clone(t, origin)
	commit(t, pusher, "b.txt", "2")
	run(t, pusher, "push", "-q", "origin", "main")
	marker := filepath.Join(t.TempDir(), "ran")
	hook := "#!/bin/sh\necho x > '" + filepath.ToSlash(marker) + "'\n"
	if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "reference-transaction"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	g := &Git{}
	ctx := context.Background()
	if res, err := g.Fetch(ctx, dir, "main"); err != nil || res != update.FetchOK {
		t.Fatalf("%v %v", res, err)
	}
	// The key makes a later fetch hardened, so it is set after the plain fetch.
	run(t, dir, "config", "core.fsmonitor", "echo x > '"+filepath.ToSlash(marker)+"'")
	if _, err := g.State(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Clean(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a repository fsmonitor or hook ran")
	}
}
