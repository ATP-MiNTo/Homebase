package api

import (
	"net/http"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/api/mw"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxy"
)

// openApp is where the page's Open link and the tab opened after Start go
// (docs/features/open-sign-in.md). It answers with a redirect to the app and never with the
// sign-in path in a body:
//
//   - unknown app: 404 problem
//   - starting (updating or building): 200 page that reloads every second, so the tab lands on the
//     sign-in link once the app is up
//   - running with an open path: 303 to the app's own address plus the path the app answered
//   - anything else (no open path, stopped, failed, the app's answer refused): 303 to the plain
//     address, where the proxy shows its usual page for an app that is not running
//
// The address is built from the manifest, never from the app's answer. The path holds a secret and
// is not logged or stored.
func (h *handlers) openApp(w http.ResponseWriter, r *http.Request) {
	if h.cfg.Open == nil {
		mw.WriteProblem(w, http.StatusNotImplemented, codeNotImplemented, "")
		return
	}
	id := r.PathValue("id")
	route := h.cfg.Open.Route(id)
	switch {
	case !route.Known:
		mw.WriteProblem(w, http.StatusNotFound, codeUnknownApp, "")
	case route.State == gen.Updating || route.State == gen.Building:
		proxy.StartingPage(w, http.StatusOK, route.Name)
	case route.Port > 0 && route.HasOpen:
		path, err := h.cfg.Open.OpenPath(r.Context(), id)
		if err != nil {
			redirect(w, route.Address)
			return
		}
		redirect(w, route.Address+path)
	default:
		redirect(w, route.Address)
	}
}
