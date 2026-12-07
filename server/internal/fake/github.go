//go:build e2e

// Package fake is a stand-in GitHub for the end-to-end tests (TECH_SPEC 15). It exists only in the
// e2e build. It approves every sign-in at once and lists the bare repositories of one folder,
// laid out as <owner>/<name>.git, which git clones over file paths.
package fake

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Tokens the fake accepts.
const (
	AppToken     = "ghu_fake_app_token" //nolint:gosec // fake token of the e2e build
	RefreshToken = "ghr_fake_refresh"   //nolint:gosec // fake token of the e2e build
	Login        = "octo-fake"
	// PATPrefix starts every personal access token the fake accepts.
	PATPrefix = "ghp_fake"
)

// CallbackURL is the only redirect URI the fake sends codes to.
const CallbackURL = "http://127.0.0.1:4300/oauth/github/callback"

// GitHub is the fake server.
type GitHub struct {
	repos string

	mu    sync.Mutex
	codes map[string]string // code -> PKCE challenge
	n     int
}

// Start serves the fake on a free loopback port and returns its address (host:port). It stops when
// the listener is closed by the process ending.
func Start(reposDir string) (string, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	g := &GitHub{repos: reposDir, codes: map[string]string{}}
	srv := &http.Server{Handler: g.routes()} //nolint:gosec // test-only server on loopback
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), nil
}

func (g *GitHub) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login/oauth/authorize", g.authorize)
	mux.HandleFunc("POST /login/oauth/access_token", g.token)
	mux.HandleFunc("GET /user", g.auth(g.user))
	mux.HandleFunc("GET /user/installations", g.auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"installations": []map[string]int{{"id": 1}}})
	}))
	mux.HandleFunc("GET /user/installations/1/repositories", g.auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"repositories": g.list()})
	}))
	mux.HandleFunc("GET /user/repos", g.auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, g.list())
	}))
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// authorize approves at once and sends the browser back with a code bound to the challenge.
func (g *GitHub) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("redirect_uri") != CallbackURL || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		http.Error(w, "bad authorize request", http.StatusBadRequest)
		return
	}
	g.mu.Lock()
	g.n++
	code := "fakecode" + strings.Repeat("x", g.n%3) + string(rune('a'+g.n%26))
	g.codes[code] = q.Get("code_challenge")
	g.mu.Unlock()
	http.Redirect(w, r, CallbackURL+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
}

func (g *GitHub) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f := r.PostForm
	if f.Get("client_id") == "" || f.Get("client_secret") == "" {
		writeJSON(w, map[string]string{"error": "incorrect_client_credentials"})
		return
	}
	if f.Get("grant_type") == "refresh_token" {
		if f.Get("refresh_token") != RefreshToken {
			writeJSON(w, map[string]string{"error": "bad_refresh_token"})
			return
		}
	} else {
		g.mu.Lock()
		challenge, ok := g.codes[f.Get("code")]
		delete(g.codes, f.Get("code"))
		g.mu.Unlock()
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || f.Get("redirect_uri") != CallbackURL {
			writeJSON(w, map[string]string{"error": "bad_verification_code"})
			return
		}
	}
	writeJSON(w, map[string]any{"access_token": AppToken, "refresh_token": RefreshToken, "expires_in": 28800})
}

func (g *GitHub) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if tok != AppToken && !strings.HasPrefix(tok, PATPrefix) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.HasPrefix(tok, PATPrefix) {
			w.Header().Set("X-OAuth-Scopes", "repo, read:org")
		}
		next(w, r)
	}
}

func (g *GitHub) user(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"login": Login})
}

type repo struct {
	Name    string `json:"name"`
	Private bool   `json:"private"`
	Owner   struct {
		Login string `json:"login"`
	} `json:"owner"`
}

// list reads <repos>/<owner>/<name>.git; a name containing "private" is private.
func (g *GitHub) list() []repo {
	out := []repo{}
	owners, _ := os.ReadDir(g.repos)
	for _, o := range owners {
		if !o.IsDir() {
			continue
		}
		names, _ := os.ReadDir(filepath.Join(g.repos, o.Name()))
		for _, n := range names {
			name, ok := strings.CutSuffix(n.Name(), ".git")
			if !ok || !n.IsDir() {
				continue
			}
			r := repo{Name: name, Private: strings.Contains(name, "private")}
			r.Owner.Login = o.Name()
			out = append(out, r)
		}
	}
	return out
}
