package supervisor

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLineSinkSplitsCutsAndScrubs(t *testing.T) {
	var got []string
	s := &lineSink{emit: func(l string) { got = append(got, l) }}
	_, _ = s.Write([]byte("one\r\ntw"))
	_, _ = s.Write([]byte("o\n" + strings.Repeat("x", MaxLineBytes+10) + "\ntoken ghp_abcdefghijklmnopqrstuvwxyz0123456789\nlast"))
	_ = s.Close()
	if len(got) != 5 || got[0] != "one" || got[1] != "two" || !strings.HasSuffix(got[2], cutMark) ||
		len(got[2]) != MaxLineBytes+len(cutMark) || got[3] != "token [redacted]" || got[4] != "last" {
		t.Fatalf("%q", got)
	}
	_ = s.Close()
	if len(got) != 5 {
		t.Fatal("empty close emitted a line")
	}
}

func TestLogBufferRingFileAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "app", "last.log")
	b := newLogBuffer(path)
	b.reset()
	for i := range KeepLines + 10 {
		b.add("line " + strconv.Itoa(i))
	}
	all := b.all()
	if len(all) != KeepLines || all[0] != "line 10" || all[len(all)-1] != "line "+strconv.Itoa(KeepLines+9) {
		t.Fatalf("ring %d %s %s", len(all), all[0], all[len(all)-1])
	}
	if tail := b.tail(2); len(tail) != 2 || tail[1] != all[len(all)-1] {
		t.Fatalf("tail %v", tail)
	}
	if p := b.takePending(); len(p) != KeepLines || len(b.takePending()) != 0 {
		t.Fatalf("pending %d", len(p))
	}
	b.close()

	// A new HomeBase run reads the tail of last.log on first use.
	again := newLogBuffer(path)
	if l := again.all(); len(l) != KeepLines || l[len(l)-1] != all[len(all)-1] {
		t.Fatalf("reload %d", len(l))
	}
	if err := again.clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("clear kept last.log")
	}
	if err := again.clear(); err != nil {
		t.Fatal("clearing twice")
	}

	b.reset()
	b.add("x")
	if err := b.clear(); err != nil || len(b.all()) != 0 {
		t.Fatal("clear while writing")
	}
	b.add("after clear")
	b.close()
	if data, _ := os.ReadFile(path); string(data) != "after clear\n" {
		t.Fatalf("file after clear %q", data)
	}
}

func TestLogFileCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "last.log")
	b := newLogBuffer(path)
	b.reset()
	line := strings.Repeat("y", 1000)
	for range MaxLogFile/1000 + 10 {
		b.add(line)
	}
	b.close()
	fi, _ := os.Stat(path)
	if fi.Size() > MaxLogFile+int64(len(fileFullMark))+1 {
		t.Fatalf("file %d bytes", fi.Size())
	}
	data, _ := os.ReadFile(path)
	if !strings.HasSuffix(string(data), fileFullMark+"\n") {
		t.Fatal("no limit mark")
	}
}

func TestSnapshotLeavesPendingForTheFlush(t *testing.T) {
	b := newLogBuffer(filepath.Join(t.TempDir(), "logs", "a", "last.log"))
	b.reset()
	b.add("one")
	b.add("two")
	b.add("three")
	if got := b.takePending(); len(got) != 3 {
		t.Fatalf("pending %v", got)
	}
	b.add("four")
	b.add("five")
	if got := b.snapshot(); len(got) != 3 || got[2] != "three" {
		t.Fatalf("snapshot %v", got)
	}
	if p := b.takePending(); len(p) != 2 || p[0] != "four" || p[1] != "five" {
		t.Fatalf("the snapshot took the pending lines: %v", p)
	}
	if got := b.snapshot(); len(got) != 5 {
		t.Fatalf("snapshot after the flush %v", got)
	}
	b.close()
}
