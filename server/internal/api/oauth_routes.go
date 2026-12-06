package api

import (
	"net/http"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/mw"
)

// oauthStart and oauthCallback are the browser navigations of GitHub sign-in (TECH_SPEC 10.1).
func (h *handlers) oauthStart(w http.ResponseWriter, _ *http.Request) {
	mw.WriteProblem(w, http.StatusNotImplemented, codeNotImplemented, "")
}

func (h *handlers) oauthCallback(w http.ResponseWriter, _ *http.Request) {
	mw.WriteProblem(w, http.StatusNotImplemented, codeNotImplemented, "")
}
