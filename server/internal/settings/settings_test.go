package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

type memStore map[string]any

func (m memStore) GetSetting(_ context.Context, key string, dst any) error {
	v, ok := m[key]
	if !ok {
		return store.ErrNotFound
	}
	*dst.(*string) = v.(string)
	return nil
}

func (m memStore) PutSetting(_ context.Context, key string, v any) error {
	m[key] = v
	return nil
}

type watcher struct {
	dirs []string
	err  error
}

func (w *watcher) SetDir(dir string) error {
	w.dirs = append(w.dirs, dir)
	return w.err
}

func TestLoadDefaultsAndStored(t *testing.T) {
	s, err := Load(context.Background(), memStore{}, "")
	if err != nil {
		t.Fatal(err)
	}
	def, _ := DefaultAppsDir()
	if s.AppsDir() != def || filepath.Base(def) != "apps" {
		t.Fatalf("default %s", s.AppsDir())
	}
	s, _ = Load(context.Background(), memStore{store.SettingAppsDir: "/x"}, "/ignored")
	if got, _ := s.Get(context.Background()); got.AppsDir != "/x" {
		t.Fatalf("stored %s", got.AppsDir)
	}
	given := filepath.Join(t.TempDir(), "Connector")
	s, err = Load(context.Background(), memStore{}, given)
	if err != nil || s.AppsDir() != given {
		t.Fatalf("given default %s %v", s.AppsDir(), err)
	}
	if _, err = Load(context.Background(), memStore{}, "relative"); err == nil {
		t.Fatal("a relative default must be refused")
	}
}

func TestPutValidatesSwitchesAndStores(t *testing.T) {
	ctx := context.Background()
	st := memStore{}
	s, _ := Load(ctx, st, "")
	w := &watcher{}
	s.SetWatcher(w)

	dir := filepath.Join(t.TempDir(), "apps")
	got, err := s.Put(ctx, gen.Settings{AppsDir: "  " + dir + "  "})
	if err != nil || got.AppsDir != dir || st[store.SettingAppsDir] != dir || len(w.dirs) != 1 {
		t.Fatalf("%v %v %v %v", got, err, st, w.dirs)
	}
	if _, err := s.Put(ctx, gen.Settings{AppsDir: dir}); err != nil || len(w.dirs) != 1 {
		t.Fatal("same folder must not rescan")
	}

	file := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(file, nil, 0o600)
	for _, bad := range []string{"", "relative/path", file, "a\x00b"} {
		_, err := s.Put(ctx, gen.Settings{AppsDir: bad})
		var inv *InvalidError
		if !errors.As(err, &inv) || !errors.Is(err, ErrInvalid) || inv.Field != "appsDir" || inv.Error() == "" {
			t.Errorf("%q: %v", bad, err)
		}
	}

	w.err = errors.New("watch failed")
	if _, err := s.Put(ctx, gen.Settings{AppsDir: filepath.Join(dir, "other")}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if s.AppsDir() != dir {
		t.Fatal("failed switch changed the folder")
	}
}

func TestCleanAppsDirExpandsHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	for in, want := range map[string]string{"~": home, "~/HomeBase/apps": filepath.Join(home, "HomeBase", "apps")} {
		if got, err := CleanAppsDir(in); err != nil || got != want {
			t.Errorf("%s: %s %v", in, got, err)
		}
	}
}
