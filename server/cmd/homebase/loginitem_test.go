package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestLoginItem(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "real", "homebase")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(bin)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(bin, link); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		link = bin
	}
	home, _ := os.UserHomeDir()
	defHome, _ := expandHome(defaultDataDir)

	cases := []struct {
		name string
		o    options
		args []string
	}{
		{"defaults", options{dataDir: defaultDataDir}, []string{"--no-browser"}},
		{"default dir spelled out", options{dataDir: defHome}, []string{"--no-browser"}},
		{"tray and browser flags are not kept", options{dataDir: defaultDataDir, noBrowser: false, noTray: true}, []string{"--no-browser"}},
		{"data dir", options{dataDir: filepath.Join(dir, "data")}, []string{"--no-browser", "--data-dir", filepath.Join(dir, "data")}},
		{"apps dir", options{dataDir: defaultDataDir, appsDir: filepath.Join(dir, "apps")}, []string{"--no-browser", "--apps-dir", filepath.Join(dir, "apps")}},
		{"home in apps dir", options{dataDir: defaultDataDir, appsDir: "~/apps"}, []string{"--no-browser", "--apps-dir", filepath.Join(home, "apps")}},
		{"both", options{dataDir: filepath.Join(dir, "d"), appsDir: filepath.Join(dir, "a")},
			[]string{"--no-browser", "--data-dir", filepath.Join(dir, "d"), "--apps-dir", filepath.Join(dir, "a")}},
	}
	for _, c := range cases {
		item, err := loginItem(c.o, func() (string, error) { return link, nil }, "/opt/homebrew/bin:/usr/bin")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if item.Path != "/opt/homebrew/bin:/usr/bin" {
			t.Errorf("%s: path %q", c.name, item.Path)
		}
		if item.Program != want || !reflect.DeepEqual(item.Args, c.args) {
			t.Errorf("%s: %+v, want %s %q", c.name, item, want, c.args)
		}
	}
}

func TestLoginItemRelativeDirs(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "homebase")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	item, err := loginItem(options{dataDir: "rel-data", appsDir: filepath.Join("..", "rel-apps")},
		func() (string, error) { return bin, nil }, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--no-browser", "--data-dir", filepath.Join(wd, "rel-data"), "--apps-dir", filepath.Join(filepath.Dir(wd), "rel-apps")}
	if !reflect.DeepEqual(item.Args, want) {
		t.Errorf("%q, want %q", item.Args, want)
	}
	for _, a := range item.Args[1:] {
		if a[0] != '-' && !filepath.IsAbs(a) {
			t.Errorf("%q is not absolute", a)
		}
	}
}

func TestLoginItemErrors(t *testing.T) {
	if _, err := loginItem(options{dataDir: "x"}, func() (string, error) { return "", errors.New("no") }, ""); err == nil {
		t.Error("executable error ignored")
	}
	if _, err := loginItem(options{dataDir: "x"}, func() (string, error) { return filepath.Join(t.TempDir(), "gone"), nil }, ""); err == nil {
		t.Error("missing binary accepted")
	}
}
