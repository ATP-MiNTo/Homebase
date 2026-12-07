package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const notBuiltPage = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>HomeBase</title></head>
<body><p>The HomeBase page is not built. Run scripts/start.sh or scripts\start.cmd.</p></body>
</html>
`

// NewStatic serves the Vite build. Files under assets/ are fingerprinted and cached for a year;
// any other path that is not a file gets index.html, so the page's own routes (/auth/launch,
// /oauth/finish/) load the app. Dot files are never served.
func NewStatic(fsys fs.FS) http.Handler {
	if fsys == nil {
		return notBuilt()
	}
	index, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return notBuilt()
	}
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if isFile(fsys, name) {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			files.ServeHTTP(w, r)
			return
		}
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method != http.MethodHead {
			_, _ = w.Write(index)
		}
	})
}

func isFile(fsys fs.FS, name string) bool {
	if name == "" || name == "." || name == "index.html" {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}

func notBuilt() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(notBuiltPage))
		}
	})
}
