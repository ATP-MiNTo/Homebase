// Package tools detects the versions of the tools apps may require and checks a manifest's
// requires against them. Each tool runs at most once per HomeBase run unless a check fails.
package tools

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
)

// Known tools, their version command and install page.
var known = map[string]struct {
	args    []string
	install string
}{
	"git":  {[]string{"--version"}, "https://git-scm.com/downloads"},
	"go":   {[]string{"version"}, "https://go.dev/dl/"},
	"node": {[]string{"--version"}, "https://nodejs.org/en/download"},
	"pnpm": {[]string{"--version"}, "https://pnpm.io/installation"},
}

// Codes of a failed check.
const (
	CodeMissing = "tool_missing"
	CodeTooOld  = "tool_too_old"
)

// Error is a failed requires check.
type Error struct {
	Code       string
	Tool       string
	Need       manifest.Version
	Found      string // "" when missing
	InstallURL string
}

func (e *Error) Error() string {
	if e.Code == CodeMissing {
		return fmt.Sprintf("%s %s or newer is needed but was not found; install it from %s", e.Tool, e.Need, e.InstallURL)
	}
	return fmt.Sprintf("%s %s or newer is needed, found %s; update it from %s", e.Tool, e.Need, e.Found, e.InstallURL)
}

// Info is one detected tool.
type Info struct {
	Name       string
	Version    string // "" when not found
	InstallURL string
}

// Runner runs a tool and returns its output.
type Runner func(ctx context.Context, name string, args ...string) (string, error)

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // fixed tool names and arguments
	return string(out), err
}

type entry struct {
	version manifest.Version
	found   bool
	raw     string
}

// Checker caches tool versions.
type Checker struct {
	run Runner

	mu    sync.Mutex
	cache map[string]entry
}

// New returns a checker; a nil runner runs the real tools.
func New(r Runner) *Checker {
	if r == nil {
		r = run
	}
	return &Checker{run: r, cache: map[string]entry{}}
}

func (c *Checker) detect(ctx context.Context, name string, fresh bool) entry {
	c.mu.Lock()
	e, ok := c.cache[name]
	c.mu.Unlock()
	if ok && !fresh {
		return e
	}
	k := known[name]
	out, err := c.run(ctx, name, k.args...)
	e = entry{}
	if err == nil {
		if v, ok := manifest.FindVersion(out); ok {
			e = entry{version: v, found: true, raw: v.String()}
		}
	}
	c.mu.Lock()
	c.cache[name] = e
	c.mu.Unlock()
	return e
}

// Check verifies every requirement. A failing tool is detected again once before failing, so an
// install made while HomeBase runs is seen.
func (c *Checker) Check(ctx context.Context, reqs []manifest.Requirement) error {
	for _, r := range reqs {
		e := c.detect(ctx, r.Tool, false)
		if !e.found || !e.version.AtLeast(r.Version) {
			e = c.detect(ctx, r.Tool, true)
		}
		k := known[r.Tool]
		switch {
		case !e.found:
			return &Error{Code: CodeMissing, Tool: r.Tool, Need: r.Version, InstallURL: k.install}
		case !e.version.AtLeast(r.Version):
			return &Error{Code: CodeTooOld, Tool: r.Tool, Need: r.Version, Found: e.raw, InstallURL: k.install}
		}
	}
	return nil
}

// List detects every known tool (cached) and returns them by name.
func (c *Checker) List(ctx context.Context) []Info {
	names := make([]string, 0, len(known))
	for n := range known {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Info, 0, len(names))
	for _, n := range names {
		e := c.detect(ctx, n, false)
		out = append(out, Info{Name: n, Version: e.raw, InstallURL: known[n].install})
	}
	return out
}
