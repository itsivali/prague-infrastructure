package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// The phone web app (issue #145): its built files (Vite's dist/, packaged by
// Nix) are served at /. A path with no file is one of the app's own routes
// (/jobs, /health/…) and gets index.html, so a reload works; a path under
// /assets/ that does not exist is a real 404. /api/* never reaches here.

// webCSP allows only the app's own scripts, styles, fonts and API calls.
const webCSP = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
	"font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

func webHeaders(h http.Header) {
	h.Set("Content-Security-Policy", webCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
}

// serveWeb answers GET and HEAD outside /api with the web app.
func (s *Server) serveWeb(w http.ResponseWriter, r *http.Request) {
	root := os.DirFS(s.webDir)
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if fi, err := fs.Stat(root, name); err != nil || fi.IsDir() {
		if strings.HasPrefix(name, "assets/") || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
			webHeaders(w.Header())
			http.NotFound(w, r)
			return
		}
		name = "index.html" // the app's own route
	}
	webHeaders(w.Header())
	if strings.HasPrefix(name, "assets/") {
		// Vite names assets by content hash: they never change.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	// #nosec G703 -- root is os.DirFS(webDir): io/fs names are rooted and
	// never contain ".." (fs.ValidPath), so nothing outside the web app's
	// directory is reachable (TestWeb_NoEscapeFromWebDir).
	http.ServeFileFS(w, r, root, name)
}

func isWebRequest(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		r.URL.Path != "/api" && !strings.HasPrefix(r.URL.Path, "/api/")
}
