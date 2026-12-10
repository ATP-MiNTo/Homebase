// Package proxy serves <id>.localhost:4300: it forwards to a running, approved app, and answers
// a small HomeBase page for anything else. It never reaches any other target.
package proxy

import (
	"context"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"

	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/proxyrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/supervisor"
)

// ConnectTimeout bounds the connection to the app. There is no total timeout: streams and
// websockets are long-lived.
const ConnectTimeout = 5 * time.Second

// Router looks up apps.
type Router interface {
	Route(id string) supervisor.Route
}

type target struct {
	id   string
	port int
}

type ctxKey struct{}

// Proxy is the handler for app hosts.
type Proxy struct {
	router Router
	log    *slog.Logger
	rp     *httputil.ReverseProxy
}

// New returns the proxy.
func New(router Router, log *slog.Logger) *Proxy {
	p := &Proxy{router: router, log: log}
	p.rp = &httputil.ReverseProxy{
		Rewrite:        rewrite,
		ModifyResponse: modifyResponse,
		FlushInterval:  -1,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: ConnectTimeout}).DialContext,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 0,
		},
		ErrorHandler: p.upstreamError,
	}
	return p
}

func rewrite(pr *httputil.ProxyRequest) {
	t, _ := pr.In.Context().Value(ctxKey{}).(target)
	h := proxyrules.ToApp(t.id, t.port, pr.In.Header.Get("Origin"), pr.In.Header.Get("Referer"))
	pr.Out.URL.Scheme = "http"
	pr.Out.URL.Host = h.Host
	pr.Out.Host = h.Host
	pr.Out.Header.Set("X-Forwarded-Host", h.XForwardedHost)
	pr.Out.Header.Set("X-Forwarded-Proto", h.XForwardedProt)
	if h.Origin != "" {
		pr.Out.Header.Set("Origin", h.Origin)
	}
	if h.Referer != "" {
		pr.Out.Header.Set("Referer", h.Referer)
	}
}

func modifyResponse(resp *http.Response) error {
	t, _ := resp.Request.Context().Value(ctxKey{}).(target)
	if loc := resp.Header.Get("Location"); loc != "" {
		resp.Header.Set("Location", proxyrules.Location(loc, t.id, t.port))
	}
	if cookies := resp.Header.Values("Set-Cookie"); len(cookies) > 0 {
		resp.Header.Del("Set-Cookie")
		for _, c := range cookies {
			resp.Header.Add("Set-Cookie", proxyrules.SetCookie(c))
		}
	}
	return nil
}

func (p *Proxy) upstreamError(w http.ResponseWriter, r *http.Request, err error) {
	t, _ := r.Context().Value(ctxKey{}).(target)
	p.log.Warn("proxy upstream", "app", t.id, "err", err)
	writePage(w, http.StatusBadGateway, page{Title: "Not answering", Text: "The app did not answer. It may have stopped.", Home: true})
}

// ServeHTTP routes one request for <id>.localhost:4300.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := proxyrules.ParseAppHost(r.Host)
	route := supervisor.Route{}
	if ok {
		route = p.router.Route(id)
	}
	switch {
	case !route.Known:
		writePage(w, http.StatusNotFound, page{Title: "No such app", Text: "HomeBase has no app at this address.", Home: true})
	case route.Port > 0 && route.Direct:
		// An app with its own port is not proxied; send the browser to it.
		// The target host is always 127.0.0.1:<the app's own port>; only the path comes from the request.
		http.Redirect(w, r, proxyrules.AppAddress(id, route.Port)+r.URL.RequestURI(), http.StatusSeeOther) //nolint:gosec // fixed loopback host
	case route.Port > 0:
		ctx := context.WithValue(r.Context(), ctxKey{}, target{id: id, port: route.Port})
		p.rp.ServeHTTP(w, r.WithContext(ctx))
	case route.State == gen.Updating || route.State == gen.Building:
		w.Header().Set("Retry-After", "1")
		StartingPage(w, http.StatusServiceUnavailable, route.Name)
	default:
		writePage(w, http.StatusServiceUnavailable, page{Title: route.Name + " is not running", Text: "Start it from HomeBase.", Home: true})
	}
}

// StartingPage answers with the page that shows an app is starting and reloads itself every
// second. The proxy uses it with 503; the page's open route (package api) with 200.
func StartingPage(w http.ResponseWriter, status int, name string) {
	writePage(w, status, page{Title: "Starting " + name, Text: "This page reloads when the app is ready.", Refresh: true})
}

type page struct {
	Title, Text string
	Refresh     bool
	Home        bool
	HomeURL     string
}

var pageTmpl = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">{{if .Refresh}}<meta http-equiv="refresh" content="1">{{end}}
<meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Title}}</title></head>
<body><h1>{{.Title}}</h1><p>{{.Text}}</p>{{if .Home}}<p><a href="{{.HomeURL}}">Open HomeBase</a></p>{{end}}</body></html>
`))

func writePage(w http.ResponseWriter, status int, pg page) {
	pg.HomeURL = "http://" + proxyrules.HomeHost
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = pageTmpl.Execute(w, pg)
}
