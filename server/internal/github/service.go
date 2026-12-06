package github

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// CacheTTL is how long the repository list is kept: opening Add from GitHub twice within it makes
// no call.
const CacheTTL = 5 * time.Minute

// Errors of the Add from GitHub service.
var (
	ErrBusy         = errors.New("another clone is running")
	ErrFolderExists = errors.New("a folder with this name already exists in the apps folder")
	ErrInvalidName  = errors.New("this repository name cannot be a folder name")
)

// Tokens is the signed-in GitHub account (package auth).
type Tokens interface {
	// Access returns a usable token and its method ("app" or "pat").
	Access(ctx context.Context) (token, method string, err error)
	MarkRejected()
}

// Cloner runs git clone (package gitops).
type Cloner interface {
	Clone(ctx context.Context, owner, repo, dest string, progress func(line string)) error
}

// Publisher sends clone progress to the page.
type Publisher interface {
	Publish(event string, data any) error
}

// CloneEvent is the SSE `clone` payload.
type CloneEvent struct {
	Line   string `json:"line,omitempty"`
	Done   bool   `json:"done,omitempty"`
	Error  string `json:"error,omitempty"`
	Folder string `json:"folder,omitempty"`
}

// ServiceConfig wires the service.
type ServiceConfig struct {
	API     *Client
	Tokens  Tokens
	Git     Cloner
	Publish Publisher
	// AppsDir returns the current apps folder.
	AppsDir func() string
	// TempDir is the folder name inside the apps folder that discovery ignores.
	TempDir string
	Clock   func() time.Time
	Log     *slog.Logger
	// Event is the SSE event name for clone progress.
	Event string
	// Base ends every clone when HomeBase shuts down.
	Base context.Context
}

// Service lists repositories with a five minute cache and clones one at a time.
type Service struct {
	cfg ServiceConfig

	listMu  sync.Mutex // held while listing, so two opens make one set of calls
	cached  []Repo
	cacheAt time.Time

	cloneMu sync.Mutex
	cloning bool
	wg      sync.WaitGroup
}

// NewService returns the service.
func NewService(cfg ServiceConfig) *Service {
	if cfg.Base == nil {
		cfg.Base = context.Background()
	}
	return &Service{cfg: cfg}
}

// Forget drops the cached list, after a sign-in, a new token or a sign-out.
func (s *Service) Forget() {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	s.cached, s.cacheAt = nil, time.Time{}
}

// Repos returns the repositories whose owner or name contains q, ignoring case. The full list is
// fetched at most once per CacheTTL unless refresh is set. A rejected token is marked so the page
// asks for a new sign-in, and ErrBadCredentials is returned.
func (s *Service) Repos(ctx context.Context, q string, refresh bool) ([]Repo, error) {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	if refresh || s.cached == nil || s.cfg.Clock().Sub(s.cacheAt) >= CacheTTL {
		token, method, err := s.cfg.Tokens.Access(ctx)
		if err != nil {
			return nil, err
		}
		var list []Repo
		if method == "app" {
			list, err = s.cfg.API.AppRepos(ctx, token)
		} else {
			list, err = s.cfg.API.UserRepos(ctx, token)
		}
		if errors.Is(err, ErrBadCredentials) {
			s.cfg.Tokens.MarkRejected()
		}
		if err != nil {
			return nil, err
		}
		s.cached, s.cacheAt = sortUnique(list), s.cfg.Clock()
	}
	return filter(s.cached, q), nil
}

