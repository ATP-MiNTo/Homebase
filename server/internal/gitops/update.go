package gitops

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/ATP-MiNTo/HomeBase/server/internal/update"
)

// noAccess are stderr fragments of a fetch refused for lack of access, as opposed to a network
// failure.
var noAccess = []string{
	"authentication failed", "repository not found", "permission denied", "could not read username",
	"could not read password", "terminal prompts disabled", "the requested url returned error: 403",
	"the requested url returned error: 401", "access denied", "host key verification failed",
}

// classifyFetch maps a failed fetch to offline or no access.
func classifyFetch(err error) update.FetchResult {
	var ge *Error
	if errors.As(err, &ge) {
		msg := strings.ToLower(ge.Stderr)
		for _, s := range noAccess {
			if strings.Contains(msg, s) {
				return update.FetchNoAccess
			}
		}
	}
	return update.FetchOffline
}

// Fetch runs `git fetch --no-tags origin <branch>`. The signed-in token is offered only to an
// https://github.com origin. A failure is reported as a FetchResult, with the error for the log.
func (g *Git) Fetch(ctx context.Context, dir, origin, branch string) (update.FetchResult, error) {
	_, err := g.run(ctx, runOpts{dir: dir, timeout: NetworkTimeout, withAuth: IsGitHubHTTPS(origin)},
		"fetch", "--no-tags", "origin", "--", branch)
	if err != nil {
		return classifyFetch(err), err
	}
	return update.FetchOK, nil
}

// State reads the facts of TECH_SPEC 7.1 for target. Fetch and RollbackCommit are left for the
// caller.
func (g *Git) State(ctx context.Context, dir, target string) (update.State, error) {
	s := update.State{Target: target}
	o := runOpts{dir: dir, timeout: LocalTimeout}
	// One status call gives the head commit, the branch and the changes (TECH_SPEC 7.1 reads them
	// with three commands); rev-list then counts against origin/<target>.
	out, err := g.run(ctx, o, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=normal")
	if err != nil {
		return s, err
	}
	s.Clean = true
	for rec := range strings.SplitSeq(out, "\x00") {
		switch {
		case rec == "":
		case strings.HasPrefix(rec, "# branch.oid "):
			s.Head = strings.TrimPrefix(rec, "# branch.oid ")
		case strings.HasPrefix(rec, "# branch.head "):
			if b := strings.TrimPrefix(rec, "# branch.head "); b != "(detached)" {
				s.Branch = b
			}
		case strings.HasPrefix(rec, "# "):
		default:
			s.Clean = false
		}
	}
	if s.Head == "" || s.Head == "(initial)" {
		return s, errors.New("the clone has no commit")
	}
	out, err = g.run(ctx, o, "rev-list", "--left-right", "--count", "HEAD...refs/remotes/origin/"+target, "--")
	if err != nil {
		return s, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return s, errors.New("unexpected rev-list output: " + out)
	}
	s.Ahead, _ = strconv.Atoi(f[0])
	s.Behind, _ = strconv.Atoi(f[1])
	return s, nil
}

// Clean reports whether the working tree has no changes, untracked files included.
func (g *Git) Clean(ctx context.Context, dir string) (bool, error) {
	out, err := g.run(ctx, runOpts{dir: dir, timeout: LocalTimeout}, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	return out == "", err
}

// FastForward moves the branch to origin/<branch>, only if that is a fast-forward.
func (g *Git) FastForward(ctx context.Context, dir, branch string) error {
	_, err := g.run(ctx, runOpts{dir: dir, timeout: LocalTimeout}, "merge", "--ff-only", "refs/remotes/origin/"+branch)
	return err
}

// Checkout switches to branch. It is the only branch change HomeBase makes.
func (g *Git) Checkout(ctx context.Context, dir, branch string) error {
	_, err := g.run(ctx, runOpts{dir: dir, timeout: LocalTimeout}, "checkout", "--no-guess", branch, "--")
	return err
}

// CheckoutDetach checks out commit with a detached HEAD, for "Run last working version".
func (g *Git) CheckoutDetach(ctx context.Context, dir, commit string) error {
	_, err := g.run(ctx, runOpts{dir: dir, timeout: LocalTimeout}, "checkout", "--detach", commit, "--")
	return err
}

// Clone clones a GitHub repository into dest over HTTPS (TECH_SPEC 7.6), with the signed-in token
// offered through askpass. progress receives git's progress lines. dest must not exist.
func (g *Git) Clone(ctx context.Context, owner, repo, dest string, progress func(line string)) error {
	base := g.CloneBase
	if base == "" {
		base = "https://github.com/"
	}
	origin := base + owner + "/" + repo + ".git"
	_, err := g.run(ctx, runOpts{timeout: NetworkTimeout, withAuth: IsGitHubHTTPS(origin), stdout: progress},
		"clone", "--no-tags", "--progress", "--", origin, dest)
	return err
}
