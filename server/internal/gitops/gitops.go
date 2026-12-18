// Package gitops is the only code that runs git. Every command runs as `git -C <dir> ...` without
// a shell, with GIT_TERMINAL_PROMPT=0, LC_ALL=C and a timeout (TECH_SPEC 7).
package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Timeouts of TECH_SPEC 7.
const (
	NetworkTimeout = 5 * time.Minute
	LocalTimeout   = 30 * time.Second
)

// TokenEnv carries the GitHub token to the askpass helper, for one command only.
const TokenEnv = "HOMEBASE_GIT_TOKEN" //nolint:gosec // variable name, not a credential

// Git runs git commands.
type Git struct {
	// Exe is the git program; "git" when empty.
	Exe string
	// Askpass is the path of the homebase binary. Git runs it as GIT_ASKPASS with the prompt as its
	// only argument and HOMEBASE_GIT_TOKEN set, and it answers the github.com prompts. Empty
	// disables token use.
	Askpass string
	// NoHooksDir is an empty directory used as core.hooksPath, so repository hooks never run in
	// a command that holds the token or that runs before an update is approved. When empty, a
	// path that does not exist is used, which git also treats as "no hooks".
	NoHooksDir string
	// Token returns the GitHub token when signed in, or "".
	Token func(ctx context.Context) string
	// Warn logs a refused token, with the config key and never a value; nil logs nothing.
	Warn func(msg string, args ...any)
	// CloneBase is where Clone finds repositories: "https://github.com/" when empty. Tests and the
	// e2e build point it at a folder of bare repositories.
	CloneBase string
}

// Error is a failed git command with its stderr.
type Error struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = e.Err.Error()
	}
	return "git " + strings.Join(e.Args, " ") + ": " + msg
}

func (e *Error) Unwrap() error { return e.Err }

// StderrText is what git wrote to stderr.
func (e *Error) StderrText() string { return e.Stderr }

// Env returns the environment for a git child: HomeBase's own environment without any HOMEBASE_
// variable, plus the fixed settings.
func Env(base []string) []string {
	out := make([]string, 0, len(base)+3)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "HOMEBASE_") || upper == "GIT_TERMINAL_PROMPT" || upper == "LC_ALL" ||
			upper == "GIT_ASKPASS" || upper == "SSH_ASKPASS" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
}

// IsGitHubHTTPS reports whether origin is an https URL on github.com, the only origin that gets
// the signed-in token.
func IsGitHubHTTPS(origin string) bool {
	return strings.HasPrefix(strings.ToLower(origin), "https://github.com/")
}

type runOpts struct {
	dir      string
	timeout  time.Duration
	withAuth bool              // GitHub over https: hardened, and the token is offered when signed in
	harden   bool              // hardened without the token
	noLock   bool              // read-only status: no --no-optional-locks index.lock left by a cancel
	stdin    string            // standard input, when not empty
	stdout   func(line string) // streams stderr progress lines when set
}

func (g *Git) exe() string {
	if g.Exe != "" {
		return g.Exe
	}
	return "git"
}

// noHooksPath is the core.hooksPath that disables hooks.
func (g *Git) noHooksPath() string {
	if g.NoHooksDir != "" {
		return g.NoHooksDir
	}
	return filepath.Join(os.TempDir(), "homebase-no-hooks-dir-that-does-not-exist")
}

// authConfig is set on every hardened or token command, so repository config cannot turn on a
// maintenance job, nor point git at another proxy, transport or submodule. The repository's own
// config is checked first (tokenAllowed); this is the second layer. Git's -c http.* settings do
// not beat URL-scoped keys (http.<url>.*), so the allowlist read is the real protection there.
// http.sslCAInfo is deliberately not set: a repository-local http.sslCAInfo or
// http.<url>.sslCAInfo is refused by that allowlist before any token command, and the system and
// global config is the user's own setup (on Windows, Git for Windows' CA bundle), which git must
// keep using to verify github.com. An empty value made git load no CA at all and every fetch fail.
var authConfig = []string{
	"-c", "credential.helper=", // no helper saves the token; askpass answers the prompt
	"-c", "credential.useHttpPath=false",
	"-c", "http.sslVerify=true", "-c", "http.proxy=",
	"-c", "gc.auto=0", "-c", "maintenance.auto=false",
	"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "protocol.ext.allow=never",
	"-c", "protocol.file.allow=never", "-c", "protocol.ssh.allow=never", "-c", "protocol.git.allow=never",
	"-c", "submodule.recurse=false", "-c", "fetch.recurseSubmodules=false",
}

func (g *Git) run(ctx context.Context, o runOpts, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	full := make([]string, 0, len(args)+24)
	env := Env(os.Environ())
	// Every command: no repository hook and no fsmonitor program, whatever the repository config says.
	full = append(full, "-c", "core.hooksPath="+g.noHooksPath(), "-c", "core.fsmonitor=false")
	if o.withAuth || o.harden {
		full = append(full, authConfig...)
	}
	if o.withAuth && g.Askpass != "" && g.Token != nil {
		if tok := g.Token(ctx); tok != "" {
			env = append(env, "GIT_ASKPASS="+g.Askpass, TokenEnv+"="+tok)
		}
	}
	if o.noLock {
		full = append(full, "--no-optional-locks")
	}
	if o.dir != "" {
		full = append(full, "-C", o.dir)
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, g.exe(), full...) //nolint:gosec // fixed program, arguments built by this package
	cmd.Env = env
	if o.stdin != "" {
		cmd.Stdin = strings.NewReader(o.stdin)
	}
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	if o.stdout != nil {
		cmd.Stderr = &lineWriter{buf: &stderr, fn: o.stdout}
	} else {
		cmd.Stderr = &stderr
	}
	err := cmd.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("timed out after %s: %w", o.timeout, err)
		}
		return stdout.String(), &Error{Args: args, Stderr: stderr.String(), Err: err}
	}
	return stdout.String(), nil
}

