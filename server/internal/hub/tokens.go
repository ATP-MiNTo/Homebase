// Package hub is the notification hub (docs/features/notifications.md): per-run app tokens, the
// machine-to-machine API under /hub/v1, the stored messages and their delivery to the webhooks of
// running apps. After the page's own checks it is the only package besides auth and github that
// makes HTTP calls, and only to the loopback port of an app that HomeBase itself started.
package hub

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"sync"
)

// tokenBytes is the size of a hub token before encoding.
const tokenBytes = 32

// Tokens holds the hub token of each running app. They live in memory only: a token is issued
// when a run starts and is gone when it ends, and HomeBase never stores, logs or returns one.
type Tokens struct {
	rand io.Reader

	mu     sync.RWMutex
	byHash map[[sha256.Size]byte]string // sha256(token) -> app id
	byApp  map[string]string            // app id -> token
}

// NewTokens returns an empty set that draws tokens from rand.
func NewTokens(rand io.Reader) *Tokens {
	return &Tokens{rand: rand, byHash: map[[sha256.Size]byte]string{}, byApp: map[string]string{}}
}

// Issue gives app a fresh token and drops the one it had. It returns "" when no randomness is
// available, so the app starts without a hub token instead of with a guessable one.
func (t *Tokens) Issue(app string) string {
	raw := make([]byte, tokenBytes)
	if _, err := io.ReadFull(t.rand, raw); err != nil {
		t.Revoke(app)
		return ""
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.revokeLocked(app)
	t.byHash[sha256.Sum256([]byte(token))] = app
	t.byApp[app] = token
	return token
}

// Revoke ends app's token.
func (t *Tokens) Revoke(app string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.revokeLocked(app)
}

func (t *Tokens) revokeLocked(app string) {
	if old, ok := t.byApp[app]; ok {
		delete(t.byHash, sha256.Sum256([]byte(old)))
		delete(t.byApp, app)
	}
}

// Lookup returns the app that holds token.
func (t *Tokens) Lookup(token string) (string, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	app, ok := t.byHash[sha256.Sum256([]byte(token))]
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(t.byApp[app])) != 1 {
		return "", false
	}
	return app, true
}

// secret returns app's own token, the key of the signature on the messages sent to it.
func (t *Tokens) secret(app string) string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byApp[app]
}
