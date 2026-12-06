package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/github"
	"github.com/ATP-MiNTo/HomeBase/server/internal/secrets"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

// GitHub sign-in (TECH_SPEC 10.1), ported from PRDashboards: a GitHub App with user access tokens,
// the authorization code flow with state and PKCE S256, refresh with rotation, and a personal
// access token as the fallback. HomeBase keeps one token.

const (
	// StateTTL is how long a started authorization stays valid.
	StateTTL = 10 * time.Minute
	// RefreshSkew is how long before expiry an access token counts as expired.
	RefreshSkew = time.Minute

	providerGitHub = "github"
	maxResponse    = 1 << 20
	userAgent      = "homebase"
)

// Sign-in methods.
const (
	MethodApp = "app"
	MethodPAT = "pat"
)

// Errors of GitHub sign-in.
var (
	ErrNotConfigured     = errors.New("the GitHub App client is not set up")
	ErrNotConnected      = errors.New("not signed in to GitHub")
	ErrInvalidState      = errors.New("the authorization expired or was already used")
	ErrExchange          = errors.New("github did not accept the authorization")
	ErrNeedsReconnect    = errors.New("the GitHub sign-in expired; sign in again")
	ErrInsufficientScope = errors.New("the token lacks the repo scope")
)

// Endpoints are GitHub's OAuth URLs. The e2e build points them at the fake server.
type Endpoints struct {
	Authorize string
	Token     string
}

// DefaultEndpoints are GitHub's real OAuth URLs.
func DefaultEndpoints() Endpoints {
	return Endpoints{ //nolint:gosec // public endpoint URLs
		Authorize: "https://github.com/login/oauth/authorize",
		Token:     "https://github.com/login/oauth/access_token",
	}
}

// StateStore keeps pending authorizations, as hashes.
type StateStore interface {
	InsertOAuthState(ctx context.Context, v store.OAuthState, now time.Time) error
	ConsumeOAuthState(ctx context.Context, hash [sha256.Size]byte) (store.OAuthState, error)
}

// GitHubConfig is what GitHub sign-in needs. HTTP must be a netguard client.
type GitHubConfig struct {
	Secrets   secrets.Store
	States    StateStore
	HTTP      *http.Client
	API       *github.Client
	Endpoints Endpoints
	Clock     func() time.Time
	Rand      io.Reader
	// Port is the loopback port of the callback URL.
	Port int
}

// Client is the GitHub App's client credentials.
type Client struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
}

// Token is the stored GitHub sign-in. It holds secrets and is never sent to the page.
type Token struct {
	Method         string    `json:"method"`
	Token          string    `json:"token"`
	RefreshToken   string    `json:"refreshToken,omitempty"`
	ExpiresAt      time.Time `json:"expiresAt,omitzero"`
	Login          string    `json:"login"`
	AvatarURL      string    `json:"avatarUrl,omitempty"`
	NeedsReconnect bool      `json:"needsReconnect,omitempty"`
}

// Account is what the page may see of the sign-in.
type Account struct {
	Connected bool
	Method    string
	Login     string
	AvatarURL string
}

// GitHub runs sign-in and keeps the token in the vault.
type GitHub struct {
	cfg GitHubConfig

	// tokenMu serializes every read-modify-write of the token, so one refresh runs at a time and
	// the rotated refresh token is stored before the new access token is used.
	tokenMu sync.Mutex

	// verifiers holds each pending PKCE verifier in memory only, keyed by the state hash.
	verifierMu sync.Mutex
	verifiers  map[[sha256.Size]byte]pending
}

type pending struct {
	value   string
	expires time.Time
}

// NewGitHub returns GitHub sign-in.
func NewGitHub(cfg GitHubConfig) *GitHub {
	if cfg.Endpoints == (Endpoints{}) {
		cfg.Endpoints = DefaultEndpoints()
	}
	return &GitHub{cfg: cfg, verifiers: map[[sha256.Size]byte]pending{}}
}

// CallbackURL is the redirect URI to register with the GitHub App.
func (g *GitHub) CallbackURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/oauth/github/callback", g.cfg.Port)
}

func loadJSON[T any](s secrets.Store, name string) (T, error) {
	var v T
	raw, err := s.Get(name)
	if errors.Is(err, secrets.ErrNotFound) {
		return v, ErrNotConnected
	}
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(raw, &v)
}

func saveJSON(s secrets.Store, name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.Set(name, raw)
}

// SetClient stores the GitHub App client credentials.
func (g *GitHub) SetClient(c Client) error {
	c.ClientID, c.ClientSecret = strings.TrimSpace(c.ClientID), strings.TrimSpace(c.ClientSecret)
	if c.ClientID == "" || c.ClientSecret == "" {
		return ErrNotConfigured
	}
	return saveJSON(g.cfg.Secrets, secrets.GitHubClient, c)
}

