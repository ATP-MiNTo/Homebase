package supervisor

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/ATP-MiNTo/HomeBase/server/internal/logging"
)

// Log limits.
const (
	KeepLines    = 5000
	MaxLineBytes = 8 << 10
	MaxLogFile   = 5 << 20
	LastLines    = 50
	cutMark      = " [line cut]"
	fileFullMark = "[log file limit reached; later lines are only in the page]"
)

// logBuffer holds the lines of an app's current or last run: a ring in memory, last.log on disk
// and the lines not yet sent over SSE.
type logBuffer struct {
	path string

	mu      sync.Mutex
	loaded  bool
	lines   []string // ring, oldest first after start
	start   int
	file    *os.File
	written int64
	pending []string
}

func newLogBuffer(path string) *logBuffer { return &logBuffer{path: path} }

// reset begins a new run: memory and file are emptied.
func (b *logBuffer) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeLocked()
	b.lines, b.start, b.pending, b.loaded, b.written = nil, 0, nil, true, 0
	if err := os.MkdirAll(filepath.Dir(b.path), 0o700); err == nil {
		b.file, _ = os.OpenFile(b.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // path under the data dir
	}
}

func (b *logBuffer) closeLocked() {
	if b.file != nil {
		_ = b.file.Close()
		b.file = nil
	}
}

// close ends writing to last.log for this run.
func (b *logBuffer) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeLocked()
}

// add stores one line, already cut and scrubbed.
func (b *logBuffer) add(line string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.lines) < KeepLines {
		b.lines = append(b.lines, line)
	} else {
		b.lines[b.start] = line
		b.start = (b.start + 1) % KeepLines
	}
	b.pending = append(b.pending, line)
	if len(b.pending) > KeepLines {
		b.pending = b.pending[len(b.pending)-KeepLines:]
	}
	if b.file != nil {
		if b.written+int64(len(line))+1 > MaxLogFile {
			_, _ = b.file.WriteString(fileFullMark + "\n")
			b.closeLocked()
			return
		}
		n, _ := b.file.WriteString(line + "\n")
		b.written += int64(n)
	}
}

// load reads the tail of last.log once, for an app not run since HomeBase started.
func (b *logBuffer) loadLocked() {
	if b.loaded {
		return
	}
	b.loaded = true
	f, err := os.Open(b.path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(io.LimitReader(f, MaxLogFile+1024))
	sc.Buffer(make([]byte, 0, 64<<10), MaxLineBytes+len(cutMark)+16)
	for sc.Scan() {
		if len(b.lines) < KeepLines {
			b.lines = append(b.lines, sc.Text())
		} else {
			b.lines[b.start] = sc.Text()
			b.start = (b.start + 1) % KeepLines
		}
	}
}

// all returns every kept line, oldest first.
func (b *logBuffer) all() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.allLocked()
}

// snapshot returns the kept lines without the unsent tail (pending is a suffix of the lines): the
// next flush sends that tail to every open panel, the new one included.
func (b *logBuffer) snapshot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	all := b.allLocked()
	return all[:len(all)-len(b.pending)]
}

func (b *logBuffer) allLocked() []string {
	b.loadLocked()
	out := make([]string, 0, len(b.lines))
	out = append(out, b.lines[b.start:]...)
	return append(out, b.lines[:b.start]...)
}

// tail returns the last n lines.
func (b *logBuffer) tail(n int) []string {
	all := b.all()
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all
}

// takePending returns and clears the lines not yet sent.
func (b *logBuffer) takePending() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pending
	b.pending = nil
	return p
}

// clear empties memory and last.log.
func (b *logBuffer) clear() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines, b.start, b.pending, b.loaded = nil, 0, nil, true
	if b.file != nil {
		if err := b.file.Truncate(0); err != nil {
			return err
		}
		_, err := b.file.Seek(0, io.SeekStart)
		b.written = 0
		return err
	}
	if err := os.Remove(b.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// lineSink splits a stream into lines, cuts long ones and scrubs tokens.
type lineSink struct {
	mu   sync.Mutex
	buf  []byte
	cut  bool
	emit func(string)
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if room := MaxLineBytes - len(s.buf); room > 0 {
			if len(chunk) > room {
				s.buf = append(s.buf, chunk[:room]...)
				s.cut = true
			} else {
				s.buf = append(s.buf, chunk...)
			}
		} else if len(chunk) > 0 {
			s.cut = true
		}
		if i < 0 {
			break
		}
		s.flushLocked()
		p = p[i+1:]
	}
	return n, nil
}

func (s *lineSink) flushLocked() {
	line := string(bytes.TrimRight(s.buf, "\r"))
	if s.cut {
		line += cutMark
	}
	s.buf, s.cut = s.buf[:0], false
	s.emit(logging.Scrub(line))
}

// Close emits a last line without a newline.
func (s *lineSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.buf) > 0 || s.cut {
		s.flushLocked()
	}
	return nil
}
