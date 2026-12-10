package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
)

// openLimit is the most HomeBase reads of an app's answer to its open call.
const openLimit = 4 << 10

// openBody is the body of the open call, and so what is signed.
var openBody = []byte("{}")

// OpenError is why an app could not give a sign-in path. Reason is short and fixed text: it never
// holds the app's answer or the path.
type OpenError struct{ Reason string }

func (e *OpenError) Error() string { return e.Reason }

func openFailure(reason string) error { return &OpenError{Reason: reason} }

// OpenPath asks the running app id, which declared an "open" path in its homebase.json, for the
// path that signs the owner in. It calls POST http://127.0.0.1:<port><open> on the port HomeBase
// started the app on, signed with the app's own hub token like a webhook delivery. The returned
// path is a secret: the caller redirects with it and never logs or stores it. Every failure is an
// *OpenError, which is logged here with the app id and a short reason only.
func (s *Service) OpenPath(ctx context.Context, id string) (string, error) {
	path, err := s.openPath(ctx, id)
	if err != nil {
		var oe *OpenError
		reason := "failed"
		if errors.As(err, &oe) {
			reason = oe.Reason
		}
		s.cfg.Log.Warn("open sign-in link failed", "app", id, "reason", reason)
		return "", err
	}
	return path, nil
}

func (s *Service) openPath(ctx context.Context, id string) (string, error) {
	port, open, ok := s.cfg.Apps.Opener(id)
	if !ok {
		return "", openFailure("the app is not running or has no open path")
	}
	token := s.cfg.Tokens.secret(id)
	if token == "" {
		return "", openFailure("the app has no hub token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+open, bytes.NewReader(openBody))
	if err != nil {
		return "", openFailure("bad request")
	}
	ts := strconv.FormatInt(s.cfg.Clock().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-HomeBase-Timestamp", ts)
	req.Header.Set("X-HomeBase-Signature", hubrules.Signature(token, ts, openBody))
	resp, err := s.client.Do(req)
	if err != nil {
		return "", openFailure(errorText(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", openFailure(statusError(resp.StatusCode).Error())
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, openLimit+1))
	if err != nil {
		return "", openFailure("could not read the answer")
	}
	if len(raw) > openLimit {
		return "", openFailure("the answer is too large")
	}
	var answer struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return "", openFailure("the answer is not valid JSON")
	}
	if !hubrules.ValidOpenPath(answer.Path) {
		return "", openFailure("the answer has no valid path")
	}
	return answer.Path, nil
}
