//go:build linux

package autostart

import (
	"path/filepath"
	"testing"
)

func TestSystemBackendLinux(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	m := New(testItem)
	if !m.Supported() {
		t.Fatal("unsupported")
	}
	if err := m.Enable(); err != nil {
		t.Fatal(err)
	}
	if got := m.b.(fileBackend).path; got != filepath.Join(cfg, "autostart", "homebase.desktop") {
		t.Errorf("path %s", got)
	}
	if err := m.Disable(); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "relative/dir")
	if got := New(testItem).b.(fileBackend).path; got != filepath.Join(home, ".config", "autostart", "homebase.desktop") {
		t.Errorf("default path %s", got)
	}
}
