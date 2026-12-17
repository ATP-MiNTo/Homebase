package logging

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// FileName is the log file in the data directory's logs folder.
const FileName = "homebase.log"

// MaxFileSize is the size at which the log file is rotated.
const MaxFileSize = 5 << 20

// File is a log file with mode 0600 that keeps one older copy. When a write would take it past
// its cap, and when it is opened already at the cap, the file moves to <name>.1 over any older
// copy and a new one starts. A line is never split across the two files.
type File struct {
	path string
	max  int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

// OpenFile opens path for appending, creating its folder with mode 0700 and the file with mode
// 0600. A file that is already at limit bytes is rotated first.
func OpenFile(path string, limit int64) (*File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	l := &File{path: path, max: limit}
	if fi, err := os.Stat(path); err == nil && fi.Size() >= limit {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *File) open() error {
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	// An older HomeBase or the user may have left a file that others can read.
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			return err
		}
	}
	l.f, l.size = f, fi.Size()
	return nil
}

// Write appends p, rotating first when p would not fit.
func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return 0, os.ErrClosed
	}
	if l.size > 0 && l.size+int64(len(p)) > l.max {
		if err := l.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// rotate closes the file before the rename, which Windows refuses for an open file.
func (l *File) rotate() error {
	err := l.f.Close()
	l.f = nil
	if err != nil {
		return err
	}
	if err := os.Rename(l.path, l.path+".1"); err != nil {
		return err
	}
	return l.open()
}

// Close closes the file. Writes after it fail.
func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

type tee []io.Writer

// Tee returns a writer that writes to every w, and goes on when one fails: a GUI process on
// Windows has no usable standard output, and its log file must still get the line. It returns the
// first error.
func Tee(ws ...io.Writer) io.Writer { return tee(ws) }

func (t tee) Write(p []byte) (int, error) {
	var first error
	for _, w := range t {
		if n, err := w.Write(p); err != nil && first == nil {
			first = err
		} else if err == nil && n < len(p) && first == nil {
			first = io.ErrShortWrite
		}
	}
	return len(p), first
}
