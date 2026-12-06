package api

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/mw"
	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
)

// The browser navigations of GitHub sign-in (TECH_SPEC 10.1), the same split as PRDashboards.

var (
	callbackCode  = regexp.MustCompile(`^[A-Za-z0-9._~+/=:-]+$`)
	callbackState = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	callbackError = regexp.MustCompile(`^[a-z_]+$`)
)

const (
	maxCode  = 128
	maxState = 128
	maxError = 64
)

func shaped(re *regexp.Regexp, v string, limit int) bool { return len(v) <= limit && re.MatchString(v) }

func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusSeeOther)
}

// finishPage is the page route that shows the outcome. result is a fixed word.
func finishPage(result string) string {
	return "/oauth/finish/?" + url.Values{"error": {result}}.Encode()
}

// oauthStart sends the browser to GitHub. It sits behind the session and same-origin checks, so it
// is a link click inside the page.
func (h *handlers) oauthStart(w http.ResponseWriter, r *http.Request) {
	if h.cfg.GitHub == nil {
		mw.WriteProblem(w, http.StatusNotImplemented, codeNotImplemented, "")
		return
	}
	sess, ok := mw.SessionFrom(r.Context())
	if !ok {
		mw.WriteProblem(w, http.StatusUnauthorized, mw.CodeUnauthenticated, "")
		return
	}
	target, err := h.cfg.GitHub.Start(r.Context(), sess.Key)
	switch {
	case errors.Is(err, auth.ErrNotConfigured):
		redirect(w, finishPage("not_configured"))
	case err != nil:
		h.cfg.Log.ErrorContext(r.Context(), "start github sign-in", "err", err)
		redirect(w, finishPage("start_failed"))
	default:
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, target, http.StatusFound)
	}
}

// oauthCallback receives GitHub's redirect on 127.0.0.1. A cross-site navigation carries no
// SameSite=Strict cookie, so this route has no session and does nothing with the code: it checks
// the shape of the parameters and passes them to the page's /oauth/finish/ route on
// homebase.localhost, which posts them to /api/oauth/complete with the session.
func (h *handlers) oauthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out := url.Values{}
	switch code, state, failure := q.Get("code"), q.Get("state"), q.Get("error"); {
	case failure != "" && shaped(callbackError, failure, maxError):
		out.Set("error", failure)
		// The page posts a refusal with its state, which spends the state.
		if shaped(callbackState, state, maxState) {
			out.Set("state", state)
		}
	case failure != "" || !shaped(callbackCode, code, maxCode) || !shaped(callbackState, state, maxState):
		out.Set("error", "invalid_callback")
	default:
		out.Set("code", code)
		out.Set("state", state)
	}
	redirect(w, HomeOrigin+"/oauth/finish/?"+out.Encode())
}
