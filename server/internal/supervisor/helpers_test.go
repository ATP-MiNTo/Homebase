package supervisor

import (
	"net"
	"strconv"
	"testing"
	"time"
)

type listener struct {
	ln   net.Listener
	port int
}

func (l listener) close() { _ = l.ln.Close() }

func freeListener(t *testing.T) listener {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return listener{ln: ln, port: ln.Addr().(*net.TCPAddr).Port}
}

func itoa(n int) string { return strconv.Itoa(n) }

func sleep10() { time.Sleep(10 * time.Millisecond) }
