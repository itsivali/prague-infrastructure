package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Issue #145: the phone web app reaches the API through Tailscale Serve on a
// Unix socket only tailscaled and the API can open (TailnetHandler). There,
// the caller is the operator whose declared Tailscale login matches
// Serve's Tailscale-User-Login header; the same header on the loopback port
// (Handler) means nothing. A browser cannot keep a signing key, so on the
// tailnet socket a mutation carries the operator PIN (X-Ivali-PIN, checked
// against a bcrypt hash) instead of a signature. Five wrong PINs lock PIN
// actions for 15 minutes. Roles apply as everywhere.

const (
	adminLogin  = "itsivali@outlook.com"
	viewerLogin = "vera@example.org"
	testPIN     = "4321"
)

func newTailnetServer(t *testing.T) (*Server, *recordingAudit) {
	t.Helper()
	s, a := newRolesServer(t)
	for i := range s.operators {
		switch s.operators[i].Name {
		case "v1-admin":
			s.operators[i].TailscaleLogin = adminLogin
		case "vera":
			s.operators[i].TailscaleLogin = viewerLogin
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(testPIN), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	s.pinHash = hash
	s.deployment = &mockDeploymentService{deployFunc: func(context.Context, operations.DeployOpts) (*operations.DeploymentRecord, error) {
		return &operations.DeploymentRecord{}, nil
	}}
	return s, a
}

// tailnet sends a request through the tailnet socket's handler as login.
func tailnet(t *testing.T, s *Server, method, path, login, pin string) *httptest.ResponseRecorder {
	t.Helper()
	var body *strings.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{}`)
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	req.RemoteAddr = "@"
	if login != "" {
		req.Header.Set("Tailscale-User-Login", login)
	}
	if pin != "" {
		req.Header.Set("X-Ivali-PIN", pin)
	}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.TailnetHandler().ServeHTTP(w, req)
	return w
}

func TestTailnet_LoginIsTheOperator(t *testing.T) {
	s, _ := newTailnetServer(t)
	w := tailnet(t, s, http.MethodGet, v1Prefix+"/me", adminLogin, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"v1-admin"`) || !strings.Contains(w.Body.String(), `"role":"admin"`) {
		t.Errorf("GET /me as %s: %d %s, want 200 v1-admin admin", adminLogin, w.Code, w.Body.String())
	}
}

func TestTailnet_UnknownOrMissingLoginRefused(t *testing.T) {
	s, a := newTailnetServer(t)
	for _, login := range []string{"stranger@example.org", ""} {
		if w := tailnet(t, s, http.MethodGet, v1Prefix+"/status", login, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("login %q: status %d, want 401", login, w.Code)
		}
	}
	var audited bool
	for _, e := range a.all() {
		if e.Action == "auth_failure" && strings.Contains(e.Error, "stranger@example.org") {
			audited = true
		}
	}
	if !audited {
		t.Errorf("an unknown tailnet login was not audited: %+v", a.all())
	}
}

// On the loopback port any local process can set the header: it is ignored.
func TestTailnet_HeaderMeansNothingOnLoopback(t *testing.T) {
	s, _ := newTailnetServer(t)
	req := httptest.NewRequest(http.MethodGet, v1Prefix+"/me", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("Tailscale-User-Login", adminLogin)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("Tailscale-User-Login on loopback: status %d, want 401", w.Code)
	}
}

func TestTailnet_MutationNeedsThePIN(t *testing.T) {
	s, a := newTailnetServer(t)
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("deploy without PIN: %d, want 401", w.Code)
	}
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, "0000"); w.Code != http.StatusUnauthorized {
		t.Errorf("deploy with a wrong PIN: %d, want 401", w.Code)
	}
	if list, _ := s.jobs.List(0); len(list) != 0 {
		t.Fatalf("a refused PIN created %d jobs", len(list))
	}
	w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, testPIN)
	s.jobs.Wait()
	if w.Code != http.StatusAccepted {
		t.Errorf("deploy with the PIN: %d %s, want 202", w.Code, w.Body.String())
	}
	var audited bool
	for _, e := range a.all() {
		if e.Action == "auth_failure" && strings.Contains(e.Error, "PIN") && strings.Contains(e.Error, "v1-admin") {
			audited = true
		}
	}
	if !audited {
		t.Errorf("a wrong PIN was not audited with the operator's name: %+v", a.all())
	}
	if w := tailnet(t, s, http.MethodGet, v1Prefix+"/status", adminLogin, ""); w.Code != http.StatusOK {
		t.Errorf("a read needs no PIN: %d", w.Code)
	}
}

// The role is checked before the PIN: a viewer gets 403 even with it.
func TestTailnet_RoleBeforePIN(t *testing.T) {
	s, _ := newTailnetServer(t)
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", viewerLogin, testPIN); w.Code != http.StatusForbidden {
		t.Errorf("viewer deploy with PIN: %d, want 403", w.Code)
	}
}

func TestTailnet_WrongPINsLockOut(t *testing.T) {
	s, _ := newTailnetServer(t)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	for i := 0; i < pinMaxFailures; i++ {
		tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, "9999")
	}
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, testPIN); w.Code != http.StatusTooManyRequests {
		t.Errorf("the right PIN while locked: %d, want 429", w.Code)
	}
	now = now.Add(pinLockout + time.Second)
	w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, testPIN)
	s.jobs.Wait()
	if w.Code != http.StatusAccepted {
		t.Errorf("the right PIN after the lockout: %d, want 202", w.Code)
	}
}

// A successful PIN resets the count: occasional typos never lock out.
func TestTailnet_RightPINResetsFailures(t *testing.T) {
	s, _ := newTailnetServer(t)
	for round := 0; round < 3; round++ {
		for i := 0; i < pinMaxFailures-1; i++ {
			tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, "9999")
		}
		w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, testPIN)
		s.jobs.Wait()
		if w.Code != http.StatusAccepted {
			t.Fatalf("round %d: the right PIN after %d typos: %d, want 202", round, pinMaxFailures-1, w.Code)
		}
	}
}

// No PIN configured: tailnet mutations are refused, never allowed.
func TestTailnet_NoPINConfiguredRefusesMutations(t *testing.T) {
	s, _ := newTailnetServer(t)
	s.pinHash = nil
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/deployments", adminLogin, testPIN); w.Code != http.StatusUnauthorized {
		t.Errorf("no PIN hash: %d, want 401", w.Code)
	}
}

func TestValidateOperators_TailscaleLoginsUnique(t *testing.T) {
	ops := []Operator{
		{Name: "a", Role: RoleAdmin, Token: strings.Repeat("a", 32), SigningKey: strings.Repeat("k", 32), TailscaleLogin: adminLogin},
		{Name: "b", Role: RoleViewer, Token: strings.Repeat("b", 32), TailscaleLogin: adminLogin},
	}
	if err := validateOperators(ops); err == nil || !strings.Contains(err.Error(), "tailscale") {
		t.Errorf("two operators with one Tailscale login: err = %v, want a tailscale login error", err)
	}
}
