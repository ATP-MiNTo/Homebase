package proc

import (
	"bufio"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/testutil"
)

type lines struct {
	mu  sync.Mutex
	all []string
	ch  chan string
}

func newLines() (*lines, io.Writer) {
	l := &lines{ch: make(chan string, 100)}
	r, w := io.Pipe()
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			l.mu.Lock()
			l.all = append(l.all, sc.Text())
			l.mu.Unlock()
			l.ch <- sc.Text()
		}
	}()
	return l, w
}

func (l *lines) waitFor(t *testing.T, re *regexp.Regexp) []string {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case s := <-l.ch:
			if m := re.FindStringSubmatch(s); m != nil {
				return m
			}
		case <-deadline:
			t.Fatalf("no line matching %s", re)
		}
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestStartStopEndsTheWholeTree(t *testing.T) {
	app := testutil.TestApp(t)
	out, w := newLines()
	port := freePort(t)
	p, err := Start(Spec{Path: app, Args: []string{"--child", "--port", strconv.Itoa(port)}, Dir: t.TempDir(),
		Env: os.Environ(), Stdout: w, Stderr: w})
	if err != nil {
		t.Fatal(err)
	}
	child, _ := strconv.Atoi(out.waitFor(t, regexp.MustCompile(`^child pid (\d+)$`))[1])
	out.waitFor(t, regexp.MustCompile(`^listening on`))
	childStart, err := StartTime(child)
	if err != nil {
		t.Fatal(err)
	}
	if p.PID <= 0 || p.Group <= 0 || !Alive(child, childStart) || !Alive(p.PID, p.StartTime) {
		t.Fatalf("pid %d group %d child alive %v", p.PID, p.Group, Alive(child, childStart))
	}
	if h, ok := PortHolder(port); ok && h.PID != p.PID {
		t.Fatalf("holder %+v, want pid %d", h, p.PID)
	}
	p.Stop(2 * time.Second)
	select {
	case <-p.Done():
	default:
		t.Fatal("Stop returned before the process ended")
	}
	deadline := time.Now().Add(5 * time.Second)
	for Alive(child, childStart) {
		if time.Now().After(deadline) {
			t.Fatal("child survived Stop")
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.Stop(time.Second) // a second Stop is harmless
}

func TestExitCodeOfAnAppThatEndsOnItsOwn(t *testing.T) {
	app := testutil.TestApp(t)
	out, w := newLines()
	p, err := Start(Spec{Path: app, Args: []string{"--exit", "7"}, Env: os.Environ(), Stdout: w, Stderr: w})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("no exit")
	}
	if p.ExitCode() != 7 {
		t.Fatalf("exit %d", p.ExitCode())
	}
	out.waitFor(t, regexp.MustCompile(`^testapp stderr line$`))
	if Alive(p.PID, p.StartTime) {
		t.Fatal("exited process reported alive")
	}
}

func TestStartErrors(t *testing.T) {
	if _, err := Start(Spec{}); err == nil {
		t.Fatal("empty spec")
	}
	if _, err := Start(Spec{Path: "definitely-not-a-program-hb"}); err == nil {
		t.Fatal("missing program")
	}
	if Alive(0, 0) || Alive(-1, 0) {
		t.Fatal("invalid pid alive")
	}
	if Alive(os.Getpid(), 0) {
		t.Fatal("a process with no recorded start time must never match")
	}
	if !Alive(os.Getpid(), mustStartTime(t, os.Getpid())) {
		t.Fatal("own process with its start time")
	}
	if Alive(os.Getpid(), mustStartTime(t, os.Getpid())+1) {
		t.Fatal("different start time matched")
	}
}

func TestStopGroupOfALeftoverTree(t *testing.T) {
	app := testutil.TestApp(t)
	out, w := newLines()
	p, err := Start(Spec{Path: app, Args: []string{"--sleep"}, Env: os.Environ(), Stdout: w, Stderr: w})
	if err != nil {
		t.Fatal(err)
	}
	out.waitFor(t, regexp.MustCompile(`^testapp starting$`))
	if err := StopGroup(p.PID, p.Group, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("leftover survived StopGroup")
	}
	if err := StopGroup(0, 0, 0); err == nil {
		t.Fatal("invalid group accepted")
	}
}

func TestHolderText(t *testing.T) {
	if (Holder{}).String() != "" || (Holder{PID: 4}).String() != "pid 4" || (Holder{PID: 4, Name: "x"}).String() != "x (pid 4)" {
		t.Fatal("holder strings")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	txt := HolderText(port)
	if txt != "" && !strings.Contains(txt, "pid "+strconv.Itoa(os.Getpid())) {
		t.Fatalf("holder of own port: %q", txt)
	}
}

func mustStartTime(t *testing.T, pid int) int64 {
	t.Helper()
	st, err := StartTime(pid)
	if err != nil {
		t.Skip("start time not supported here")
	}
	return st
}
