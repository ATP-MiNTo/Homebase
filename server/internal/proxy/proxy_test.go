package proxy

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/supervisor"
)

type routes map[string]supervisor.Route

func (r routes) Route(id string) supervisor.Route { return r[id] }

func upstreamPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	_, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	n, _ := strconv.Atoi(p)
	return n
}

func get(t *testing.T, h http.Handler, host, path string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	r.Host = host
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestProxyRewritesBothWays(t *testing.T) {
	var seen *http.Request
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		w.Header().Add("Set-Cookie", "a=1; Domain=127.0.0.1; Path=/")
		w.Header().Set("Location", "http://"+r.Host+"/next")
		w.WriteHeader(http.StatusFound)
	}))
	defer up.Close()
	port := upstreamPort(t, up)
	p := New(routes{"web": {Known: true, Name: "Web", State: gen.Running, Port: port}}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	w := get(t, p, "web.localhost:4300", "/x?y=1", map[string]string{
		"Origin": "http://web.localhost:4300", "Referer": "http://web.localhost:4300/page", "X-Forwarded-For": "1.2.3.4",
	})
	want := "127.0.0.1:" + strconv.Itoa(port)
	if seen.Host != want || seen.Header.Get("X-Forwarded-Host") != "web.localhost:4300" || seen.Header.Get("X-Forwarded-Proto") != "http" ||
		seen.Header.Get("Origin") != "http://"+want || seen.Header.Get("Referer") != "http://"+want+"/page" || seen.URL.RequestURI() != "/x?y=1" {
		t.Fatalf("upstream request host %s headers %v uri %s", seen.Host, seen.Header, seen.URL.RequestURI())
	}
	if strings.Contains(seen.Header.Get("X-Forwarded-For"), "1.2.3.4") {
		t.Fatal("client X-Forwarded-For passed through")
	}
	if w.Code != http.StatusFound || w.Header().Get("Location") != "http://web.localhost:4300/next" ||
		w.Header().Get("Set-Cookie") != "a=1; Path=/" {
		t.Fatalf("response %d %v", w.Code, w.Header())
	}
}

func TestProxyPages(t *testing.T) {
	p := New(routes{
		"start": {Known: true, Name: "Starter", State: gen.Building},
		"off":   {Known: true, Name: "Off", State: gen.Stopped},
		"dir":   {Known: true, Name: "Dir", State: gen.Running, Port: 4317, Direct: true},
		"dead":  {Known: true, Name: "Dead", State: gen.Running, Port: 1},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	cases := []struct {
		host   string
		status int
		text   string
	}{
		{"start.localhost:4300", 503, `<meta http-equiv="refresh" content="1">`},
		{"off.localhost:4300", 503, "Off is not running"},
		{"ghost.localhost:4300", 404, "No such app"},
		{"bad_host.localhost:4300", 404, "No such app"},
		{"dead.localhost:4300", 502, "did not answer"},
	}
	for _, c := range cases {
		w := get(t, p, c.host, "/", nil)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.text) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("%s: %d %s", c.host, w.Code, w.Body)
		}
	}
	if w := get(t, p, "off.localhost:4300", "/", nil); strings.Contains(w.Body.String(), "refresh") {
		t.Error("a stopped app's page must not reload")
	}
	w := get(t, p, "dir.localhost:4300", "/cb?x=1", nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "http://127.0.0.1:4317/cb?x=1" {
		t.Fatalf("direct %d %v", w.Code, w.Header())
	}
}

func TestProxyStreamsAndUpgrades(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "websocket" {
			c, rw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			_ = rw.Flush()
			line, _ := rw.ReadString('\n')
			_, _ = rw.WriteString("echo " + line)
			_ = rw.Flush()
			return
		}
		w.WriteHeader(200)
	}))
	defer up.Close()
	p := New(routes{"ws": {Known: true, State: gen.Running, Port: upstreamPort(t, up)}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "ws.localhost:4300"
		p.ServeHTTP(w, r)
	}))
	defer front.Close()
	c, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("GET /sock HTTP/1.1\r\nHost: ws.localhost:4300\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"))
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade %v %v", resp, err)
	}
	_, _ = c.Write([]byte("hello\n"))
	got, _ := br.ReadString('\n')
	if got != "echo hello\n" {
		t.Fatalf("websocket data %q", got)
	}
}