// Client returns the stored client credentials, or ErrNotConfigured.
func (g *GitHub) Client() (Client, error) {
	c, err := loadJSON[Client](g.cfg.Secrets, secrets.GitHubClient)
	if errors.Is(err, ErrNotConnected) || (err == nil && (c.ClientID == "" || c.ClientSecret == "")) {
		return Client{}, ErrNotConfigured
	}
	return c, err
}

func (g *GitHub) random(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(g.cfg.Rand, b); err != nil {
		return "", err
	}
	return b64.EncodeToString(b), nil
}

// Start begins an authorization for the session and returns the GitHub URL to send the browser
// to. The state is 256 random bits, stored only as a hash, bound to the session and valid for ten
// minutes. The PKCE verifier stays in memory. A GitHub App takes its permissions from its
// settings, so no scope is sent.
func (g *GitHub) Start(ctx context.Context, sessionKey string) (string, error) {
	cred, err := g.Client()
	if err != nil {
		return "", err
	}
	state, err := g.random(32)
	if err != nil {
		return "", err
	}
	verifier, err := g.random(32)
	if err != nil {
		return "", err
	}
	now := g.cfg.Clock()
	row := store.OAuthState{Hash: sha256.Sum256([]byte(state)), Provider: providerGitHub, SessionKey: sessionKey,
		ExpiresAt: now.Add(StateTTL)}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id":             {cred.ClientID},
		"redirect_uri":          {g.CallbackURL()},
		"state":                 {state},
		"code_challenge":        {b64.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if err := g.cfg.States.InsertOAuthState(ctx, row, now); err != nil {
		return "", fmt.Errorf("store oauth state: %w", err)
	}
	g.putVerifier(row.Hash, verifier, now, row.ExpiresAt)
	return g.cfg.Endpoints.Authorize + "?" + q.Encode(), nil
}

func (g *GitHub) putVerifier(key [sha256.Size]byte, value string, now, expires time.Time) {
	g.verifierMu.Lock()
	defer g.verifierMu.Unlock()
	for k, v := range g.verifiers {
		if !now.Before(v.expires) {
			delete(g.verifiers, k)
		}
	}
	g.verifiers[key] = pending{value: value, expires: expires}
}

func (g *GitHub) takeVerifier(key [sha256.Size]byte, now time.Time) (string, bool) {
	g.verifierMu.Lock()
	defer g.verifierMu.Unlock()
	v, ok := g.verifiers[key]
	delete(g.verifiers, key)
	return v.value, ok && now.Before(v.expires)
}

// Complete finishes an authorization. The state is spent first, whatever the outcome, and must
// belong to the same session and be unexpired. Then the code is exchanged and the token stored.
func (g *GitHub) Complete(ctx context.Context, code, state, sessionKey string) error {
	hash := sha256.Sum256([]byte(state))
	row, err := g.cfg.States.ConsumeOAuthState(ctx, hash)
	verifier, haveVerifier := g.takeVerifier(hash, g.cfg.Clock())
	if errors.Is(err, store.ErrNotFound) {
		return ErrInvalidState
	}
	if err != nil {
		return err
	}
	if !haveVerifier || row.Provider != providerGitHub || !g.cfg.Clock().Before(row.ExpiresAt) ||
		subtle.ConstantTimeCompare([]byte(row.SessionKey), []byte(sessionKey)) != 1 {
		return ErrInvalidState
	}
	if code == "" {
		return fmt.Errorf("%w: empty code", ErrExchange)
	}
	cred, err := g.Client()
	if err != nil {
		return err
	}
	tok, err := g.exchange(ctx, url.Values{
		"client_id": {cred.ClientID}, "client_secret": {cred.ClientSecret}, "code": {code},
		"redirect_uri": {g.CallbackURL()}, "code_verifier": {verifier},
	})
	if err != nil || tok.Error != "" || tok.AccessToken == "" {
		return fmt.Errorf("%w: %v %s", ErrExchange, err, tok.Error)
	}
	user, err := g.cfg.API.User(ctx, tok.AccessToken)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrExchange, err)
	}
	g.tokenMu.Lock()
	defer g.tokenMu.Unlock()
	return saveJSON(g.cfg.Secrets, secrets.GitHubToken, Token{
		Method: MethodApp, Token: tok.AccessToken, RefreshToken: tok.RefreshToken,
		ExpiresAt: g.expiry(tok.ExpiresIn), Login: user.Login, AvatarURL: user.AvatarURL,
	})
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	status       int
}