// lineWriter keeps stderr and hands each complete line (split on \n or \r) to fn.
type lineWriter struct {
	buf     *bytes.Buffer
	pending []byte
	fn      func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for _, b := range p {
		if b == '\n' || b == '\r' {
			if len(w.pending) > 0 {
				w.fn(string(w.pending))
				w.pending = w.pending[:0]
			}
			continue
		}
		if len(w.pending) < 4096 {
			w.pending = append(w.pending, b)
		}
	}
	return len(p), nil
}

// realGitDir reports whether dir/.git is a real directory. A .git file (gitdir: //host/share) or
// a symlink can point git at a network share, and on Windows reaching it leaks credentials, so no
// git command runs in such a folder. An error is returned when .git cannot be read at all.
func realGitDir(dir string) (bool, error) {
	fi, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil {
		return false, err
	}
	return fi.Mode().IsDir(), nil
}

// Origin returns the URL of remote origin, or "" when there is none, more than one, or .git is not
// a real directory.
func (g *Git) Origin(ctx context.Context, dir string) (string, error) {
	if ok, err := realGitDir(dir); err != nil || !ok {
		return "", err
	}
	out, err := g.run(ctx, runOpts{dir: dir, timeout: LocalTimeout}, "config", "--get-all", "remote.origin.url")
	if err != nil {
		var ge *Error
		var exit *exec.ExitError
		if errors.As(err, &ge) && errors.As(ge.Err, &exit) && exit.ExitCode() == 1 {
			return "", nil // key not set
		}
		return "", err
	}
	if vals := strings.Fields(out); len(vals) == 1 {
		return StripUserinfo(vals[0]), nil
	}
	return "", nil
}

// allowedKeys are the repository config keys a clone made by git has, plus user and pull settings.
// Any other key (url.*, http.*, protocol.*, include*, credential.*, submodule.*, core.sshCommand,
// remote.*.proxy and so on) can send the token somewhere else, so the fetch runs without it.
var allowedKeys = map[string]bool{
	"core.repositoryformatversion": true, "core.filemode": true, "core.bare": true,
	"core.logallrefupdates": true, "core.ignorecase": true, "core.precomposeunicode": true,
	"core.symlinks": true, "core.autocrlf": true, "core.eol": true, "core.safecrlf": true,
	"core.longpaths": true, "extensions.objectformat": true, "user.name": true, "user.email": true,
	"pull.rebase": true, "pull.ff": true, "init.defaultbranch": true,
}

// normKey lower-cases the section and the final key name of a config key and keeps the subsection
// as written: remote names are case-sensitive, so remote.ORIGIN.url is not remote.origin.url.
func normKey(key string) string {
	first, last := strings.Index(key, "."), strings.LastIndex(key, ".")
	if first < 0 || first == last {
		return strings.ToLower(key)
	}
	return strings.ToLower(key[:first]) + key[first:last] + "." + strings.ToLower(key[last+1:])
}

// keyAllowed reports whether a normalized config key is on the allowlist.
func keyAllowed(key string) bool {
	if allowedKeys[key] {
		return true
	}
	first, last := strings.Index(key, "."), strings.LastIndex(key, ".")
	if first == last { // no subsection, so not remote.<name>.<key> or branch.<name>.<key>
		return false
	}
	sec, name := key[:first], key[last+1:]
	switch sec {
	case "remote":
		return name == "url" || name == "fetch" || name == "pushurl"
	case "branch":
		return name == "remote" || name == "merge" || name == "rebase"
	}
	return false
}

// tokenAllowed decides from `git config --local --list -z --includes` whether the token may be
// offered: every key must be allowed. It returns remote.origin.url when it is set exactly once
// (else "", also when refused), whether the token may be offered, and the offending key when refused. Setting
// remote.origin.url more than once is refused.
func tokenAllowed(list string) (origin string, ok bool, badKey string) {
	n := 0
	for rec := range strings.SplitSeq(list, "\x00") {
		key, val, _ := strings.Cut(rec, "\n")
		key = normKey(key)
		if key == "" {
			continue
		}
		if !keyAllowed(key) && badKey == "" {
			badKey = key
		}
		if key == "remote.origin.url" {
			origin, n = val, n+1
		}
	}
	if n > 1 {
		origin = ""
		if badKey == "" {
			badKey = "remote.origin.url"
		}
	}
	return origin, badKey == "", badKey
}

// StripUserinfo removes a user name or token from an origin URL, so it is never shown or stored.
func StripUserinfo(origin string) string {
	u, err := url.Parse(origin)
	if err != nil || u.User == nil || u.Host == "" {
		return origin
	}
	u.User = nil
	return u.String()
}

// Head returns the commit checked out in dir.
func (g *Git) Head(ctx context.Context, dir string) (string, error) {
	out, err := g.run(ctx, runOpts{dir: dir, timeout: LocalTimeout}, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}
