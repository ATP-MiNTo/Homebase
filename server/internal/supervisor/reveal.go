package supervisor

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
)

// RevealCommand is the file manager command that shows dir, without a shell.
func RevealCommand(goos, dir string) (*exec.Cmd, error) {
	switch goos {
	case "darwin":
		return exec.Command("open", dir), nil //nolint:gosec // fixed binary, folder from the apps list
	case "linux":
		return exec.Command("xdg-open", dir), nil //nolint:gosec // fixed binary, folder from the apps list
	case "windows":
		return exec.Command("explorer.exe", dir), nil //nolint:gosec // fixed binary, folder from the apps list
	}
	return nil, fmt.Errorf("opening a folder is not supported on %s", goos)
}

// Reveal opens the app's folder in the file manager.
func (m *Manager) Reveal(_ context.Context, id string) error {
	m.mu.Lock()
	a, err := m.find(id)
	var dir string
	if err == nil {
		dir = filepath.Join(m.appsDir, a.entry.Folder)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	cmd, err := RevealCommand(m.cfg.GOOS, dir)
	if err != nil {
		return err
	}
	if m.cfg.Run != nil {
		return m.cfg.Run(cmd)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// explorer.exe exits with 1 even when it worked, so the exit code is not checked.
	go func() { _ = cmd.Wait() }()
	return nil
}
