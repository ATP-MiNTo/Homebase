//go:build linux

package autostart

import (
	"os"
	"path/filepath"
)

// systemBackend uses $XDG_CONFIG_HOME/autostart, and ~/.config/autostart when it is unset or not
// an absolute path, as the XDG Base Directory specification says.
func systemBackend() backend {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".config")
	}
	return newDesktopBackend(dir)
}
