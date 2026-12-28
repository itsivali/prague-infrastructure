package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Issue #145: the API serves the web app's built files at / (WebDir), with
// index.html for the app's own routes so a reload of /jobs works; /api
// stays JSON. The app's pages carry a strict CSP. Without a WebDir, / is
// the JSON 404 it always was.

func webServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"index.html":       "<!doctype html><title>prague</title>",
		"assets/app-1a.js": "console.log('app')",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := newRolesServer(t)
	s.webDir = dir
	return s
}

func get(s *Server, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = "127.0.0.1:40000"
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestWeb_ServesTheApp(t *testing.T) {
	s := webServer(t)
	cases := []struct{ path, want, ctype string }{
		{"/", "<title>prague</title>", "text/html"},
		{"/assets/app-1a.js", "console.log", "javascript"},
		{"/jobs", "<title>prague</title>", "text/html"}, // the app's route: index.html
		{"/health/ping", "<title>prague</title>", "text/html"},
	}
	for _, c := range cases {
		w := get(s, c.path)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), c.want) || !strings.Contains(w.Header().Get("Content-Type"), c.ctype) {
			t.Errorf("GET %s: %d %q %q", c.path, w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
	}
}

func TestWeb_APIStaysJSON(t *testing.T) {
	s := webServer(t)
	w := get(s, "/api/v1/no-such-route")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		t.Errorf("unknown API route: %d %q, want a JSON 404", w.Code, w.Header().Get("Content-Type"))
	}
	if w := get(s, "/assets/missing.js"); w.Code != http.StatusNotFound {
		t.Errorf("a missing asset: %d, want 404 (not index.html)", w.Code)
	}
}

func TestWeb_SecurityHeaders(t *testing.T) {
	w := get(webServer(t), "/")
	want := map[string]string{
		"Content-Security-Policy": "default-src 'self'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
	}
	for k, v := range want {
		if !strings.Contains(w.Header().Get(k), v) {
			t.Errorf("%s = %q, want it to contain %q", k, w.Header().Get(k), v)
		}
	}
}

func TestWeb_NoEscapeFromWebDir(t *testing.T) {
	s := webServer(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.webDir), "secret"), []byte("s3cret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/../secret", "/assets/../../secret", "/%2e%2e/secret"} {
		if w := get(s, p); strings.Contains(w.Body.String(), "s3cret") {
			t.Errorf("GET %s escaped the web directory", p)
		}
	}
}

func TestWeb_NoWebDirKeepsJSON404(t *testing.T) {
	s, _ := newRolesServer(t)
	if w := get(s, "/"); w.Code != http.StatusNotFound || !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		t.Errorf("GET / without a web app: %d %q, want the JSON 404", w.Code, w.Header().Get("Content-Type"))
	}
}

// The Tailscale Serve socket: only its owner can open it (tailscaled is
// root), and a stale socket from a previous run is replaced.
func TestTailnetSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "ivs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "tailnet.sock")
	if err := os.WriteFile(path, nil, 0o644); err != nil { // stale
		t.Fatal(err)
	}
	l, err := listenTailnet(path)
	if err != nil {
		t.Fatalf("listenTailnet: %v", err)
	}
	defer l.Close()
	fi, err := os.Stat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v (%v), want a 0600 socket", fi.Mode(), err)
	}
	if _, ok := l.(*net.UnixListener); !ok {
		t.Errorf("listener is %T, want a Unix listener", l)
	}
}

// Issue #151: a browser sends Origin on the app's own module script and
// crossorigin stylesheet (Vite marks both) and on every POST. Served on the
// tailnet, the app's origin is the host's tailnet name: it must be allowed
// (IVALI_API_ALLOWED_ORIGINS), and any other origin still refused.
func TestWeb_TheAppsOwnOriginOnTheTailnet(t *testing.T) {
	const appOrigin = "https://prague.codlet-trench.ts.net"
	s, _ := newTailnetServer(t)
	s.webDir = webServer(t).webDir
	s.allowedOrigins = []string{appOrigin}

	send := func(method, path, origin string) int {
		var body *strings.Reader
		if method == http.MethodPost {
			body = strings.NewReader(`{}`)
		} else {
			body = strings.NewReader("")
		}
		req := httptest.NewRequest(method, path, body)
		req.RemoteAddr = "@"
		req.Header.Set("Origin", origin)
		req.Header.Set("Tailscale-User-Login", adminLogin)
		req.Header.Set("X-Ivali-PIN", testPIN)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.TailnetHandler().ServeHTTP(w, req)
		return w.Code
	}

	if c := send(http.MethodGet, "/assets/app-1a.js", appOrigin); c != http.StatusOK {
		t.Errorf("the app's script with its own Origin: %d, want 200", c)
	}
	c := send(http.MethodPost, v1Prefix+"/deployments", appOrigin)
	s.jobs.Wait()
	if c != http.StatusAccepted {
		t.Errorf("a deploy from the app's own origin: %d, want 202", c)
	}
	if c := send(http.MethodGet, "/assets/app-1a.js", "https://evil.example"); c != http.StatusForbidden {
		t.Errorf("another origin: %d, want 403", c)
	}
}
