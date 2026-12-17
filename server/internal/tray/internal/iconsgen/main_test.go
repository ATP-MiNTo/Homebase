package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The committed icons are what the generator makes.
func TestCommittedIconsAreCurrent(t *testing.T) {
	dir := t.TempDir()
	if err := generate(dir); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 15 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, f := range files {
		want, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join("..", "..", "icons", f.Name()))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs from the generator's output; run go generate ./internal/tray", f.Name())
		}
	}
}
