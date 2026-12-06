package gitops

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitInit makes a repository at dir with the given origin ("" for none).
func gitInit(t *testing.T, dir, origin string) {
	t.Helper()
	run(t, "", "init", "-q", "-b", "main", dir)
	if origin != "" {
		run(t, dir, "remote", "add", "origin", origin)
	}
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	cmd := exec.Command("git", args...)
	cmd.Env = append(Env(nil), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "HOME="+t.TempDir())
	cmd.Env = append(cmd.Env, envPath()...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestOrigin(t *testing.T) {
	g := &Git{}
	dir := filepath.Join(t.TempDir(), "a")
	gitInit(t, dir, "https://github.com/o/a.git")
	got, err := g.Origin(context.Background(), dir)
	if err != nil || got != "https://github.com/o/a.git" {
		t.Fatal(got, err)
	}
	none := filepath.Join(t.TempDir(), "b")
	gitInit(t, none, "")
	if got, err := g.Origin(context.Background(), none); err != nil || got != "" {
		t.Fatal(got, err)
	}
	if _, err := g.Origin(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("no error for a missing folder")
	}
}

func TestEnvStripsHomeBaseAndPrompts(t *testing.T) {
	got := Env([]string{"PATH=/bin", "HOMEBASE_GIT_TOKEN=x", "homebase_url=y", "GIT_ASKPASS=z", "LC_ALL=en", "GIT_TERMINAL_PROMPT=1"})
	want := []string{"PATH=/bin", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	if !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	if !IsGitHubHTTPS("https://GitHub.com/o/r.git") || IsGitHubHTTPS("git@github.com:o/r.git") || IsGitHubHTTPS("https://github.com.evil/x") {
		t.Fatal("IsGitHubHTTPS")
	}
}

func TestStripUserinfo(t *testing.T) {
	cases := map[string]string{
		"https://x-access-token:ghp_secret@github.com/a/b.git": "https://github.com/a/b.git",
		"https://github.com/a/b.git":                           "https://github.com/a/b.git",
		"git@github.com:a/b.git":                               "git@github.com:a/b.git",
		"":                                                     "",
	}
	for in, want := range cases {
		if got := StripUserinfo(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
