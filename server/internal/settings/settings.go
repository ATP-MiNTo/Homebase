// Package settings reads and changes HomeBase's settings. Changing the apps folder rescans it.
package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

// ErrInvalid is returned for a setting value that cannot be used.
var ErrInvalid = errors.New("invalid setting")

// InvalidError says which field is wrong and why.
type InvalidError struct {
	Field, Reason string
}

func (e *InvalidError) Error() string { return e.Field + ": " + e.Reason }

// Unwrap lets errors.Is match ErrInvalid.
func (e *InvalidError) Unwrap() error { return ErrInvalid }

// Store keeps settings.
type Store interface {
	GetSetting(ctx context.Context, key string, dst any) error
	PutSetting(ctx context.Context, key string, v any) error
}

// Watcher is the apps folder watcher.
type Watcher interface {
	SetDir(dir string) error
}

// Service holds the settings in memory after the first read.
type Service struct {
	store   Store
	watcher Watcher

	mu      sync.Mutex
	appsDir string
}

// DefaultAppsDir is ~/HomeBase/apps.
func DefaultAppsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "HomeBase", "apps"), nil
}

// Load reads the settings once. A missing apps folder setting gives def, or DefaultAppsDir when
// def is empty. The start scripts pass the repository's Connector folder as def.
func Load(ctx context.Context, st Store, def string) (*Service, error) {
	var dir string
	err := st.GetSetting(ctx, store.SettingAppsDir, &dir)
	if errors.Is(err, store.ErrNotFound) || (err == nil && dir == "") {
		if def != "" {
			dir, err = CleanAppsDir(def)
		} else {
			dir, err = DefaultAppsDir()
		}
	}
	if err != nil {
		return nil, err
	}
	return &Service{store: st, appsDir: dir}, nil
}

// SetWatcher connects the apps folder watcher, which is created after the settings are read.
func (s *Service) SetWatcher(w Watcher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watcher = w
}

// AppsDir is the apps folder.
func (s *Service) AppsDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appsDir
}

// Get returns the settings.
func (s *Service) Get(context.Context) (gen.Settings, error) {
	return gen.Settings{AppsDir: s.AppsDir()}, nil
}

// CleanAppsDir checks and cleans a new apps folder: an absolute path, "~" expanded, not a file.
func CleanAppsDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, dir[1:])
	}
	if dir == "" || strings.ContainsRune(dir, 0) || !filepath.IsAbs(dir) {
		return "", &InvalidError{Field: "appsDir", Reason: "use a full path, such as ~/HomeBase/apps"}
	}
	dir = filepath.Clean(dir)
	if fi, err := os.Stat(dir); err == nil && !fi.IsDir() {
		return "", &InvalidError{Field: "appsDir", Reason: "this path is a file, not a folder"}
	}
	return dir, nil
}

// Put changes the settings. A new apps folder is created when missing, then scanned.
func (s *Service) Put(ctx context.Context, in gen.Settings) (gen.Settings, error) {
	dir, err := CleanAppsDir(in.AppsDir)
	if err != nil {
		return gen.Settings{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if dir == s.appsDir {
		return gen.Settings{AppsDir: dir}, nil
	}
	if s.watcher != nil {
		if err := s.watcher.SetDir(dir); err != nil {
			return gen.Settings{}, &InvalidError{Field: "appsDir", Reason: "the folder cannot be created or watched"}
		}
	}
	if err := s.store.PutSetting(ctx, store.SettingAppsDir, dir); err != nil {
		return gen.Settings{}, err
	}
	s.appsDir = dir
	return gen.Settings{AppsDir: dir}, nil
}
