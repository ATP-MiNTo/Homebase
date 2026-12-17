package main

import (
	"fmt"
	"path/filepath"

	"github.com/ATP-MiNTo/HomeBase/server/internal/autostart"
)

// loginItem is the command a sign-in runs: this binary, started in the tray with no browser, and
// the data and apps folders this process was started with. It never carries --no-tray or a flag
// of the e2e build. path is the PATH of this process; the macOS LaunchAgent carries it, because
// launchd starts agents with a minimal one. It is read by the caller, so this stays testable.
func loginItem(o options, exe func() (string, error), path string) (autostart.Item, error) {
	bin, err := exe()
	if err != nil {
		return autostart.Item{}, fmt.Errorf("find the HomeBase binary: %w", err)
	}
	if bin, err = filepath.EvalSymlinks(bin); err != nil {
		return autostart.Item{}, fmt.Errorf("resolve the HomeBase binary: %w", err)
	}
	if bin, err = filepath.Abs(bin); err != nil {
		return autostart.Item{}, fmt.Errorf("resolve the HomeBase binary: %w", err)
	}
	args := []string{"--no-browser"}
	dir, err := expandHome(o.dataDir)
	if err != nil {
		return autostart.Item{}, fmt.Errorf("resolve data dir: %w", err)
	}
	def, err := expandHome(defaultDataDir)
	if err != nil {
		return autostart.Item{}, fmt.Errorf("resolve data dir: %w", err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return autostart.Item{}, fmt.Errorf("resolve data dir: %w", err)
	}
	if dir != def {
		args = append(args, "--data-dir", dir)
	}
	if o.appsDir != "" {
		apps, err := expandHome(o.appsDir)
		if err != nil {
			return autostart.Item{}, fmt.Errorf("resolve apps dir: %w", err)
		}
		if apps, err = filepath.Abs(apps); err != nil {
			return autostart.Item{}, fmt.Errorf("resolve apps dir: %w", err)
		}
		args = append(args, "--apps-dir", apps)
	}
	return autostart.Item{Program: bin, Args: args, Path: path}, nil
}
