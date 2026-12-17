// Package api wires the HTTP handler: Host routing, the middleware chain, generated routes, the
// static page and the app proxy.
package api

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/api/mw"
	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxyrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

// Addresses of HomeBase itself.
const (
	HomeOrigin     = "http://" + proxyrules.HomeHost
	LoopbackHost   = "127.0.0.1:4300"
	LoopbackOrigin = "http://" + LoopbackHost
)

// hubPrefix is the path of the notification hub API (api/hub-openapi.yaml).
const hubPrefix = "/hub/v1/"

// Config holds what the handler needs. Services of later features may be nil; their endpoints
// then answer 501.
type Config struct {
	Version  string
	Sessions *auth.Sessions
	Launcher *auth.Launcher
	Store    *store.Store
	Apps     Apps
	Settings SettingsService
	// LoginItem is nil when the start-at-login setting is not offered.
	LoginItem LoginItemService
	GitHub    GitHubService
	// Open serves GET /api/apps/{id}/open, the Open link of apps with their own sign-in.
	Open OpenService
	// Notifications is the delivery log shown to the owner.
	Notifications NotificationLog
	// Notices tracks which notifications are new; nil in a build without it.
	Notices NoticeService
	// Hub serves /hub/v1/ on the loopback address, for the apps HomeBase started. It does its own
	// authentication, which the page's session and CSRF checks do not cover.
	Hub http.Handler
	// Proxy serves requests for <id>.localhost:4300.
	Proxy http.Handler
	// Events serves GET /events.
	Events http.Handler
	// Web is the built page. It may be empty when the page has not been built.
	Web fs.FS
	// Quit stops every app and ends HomeBase. It runs after the response is sent.
	Quit  func()
	Log   *slog.Logger
	Clock func() time.Time
}

// New builds the full handler.
func New(cfg Config) (http.Handler, error) {
	spec, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load embedded spec: %w", err)
	}
	validate, err := mw.Validate(spec)
	if err != nil {
		return nil, fmt.Errorf("build request validator: %w", err)
	}

	h := &handlers{cfg: cfg}
	strict := gen.NewStrictHandlerWithOptions(h, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			mw.WriteProblem(w, http.StatusBadRequest, mw.CodeInvalidBody, "")
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			var p *problemError
			if errors.As(err, &p) {
				mw.WriteProblemField(w, p.status, p.code, p.detail, p.field)
				return
			}
			cfg.Log.ErrorContext(r.Context(), "handler failed", "err", err)
			mw.WriteProblem(w, http.StatusInternalServerError, mw.CodeInternal, "")
		},
	})
	mux := http.NewServeMux()
	gen.HandlerFromMux(strict, mux)
	mux.HandleFunc("GET /oauth/github/start", h.oauthStart)
	// Off the OpenAPI spec like the sign-in routes above: a browser navigation that answers with a
	// redirect or a small page, never JSON. The session, same-origin and rate checks still apply.
	mux.HandleFunc("GET /api/apps/{id}/open", h.openApp)
	if cfg.Events != nil {
		mux.Handle("GET /events", cfg.Events)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		mw.WriteProblem(w, http.StatusNotFound, mw.CodeNotFound, "")
	})
	mux.Handle("/", NewStatic(cfg.Web))

	headers := mw.SecurityHeaders(mw.CSP(nil))
	home := mw.Chain(mux,
		mw.AccessLog(cfg.Log, cfg.Clock),
		mw.Recover(cfg.Log),
		headers,
		mw.NoCORS(),
		mw.SameOrigin(HomeOrigin, LoopbackOrigin),
		mw.Identify(cfg.Sessions),
		mw.RateLimit(cfg.Clock),
		mw.RequireSession(),
		mw.RequireCSRF(),
		validate,
	)
	loopback := mw.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/auth/launch":
			// The fragment with the launch token stays in the browser and is kept across the
			// redirect, so the session cookie is set on homebase.localhost.
			http.Redirect(w, r, HomeOrigin+"/auth/launch", http.StatusSeeOther)
		case r.Method == http.MethodGet && r.URL.Path == "/oauth/github/callback":
			h.oauthCallback(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			home.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, hubPrefix):
			if cfg.Hub == nil {
				mw.WriteProblem(w, http.StatusNotImplemented, codeNotImplemented, "not available in this build")
				return
			}
			cfg.Hub.ServeHTTP(w, r)
		default:
			mw.WriteProblem(w, http.StatusMisdirectedRequest, mw.CodeMisdirectedHost, "")
		}
	}), mw.AccessLog(cfg.Log, cfg.Clock), mw.Recover(cfg.Log), headers)

	proxy := cfg.Proxy
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		switch {
		case host == proxyrules.HomeHost:
			home.ServeHTTP(w, r)
		case host == LoopbackHost:
			loopback.ServeHTTP(w, r)
		case proxy != nil:
			if _, ok := proxyrules.ParseAppHost(host); ok {
				proxy.ServeHTTP(w, r)
				return
			}
			mw.WriteProblem(w, http.StatusMisdirectedRequest, mw.CodeMisdirectedHost, "")
		default:
			mw.WriteProblem(w, http.StatusMisdirectedRequest, mw.CodeMisdirectedHost, "")
		}
	}), nil
}

type handlers struct {
	cfg Config
}

var _ gen.StrictServerInterface = (*handlers)(nil)