func sortUnique(list []Repo) []Repo {
	slices.SortFunc(list, func(a, b Repo) int {
		if c := strings.Compare(strings.ToLower(a.Owner), strings.ToLower(b.Owner)); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return slices.CompactFunc(list, func(a, b Repo) bool {
		return strings.EqualFold(a.Owner, b.Owner) && strings.EqualFold(a.Name, b.Name)
	})
}

func filter(list []Repo, q string) []Repo {
	q = strings.ToLower(strings.TrimSpace(q))
	out := make([]Repo, 0, len(list))
	for _, r := range list {
		if q == "" || strings.Contains(strings.ToLower(r.Owner+"/"+r.Name), q) {
			out = append(out, r)
		}
	}
	return out
}

// Clone starts cloning owner/repo into the apps folder and returns at once; progress and the
// result arrive as clone events. The clone goes to a temporary folder that discovery ignores and is
// renamed into place only when it succeeded, so a failure leaves nothing behind.
func (s *Service) Clone(owner, repo string) error {
	if repo == "" || strings.HasPrefix(repo, ".") || strings.HasSuffix(repo, ".") || strings.ContainsAny(repo, `/\`) ||
		reserved(repo) {
		return ErrInvalidName
	}
	dir := s.cfg.AppsDir()
	dest := filepath.Join(dir, repo)
	if _, err := os.Lstat(dest); err == nil {
		return ErrFolderExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	s.cloneMu.Lock()
	if s.cloning {
		s.cloneMu.Unlock()
		return ErrBusy
	}
	s.cloning = true
	s.cloneMu.Unlock()

	b := make([]byte, 8)
	_, _ = rand.Read(b)
	tmpRoot := filepath.Join(dir, s.cfg.TempDir)
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		s.done()
		return err
	}
	tmp := filepath.Join(tmpRoot, hex.EncodeToString(b))
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.done()
		s.run(owner, repo, tmp, dest)
	}()
	return nil
}

// reserved reports a name Windows keeps for devices (CON, NUL, COM1, ...), with or without an
// extension, which cannot be a folder there.
func reserved(name string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
		base[3] >= '1' && base[3] <= '9'
}

func (s *Service) done() {
	s.cloneMu.Lock()
	s.cloning = false
	s.cloneMu.Unlock()
}

func (s *Service) publish(e CloneEvent) {
	_ = s.cfg.Publish.Publish(s.cfg.Event, e)
}

func (s *Service) run(owner, repo, tmp, dest string) {
	var last time.Time
	var phase string
	progress := func(line string) {
		// git rewrites its progress many times a second: send a line when the phase changes or
		// at most ten times a second.
		p, _, _ := strings.Cut(line, ":")
		now := s.cfg.Clock()
		if p == phase && now.Sub(last) < 100*time.Millisecond {
			return
		}
		phase, last = p, now
		s.publish(CloneEvent{Line: line})
	}
	err := s.cfg.Git.Clone(s.cfg.Base, owner, repo, tmp, progress)
	if err == nil {
		if _, serr := os.Lstat(dest); serr == nil {
			err = ErrFolderExists
		} else {
			err = os.Rename(tmp, dest)
		}
	}
	if err != nil {
		if rerr := os.RemoveAll(tmp); rerr != nil {
			s.cfg.Log.Warn("remove failed clone", "dir", tmp, "err", rerr)
		}
		s.cfg.Log.Warn("clone failed", "owner", owner, "repo", repo, "err", err)
		s.publish(CloneEvent{Done: true, Error: cloneMessage(err)})
		return
	}
	s.cfg.Log.Info("cloned", "owner", owner, "repo", repo)
	s.publish(CloneEvent{Done: true, Folder: repo})
}

// cloneMessage is the reason shown on the page: git's last line, not the whole command.
func cloneMessage(err error) string {
	if errors.Is(err, ErrFolderExists) {
		return ErrFolderExists.Error()
	}
	var se interface{ StderrText() string }
	if errors.As(err, &se) {
		lines := strings.FieldsFunc(se.StderrText(), func(r rune) bool { return r == '\n' || r == '\r' })
		for i := len(lines) - 1; i >= 0; i-- {
			if l := strings.TrimSpace(lines[i]); l != "" {
				return "The clone failed: " + l
			}
		}
	}
	return "The clone failed."
}

// Wait waits for a running clone to end, at shutdown.
func (s *Service) Wait() { s.wg.Wait() }
