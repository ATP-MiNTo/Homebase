package autostart

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// fileBackend keeps the login item in one file: a LaunchAgent plist or an autostart entry.
type fileBackend struct {
	path   string
	format func(Item) string
}

func (f fileBackend) render(i Item) string { return f.format(i) }

func (f fileBackend) read() (string, bool, error) {
	b, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(b), true, nil
}

// write replaces the file in one step: a temporary file in the same folder, then a rename.
func (f fileBackend) write(content string) error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // a shared config folder, 0755 like the system's own
		return err
	}
	tmp, err := os.CreateTemp(dir, ".homebase-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.WriteString(content)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o644) //nolint:gosec // launchd and the desktop must read the entry; it holds no secret
	}
	if err == nil {
		err = os.Rename(name, f.path)
	}
	if err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("write login item: %w", err)
	}
	return nil
}

func (f fileBackend) remove() error {
	if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// newPlistBackend keeps a LaunchAgent in home/Library/LaunchAgents. It does not call launchctl:
// macOS runs the agent at the next login.
func newPlistBackend(home string) backend {
	return fileBackend{path: filepath.Join(home, "Library", "LaunchAgents", Label+".plist"), format: RenderPlist}
}

// newDesktopBackend keeps an autostart entry in configDir/autostart.
func newDesktopBackend(configDir string) backend {
	return fileBackend{path: filepath.Join(configDir, "autostart", DesktopFileName), format: RenderDesktop}
}
