package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Issue #157: a public, read-only status for the project page. Tailscale
// Funnel publishes the public socket to the internet, so its handler is
// separate from the API's: one route (GET /status), no identity, no
// mutation, and only what is safe to show anyone — overall state,
// generation, commit, uptime and each check's name and pass/fail, never a
// check's message (addresses, paths). A check runs commands, so the answer
// is cached: any number of visitors cost one check per publicStatusTTL.

func newPublicTestServer(health func(context.Context) (*operations.OverallHealth, error)) *Server {
	s := newV1TestServer()
	s.health = &mockHealthService{checkFunc: health}
	s.uptime = func() (time.Duration, error) { return 90 * time.Minute, nil }
	return s
}

func publicGet(t *testing.T, s *Server, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Origin", "https://itsivali.github.io")
	rec := httptest.NewRecorder()
	s.PublicHandler().ServeHTTP(rec, req)
	return rec
}

func degradedHealth(context.Context) (*operations.OverallHealth, error) {
	return &operations.OverallHealth{
		Timestamp: time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC),
		Healthy:   false,
		Status:    "degraded",
		Components: map[string]operations.ComponentHealth{
			"network": {Name: "network", Healthy: true, Status: "ok", Message: "1.1.1.1 reachable, 4ms"},
			"disk":    {Name: "disk", Healthy: false, Status: "warning", Message: "/ 93% used"},
			"grafana": {Name: "grafana", Healthy: true, Status: "running"},
		},
		NixOSGen:  55,
		GitCommit: "a76d8be1234567890abcdef1234567890abcdef1",
	}, nil
}

func TestPublicStatus_ShowsOnlyWhatAnyoneMaySee(t *testing.T) {
	s := newPublicTestServer(degradedHealth)
	rec := publicGet(t, s, http.MethodGet, "/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var got struct {
		Status        string `json:"status"`
		Healthy       bool   `json:"healthy"`
		Generation    int    `json:"generation"`
		Commit        string `json:"commit"`
		UptimeSeconds int64  `json:"uptime_seconds"`
		CheckedAt     string `json:"checked_at"`
		Checks        []struct {
			Name    string `json:"name"`
			Healthy bool   `json:"healthy"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v: %s", err, rec.Body)
	}
	if got.Status != "degraded" || got.Healthy || got.Generation != 55 || got.UptimeSeconds != 5400 {
		t.Errorf("got %+v", got)
	}
	if got.Commit != "a76d8be" {
		t.Errorf("commit %q, want the short hash a76d8be", got.Commit)
	}
	if got.CheckedAt != "2026-12-28T18:00:00Z" {
		t.Errorf("checked_at %q", got.CheckedAt)
	}
	names := []string{}
	for _, c := range got.Checks {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "disk,grafana,network" {
		t.Errorf("checks %v, want sorted disk,grafana,network", names)
	}
	if got.Checks[0].Healthy {
		t.Error("disk shown healthy")
	}
	body := rec.Body.String()
	for _, secret := range []string{"1.1.1.1", "93%", "message", "warning", "running"} {
		if strings.Contains(body, secret) {
			t.Errorf("public status leaks %q: %s", secret, body)
		}
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type %q", ct)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("the project page on another origin cannot read it")
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Error("credentials allowed on a public route")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("no nosniff")
	}
}

func TestPublicStatus_NothingElseIsReachable(t *testing.T) {
	s := newPublicTestServer(degradedHealth)
	for _, path := range []string{"/", "/api/v1/health", "/api/v1/status", "/api/v1/me", "/index.html", "/status/x"} {
		if rec := publicGet(t, s, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		for _, path := range []string{"/status", "/api/v1/deployments", "/api/v1/laptop/reboot"} {
			rec := publicGet(t, s, m, path)
			if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 405 or 404", m, path, rec.Code)
			}
		}
	}
	// A tailnet identity header means nothing here.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/laptop/lock", nil)
	req.Header.Set(tailnetLoginHeader, "itsivali@outlook.com")
	req.Header.Set(pinHeader, "0000")
	rec := httptest.NewRecorder()
	s.PublicHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("tailnet-looking POST = %d, want 404", rec.Code)
	}
}

func TestPublicStatus_HeadWorks(t *testing.T) {
	s := newPublicTestServer(degradedHealth)
	if rec := publicGet(t, s, http.MethodHead, "/status"); rec.Code != http.StatusOK {
		t.Errorf("HEAD /status = %d", rec.Code)
	}
}

func TestPublicStatus_IsCached(t *testing.T) {
	var checks atomic.Int32
	s := newPublicTestServer(func(ctx context.Context) (*operations.OverallHealth, error) {
		checks.Add(1)
		return degradedHealth(ctx)
	})
	now := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	for range 20 {
		publicGet(t, s, http.MethodGet, "/status")
	}
	if n := checks.Load(); n != 1 {
		t.Errorf("%d health checks for 20 visits, want 1", n)
	}
	now = now.Add(publicStatusTTL + time.Second)
	publicGet(t, s, http.MethodGet, "/status")
	if n := checks.Load(); n != 2 {
		t.Errorf("%d health checks after the cache expired, want 2", n)
	}
	rec := publicGet(t, s, http.MethodGet, "/status")
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=") {
		t.Errorf("Cache-Control %q", cc)
	}
}

func TestPublicStatus_FailureSaysUnknownWithoutDetails(t *testing.T) {
	s := newPublicTestServer(func(context.Context) (*operations.OverallHealth, error) {
		return nil, errors.New("exec: systemctl: /nix/store/secret-path not found")
	})
	rec := publicGet(t, s, http.MethodGet, "/status")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "nix/store") {
		t.Errorf("error details leaked: %s", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"status":"unknown"`) {
		t.Errorf("body %s, want status unknown", rec.Body)
	}
}
