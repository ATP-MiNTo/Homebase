package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI serves two installations (the second one paginated) and the PAT list.
func fakeAPI(t *testing.T, hits *int) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		if r.Header.Get("Authorization") == "Bearer bad" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user/installations":
			_, _ = w.Write([]byte(`{"installations":[{"id":1},{"id":2}]}`))
		case "/user/installations/1/repositories":
			_, _ = w.Write([]byte(`{"repositories":[{"name":"b","private":true,"owner":{"login":"o"}},{"name":"a","description":"d","owner":{"login":"o"}}]}`))
		case "/user/installations/2/repositories":
			if r.URL.Query().Get("page") == "" {
				w.Header().Set("Link", fmt.Sprintf(`<%s/user/installations/2/repositories?page=2>; rel="next"`, srv.URL))
				_, _ = w.Write([]byte(`{"repositories":[{"name":"a","owner":{"login":"o"}}]}`))
				return
			}
			// A next link off the API base is not followed.
			w.Header().Set("Link", `<https://evil.example/x>; rel="next"`)
			_, _ = w.Write([]byte(`{"repositories":[{"name":"z","owner":{"login":"Q"}}]}`))
		case "/user/repos":
			if r.URL.Query().Get("affiliation") != "owner,collaborator,organization_member" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`[{"name":"p","owner":{"login":"me"}}]`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type tokens struct {
	tok, method string
	err         error
	rejected    bool
}

func (f *tokens) Access(context.Context) (string, string, error) { return f.tok, f.method, f.err }
func (f *tokens) MarkRejected()                                  { f.rejected = true }

func TestReposCacheFilterAndPagination(t *testing.T) {
	hits := 0
	srv := fakeAPI(t, &hits)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tk := &tokens{tok: "t", method: "app"}
	s := NewService(ServiceConfig{API: &Client{HTTP: srv.Client(), APIBase: srv.URL}, Tokens: tk,
		Clock: func() time.Time { return now }})
	ctx := context.Background()
	list, err := s.Repos(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range list {
		got = append(got, r.Owner+"/"+r.Name)
	}
	if strings.Join(got, ",") != "o/a,o/b,Q/z" || list[1].Private != true || list[0].Description != "d" {
		t.Fatalf("list %v", got)
	}
	calls := hits
	if l, _ := s.Repos(ctx, "Z", false); len(l) != 1 || hits != calls {
		t.Fatalf("filter from cache: %v, %d calls", l, hits-calls)
	}
	now = now.Add(CacheTTL)
	if _, _ = s.Repos(ctx, "", false); hits == calls {
		t.Fatal("expired cache not refreshed")
	}
	calls = hits
	if _, _ = s.Repos(ctx, "", true); hits == calls {
		t.Fatal("refresh used the cache")
	}
	tk.method = "pat"
	s.Forget()
	if l, _ := s.Repos(ctx, "", false); len(l) != 1 || l[0].Owner != "me" {
		t.Fatalf("pat list %v", l)
	}
	tk.tok = "bad"
	s.Forget()
	if _, err := s.Repos(ctx, "", false); !errors.Is(err, ErrBadCredentials) || !tk.rejected {
		t.Fatalf("rejected token: %v %v", err, tk.rejected)
	}
	tk.err = errors.New("no")
	if _, err := s.Repos(ctx, "", false); err == nil {
		t.Fatal("token error ignored")
	}
}

func TestUserScopes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer classic" {
			w.Header().Set("X-OAuth-Scopes", "repo, read:org")
		}
		if r.Header.Get("Authorization") == "Bearer broken" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"login":"mona"}`))
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL}
	u, err := c.User(context.Background(), "classic")
	if err != nil || !u.Classic || !u.HasScope("repo") || u.HasScope("admin") {
		t.Fatalf("%+v %v", u, err)
	}
	if u, _ := c.User(context.Background(), "fine"); u.Classic {
		t.Fatal("fine-grained token seen as classic")
	}
	var se *StatusError
	if _, err := c.User(context.Background(), "broken"); !errors.As(err, &se) || se.Status != 502 {
		t.Fatalf("status error %v", err)
	}
}

type cloner struct {
	err     error
	release chan struct{}
}

func (c *cloner) Clone(_ context.Context, _, _, dest string, progress func(string)) error {
	if c.release != nil {
		<-c.release
	}
	progress("Receiving objects:  10%")
	progress("Receiving objects:  20%") // same phase within 100 ms: dropped
	progress("Resolving deltas: 100%")
	if c.err != nil {
		_ = os.MkdirAll(dest, 0o700) // a partial clone left behind
		return c.err
	}
	return os.MkdirAll(filepath.Join(dest, ".git"), 0o700)
}

type events struct {
	mu  sync.Mutex
	got []CloneEvent
}

func (e *events) Publish(_ string, data any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got = append(e.got, data.(CloneEvent))
	return nil
}

type stderrErr struct{}

func (stderrErr) Error() string { return "git clone: exit 128" }
func (stderrErr) StderrText() string {
	return "Cloning into 'x'...\nremote: Repository not found.\r\nfatal: not found\n"
}

func TestCloneIntoPlaceOrLeaveNothing(t *testing.T) {
	dir := t.TempDir()
	c := &cloner{release: make(chan struct{})}
	ev := &events{}
	s := NewService(ServiceConfig{Git: c, Publish: ev, AppsDir: func() string { return dir }, TempDir: ".homebase-tmp",
		Clock: time.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Event: "clone"})
	for _, bad := range []string{"", ".git", "..", "a/b", "x.", "con", "Nul.txt", "COM1", "lpt9.md"} {
		if err := s.Clone("o", bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := s.Clone("o", "app"); err != nil {
		t.Fatal(err)
	}
	if err := s.Clone("o", "other"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second clone: %v", err)
	}
	close(c.release)
	s.Wait()
	if _, err := os.Stat(filepath.Join(dir, "app", ".git")); err != nil {
		t.Fatal("clone not moved into place")
	}
	last := ev.got[len(ev.got)-1]
	if !last.Done || last.Folder != "app" || last.Error != "" || len(ev.got) != 3 {
		t.Fatalf("events %+v", ev.got)
	}
	if err := s.Clone("o", "app"); !errors.Is(err, ErrFolderExists) {
		t.Fatalf("existing folder: %v", err)
	}

	c.release, c.err = nil, stderrErr{}
	ev.got = nil
	if err := s.Clone("o", "broken"); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	last = ev.got[len(ev.got)-1]
	if !last.Done || last.Error != "The clone failed: fatal: not found" {
		t.Fatalf("failure event %+v", last)
	}
	if _, err := os.Stat(filepath.Join(dir, "broken")); err == nil {
		t.Fatal("failed clone left a folder")
	}
	if left, _ := os.ReadDir(filepath.Join(dir, ".homebase-tmp")); len(left) != 0 {
		t.Fatalf("temp folder not cleaned: %v", left)
	}
}
