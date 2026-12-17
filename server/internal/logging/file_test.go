package logging

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFileCreatesPrivateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "homebase.log")
	l, err := OpenFile(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Write([]byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
	if _, err := l.Write([]byte("x")); !errors.Is(err, os.ErrClosed) {
		t.Errorf("write after close: %v", err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		di, _ := os.Stat(filepath.Dir(path))
		if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
			t.Errorf("modes %v %v", fi.Mode().Perm(), di.Mode().Perm())
		}
	}
	l, err = OpenFile(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = l.Write([]byte("two\n"))
	_ = l.Close()
	if got := read(t, path); got != "one\ntwo\n" {
		t.Errorf("appended %q", got)
	}
}

func TestFileTightensMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes are not POSIX")
	}
	path := filepath.Join(t.TempDir(), "homebase.log")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenFile(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
}

func TestFileRotatesAtCap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "homebase.log")
	l, err := OpenFile(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, s := range []string{"aaaa\n", "bbbb\n", "cccc\n"} {
		if _, err := l.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(t, path); got != "cccc\n" {
		t.Errorf("current %q", got)
	}
	if got := read(t, path+".1"); got != "aaaa\nbbbb\n" {
		t.Errorf("rotated %q", got)
	}
	// A second rotation replaces the first copy.
	_, _ = l.Write([]byte("dddd\n"))
	_, _ = l.Write([]byte("eeee\n"))
	if got := read(t, path+".1"); got != "cccc\ndddd\n" {
		t.Errorf("rotated again %q", got)
	}
	if got := read(t, path); got != "eeee\n" {
		t.Errorf("current %q", got)
	}
	if es, _ := os.ReadDir(dir); len(es) != 2 {
		t.Errorf("more than one rotation kept: %v", es)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path + ".1"); fi.Mode().Perm() != 0o600 {
			t.Errorf("rotated mode %v", fi.Mode().Perm())
		}
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("new mode %v", fi.Mode().Perm())
		}
	}
}

func TestFileBigLineIntoEmptyFileDoesNotRotate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "homebase.log")
	l, _ := OpenFile(path, 4)
	defer l.Close()
	_, _ = l.Write([]byte("longer than the cap\n"))
	if _, err := os.Stat(path + ".1"); err == nil {
		t.Error("an empty file was rotated")
	}
}

func TestFileRotatesOnOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "homebase.log")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 10)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".1", []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := OpenFile(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = l.Write([]byte("new\n"))
	_ = l.Close()
	if got := read(t, path); got != "new\n" {
		t.Errorf("current %q", got)
	}
	if got := read(t, path+".1"); got != strings.Repeat("x", 10) {
		t.Errorf("rotated %q", got)
	}
	// Below the cap it appends.
	l, _ = OpenFile(path, 10)
	_, _ = l.Write([]byte("b\n"))
	_ = l.Close()
	if got := read(t, path); got != "new\nb\n" {
		t.Errorf("appended %q", got)
	}
}

func TestOpenFileErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	_ = os.WriteFile(file, nil, 0o600)
	if _, err := OpenFile(filepath.Join(file, "logs", "x.log"), 10); err == nil {
		t.Error("opened under a file")
	}
	if err := os.Mkdir(filepath.Join(dir, "d.log"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFile(filepath.Join(dir, "d.log"), 1<<30); err == nil {
		t.Error("opened a folder")
	}
}

func TestFileConcurrentWritesKeepLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "homebase.log")
	l, _ := OpenFile(path, 200)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_, _ = l.Write([]byte("0123456789\n"))
			}
		}()
	}
	wg.Wait()
	_ = l.Close()
	for _, p := range []string{path, path + ".1"} {
		for _, line := range strings.Split(strings.TrimSuffix(read(t, p), "\n"), "\n") {
			if line != "0123456789" {
				t.Fatalf("%s: broken line %q", p, line)
			}
		}
	}
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("invalid handle") }

func TestTeeWritesToTheRestWhenOneFails(t *testing.T) {
	var a, b bytes.Buffer
	n, err := Tee(&a, failing{}, &b).Write([]byte("line\n"))
	if err == nil || n != 5 || a.String() != "line\n" || b.String() != "line\n" {
		t.Fatalf("%d %v %q %q", n, err, &a, &b)
	}
	if _, err := Tee(&a, &b).Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
}
