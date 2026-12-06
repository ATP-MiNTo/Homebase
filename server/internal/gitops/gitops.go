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
	// Askpass is the path of the homebase binary, which answers git's prompts through its
	// git-askpass mode. Empty disables token use.
	Askpass string
	// Token returns the GitHub token when signed in, or "".
	Token func(ctx context.Context) string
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
	withAuth bool
	stdout   func(line string) // streams stderr progress lines when set
}

func (g *Git) exe() string {
	if g.Exe != "" {
		return g.Exe
	}
	return "git"
}

func (g *Git) run(ctx context.Context, o runOpts, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	full := make([]string, 0, len(args)+6)
	env := Env(os.Environ())
	if o.withAuth && g.Askpass != "" && g.Token != nil {
		if tok := g.Token(ctx); tok != "" {
			// An empty helper list means no helper saves the token, and askpass answers the prompt.
			full = append(full, "-c", "credential.helper=")
			env = append(env, "GIT_ASKPASS="+g.Askpass, TokenEnv+"="+tok)
		}
	}
	if o.dir != "" {
		full = append(full, "-C", o.dir)
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, g.exe(), full...) //nolint:gosec // fixed program, arguments built by this package
	cmd.Env = env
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

// Origin returns the URL of remote origin, or "" when there is none.
func (g *Git) Origin(ctx context.Context, dir string) (string, error) {
	out, err := g.run(ctx, runOpts{dir: dir, timeout: LocalTimeout}, "config", "--get", "remote.origin.url")
	if err != nil {
		var ge *Error
		var exit *exec.ExitError
		if errors.As(err, &ge) && errors.As(ge.Err, &exit) && exit.ExitCode() == 1 {
			return "", nil // key not set
		}
		return "", err
	}
	return StripUserinfo(strings.TrimSpace(out)), nil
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
