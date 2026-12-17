package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// absPath returns an absolute path for the running OS from slash-separated elements: it is
// rooted at the temp directory's volume, so filepath.IsAbs accepts it on Windows too.
func absPath(elem ...string) string {
	root := filepath.VolumeName(os.TempDir()) + string(filepath.Separator)
	return filepath.Join(append([]string{root}, elem...)...)
}

var testItem = Item{Program: absPath("opt", "homebase", "homebase"), Args: []string{"--no-browser"}}

func TestManagerLifecycle(t *testing.T) {
	home := t.TempDir()
	cfg := t.TempDir()
	cases := []struct {
		name string
		b    backend
		path string
	}{
		{"plist", newPlistBackend(home), filepath.Join(home, "Library", "LaunchAgents", "io.github.atp-minto.homebase.plist")},
		{"desktop", newDesktopBackend(cfg), filepath.Join(cfg, "autostart", "homebase.desktop")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newManager(testItem, c.b)
			if !m.Supported() {
				t.Fatal("not supported")
			}
			if st, err := m.Status(); err != nil || st != (Status{Supported: true}) {
				t.Fatalf("before: %+v %v", st, err)
			}
			if err := m.Disable(); err != nil {
				t.Fatalf("disable of nothing: %v", err)
			}
			if err := m.Enable(); err != nil {
				t.Fatal(err)
			}
			if st, err := m.Status(); err != nil || st != (Status{Supported: true, Enabled: true, Current: true}) {
				t.Fatalf("after enable: %+v %v", st, err)
			}
			info, err := os.Stat(c.path)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
				t.Errorf("mode %v", info.Mode().Perm())
			}
			if dir, _ := os.Stat(filepath.Dir(c.path)); runtime.GOOS != "windows" && dir.Mode().Perm() != 0o755 {
				t.Errorf("dir mode %v", dir.Mode().Perm())
			}
			if es, _ := os.ReadDir(filepath.Dir(c.path)); len(es) != 1 {
				t.Errorf("leftover files: %v", es)
			}

			moved := newManager(Item{Program: absPath("elsewhere", "homebase"), Args: testItem.Args}, c.b)
			if st, _ := moved.Status(); st != (Status{Supported: true, Enabled: true}) {
				t.Errorf("moved binary: %+v", st)
			}
			if err := moved.Enable(); err != nil {
				t.Fatal(err)
			}
			if st, _ := moved.Status(); !st.Current {
				t.Errorf("rewritten: %+v", st)
			}
			if st, _ := m.Status(); st.Current {
				t.Errorf("old item reported current: %+v", st)
			}

			if err := m.Disable(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(c.path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("file left: %v", err)
			}
		})
	}
}

func TestManagerErrors(t *testing.T) {
	m := newManager(testItem, nil)
	if st, err := m.Status(); err != nil || st != (Status{}) || m.Supported() {
		t.Errorf("unsupported: %+v %v", st, err)
	}
	if err := m.Enable(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("enable: %v", err)
	}
	if err := m.Disable(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("disable: %v", err)
	}

	dir := t.TempDir()
	if err := newManager(Item{Program: "relative"}, newDesktopBackend(dir)).Enable(); err == nil {
		t.Error("a relative program was written")
	}
	if _, err := os.Stat(filepath.Join(dir, "autostart")); err == nil {
		t.Error("an invalid item created files")
	}

	// A folder where the file belongs makes read, write and remove fail.
	b := newDesktopBackend(dir)
	if err := os.MkdirAll(filepath.Join(dir, "autostart", "homebase.desktop", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	bad := newManager(testItem, b)
	if _, err := bad.Status(); err == nil && runtime.GOOS != "windows" {
		t.Error("status read a folder")
	}
	if err := bad.Enable(); err == nil {
		t.Error("enable replaced a folder")
	}
	if err := bad.Disable(); err == nil {
		t.Error("disable removed a full folder")
	}

	// A file where the folder belongs.
	blocked := filepath.Join(t.TempDir(), "autostart")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := newManager(testItem, newDesktopBackend(filepath.Dir(blocked))).Enable(); err == nil {
		t.Error("enable under a file")
	}
}
