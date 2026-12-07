// Package proxyrules maps requests between an app's HomeBase address and its loopback port
// (TECH_SPEC 9.2). It is pure: header values in, header values out.
package proxyrules

import (
	"net/url"
	"strconv"
	"strings"
)

// Port is HomeBase's fixed port.
const Port = 4300

// HomeHost is the Host of HomeBase's own page.
const HomeHost = "homebase.localhost:4300"

const hostSuffix = ".localhost:4300"

// AppHost is the Host of app id behind the proxy.
func AppHost(id string) string { return id + hostSuffix }

// AppAddress is the address an app is opened at: through the proxy, or its direct port.
func AppAddress(id string, directPort int) string {
	if directPort > 0 {
		return "http://127.0.0.1:" + strconv.Itoa(directPort)
	}
	return "http://" + AppHost(id)
}

// ParseAppHost returns the app id of a Host such as "illusion.localhost:4300". It rejects
// HomeBase's own host, nested names and anything that is not a valid id shape.
func ParseAppHost(host string) (string, bool) {
	id, ok := strings.CutSuffix(strings.ToLower(host), hostSuffix)
	if !ok || id == "" || id == "homebase" || len(id) > 32 {
		return "", false
	}
	for i, c := range id {
		alnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !alnum && (c != '-' || i == 0 || i == len(id)-1) {
			return "", false
		}
	}
	return id, true
}

func upstream(port int) string { return "127.0.0.1:" + strconv.Itoa(port) }

// Request is the header rewrite from the browser to the app.
type Request struct {
	Host           string
	XForwardedHost string
	XForwardedProt string
	Origin         string
	Referer        string
}

// ToApp rewrites the request headers for app id listening on port. origin and referer are the
// browser's values ("" when absent).
func ToApp(id string, port int, origin, referer string) Request {
	return Request{
		Host:           upstream(port),
		XForwardedHost: AppHost(id),
		XForwardedProt: "http",
		Origin:         mapOrigin(origin, id, port),
		Referer:        mapReferer(referer, id, port),
	}
}

func mapOrigin(origin, id string, port int) string {
	if strings.EqualFold(origin, "http://"+AppHost(id)) {
		return "http://" + upstream(port)
	}
	return origin
}

func mapReferer(ref, id string, port int) string {
	u, err := url.Parse(ref)
	if ref == "" || err != nil || u.Scheme != "http" || !strings.EqualFold(u.Host, AppHost(id)) || u.User != nil {
		return ref
	}
	u.Host = upstream(port)
	return u.String()
}

// Location rewrites a redirect target from the app's loopback address to its HomeBase address.
// Relative and foreign targets are unchanged.
func Location(loc, id string, port int) string {
	u, err := url.Parse(loc)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return loc
	}
	p := strconv.Itoa(port)
	h := strings.ToLower(u.Host)
	if h != "127.0.0.1:"+p && h != "localhost:"+p {
		return loc
	}
	u.Host = AppHost(id)
	return u.String()
}

// SetCookie removes the Domain attribute of a Set-Cookie value, so the cookie stays host-only on
// the app's HomeBase name.
func SetCookie(v string) string {
	parts := strings.Split(v, ";")
	kept := parts[:1]
	for _, p := range parts[1:] {
		name, _, _ := strings.Cut(strings.TrimSpace(p), "=")
		if strings.EqualFold(name, "domain") {
			continue
		}
		kept = append(kept, p)
	}
	return strings.Join(kept, ";")
}