// exchange posts a form to the token endpoint. GitHub reports most failures with status 200 and
// an error field.
func (g *GitHub) exchange(ctx context.Context, form url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.cfg.Endpoints.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := g.cfg.HTTP.Do(req)
	if err != nil {
		return tokenResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out tokenResponse
	out.status = resp.StatusCode
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(body, &out); err != nil && resp.StatusCode == http.StatusOK {
		return out, fmt.Errorf("token answer: %w", err)
	}
	out.status = resp.StatusCode
	if resp.StatusCode != http.StatusOK && out.Error == "" {
		out.Error = fmt.Sprintf("status %d", resp.StatusCode)
	}
	return out, nil
}

func (g *GitHub) expiry(seconds int) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return g.cfg.Clock().Add(time.Duration(seconds) * time.Second)
}

// SetPAT checks a personal access token with GitHub and stores it in place of any sign-in. A
// classic token needs the repo scope; fine-grained tokens have no scopes and see only the
// repositories they were granted.
func (g *GitHub) SetPAT(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	user, err := g.cfg.API.User(ctx, token)
	if err != nil {
		return err
	}
	if user.Classic && !user.HasScope("repo") {
		return ErrInsufficientScope
	}
	g.tokenMu.Lock()
	defer g.tokenMu.Unlock()
	return saveJSON(g.cfg.Secrets, secrets.GitHubToken, Token{Method: MethodPAT, Token: token,
		Login: user.Login, AvatarURL: user.AvatarURL})
}

// Account reports the sign-in without calling GitHub.
func (g *GitHub) Account() (Account, error) {
	t, err := loadJSON[Token](g.cfg.Secrets, secrets.GitHubToken)
	if errors.Is(err, ErrNotConnected) {
		return Account{}, nil
	}
	if err != nil {
		return Account{}, err
	}
	return Account{Connected: !t.NeedsReconnect, Method: t.Method, Login: t.Login, AvatarURL: t.AvatarURL}, nil
}

// SignOut forgets the token. The client credentials stay.
func (g *GitHub) SignOut() error {
	g.tokenMu.Lock()
	defer g.tokenMu.Unlock()
	if err := g.cfg.Secrets.Delete(secrets.GitHubToken); err != nil && !errors.Is(err, secrets.ErrNotFound) {
		return err
	}
	return nil
}

// Access returns a token valid for at least RefreshSkew and its method, refreshing a GitHub App
// token when it is due. ErrNotConnected means there is no sign-in.
func (g *GitHub) Access(ctx context.Context) (token, method string, err error) {
	g.tokenMu.Lock()
	defer g.tokenMu.Unlock()
	t, err := loadJSON[Token](g.cfg.Secrets, secrets.GitHubToken)
	if err != nil {
		return "", "", err
	}
	if t.NeedsReconnect {
		return "", "", ErrNeedsReconnect
	}
	if t.ExpiresAt.IsZero() || g.cfg.Clock().Add(RefreshSkew).Before(t.ExpiresAt) {
		return t.Token, t.Method, nil
	}
	cred, err := g.Client()
	if err != nil {
		return "", "", err
	}
	// The refresh token is single use: once GitHub has rotated it, the new pair must be saved even
	// if the caller's request is cancelled, or the sign-in is lost.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	out, err := g.exchange(ctx, url.Values{"client_id": {cred.ClientID}, "client_secret": {cred.ClientSecret},
		"grant_type": {"refresh_token"}, "refresh_token": {t.RefreshToken}})
	if err != nil {
		return "", "", fmt.Errorf("refresh github token: %w", err)
	}
	if out.Error == "bad_refresh_token" || out.status == http.StatusBadRequest || out.status == http.StatusUnauthorized {
		t.NeedsReconnect = true
		if err := saveJSON(g.cfg.Secrets, secrets.GitHubToken, t); err != nil {
			return "", "", err
		}
		return "", "", ErrNeedsReconnect
	}
	if out.Error != "" || out.AccessToken == "" {
		return "", "", fmt.Errorf("refresh github token: %s", out.Error)
	}
	t.Token = out.AccessToken
	if out.RefreshToken != "" {
		t.RefreshToken = out.RefreshToken
	}
	t.ExpiresAt = g.expiry(out.ExpiresIn)
	if err := saveJSON(g.cfg.Secrets, secrets.GitHubToken, t); err != nil {
		return "", "", fmt.Errorf("store rotated github token: %w", err)
	}
	return t.Token, t.Method, nil
}

// MarkRejected records that GitHub rejected the token, so the page asks for a sign-in again.
func (g *GitHub) MarkRejected() {
	g.tokenMu.Lock()
	defer g.tokenMu.Unlock()
	t, err := loadJSON[Token](g.cfg.Secrets, secrets.GitHubToken)
	if err != nil || t.NeedsReconnect {
		return
	}
	t.NeedsReconnect = true
	_ = saveJSON(g.cfg.Secrets, secrets.GitHubToken, t)
}

// GitToken is the token git may use for one command, or "" when there is none. It never calls
// GitHub unless the token is due for a refresh.
func (g *GitHub) GitToken(ctx context.Context) string {
	tok, _, err := g.Access(ctx)
	if err != nil {
		return ""
	}
	return tok
}
