package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Issue #154: laptop actions from the phone. Lock and screenshot need the
// operator role, reboot and power off admin; on the tailnet each is
// confirmed with the PIN like every mutation. Lock, reboot and power off
// are background jobs; reboot and power off are refused while a deploy
// holds the deploy lock, so they never cut a switch in half. A screenshot
// is returned directly as a JPEG, never stored, and audited.

type fakeLaptop struct {
	mu    sync.Mutex
	calls []string
	img   []byte
	err   error
}

func (f *fakeLaptop) record(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return f.err
}
func (f *fakeLaptop) Lock(context.Context) error     { return f.record("lock") }
func (f *fakeLaptop) Reboot(context.Context) error   { return f.record("reboot") }
func (f *fakeLaptop) PowerOff(context.Context) error { return f.record("poweroff") }
func (f *fakeLaptop) Screenshot(_ context.Context, preview bool) ([]byte, error) {
	if preview {
		return f.img, f.record("preview")
	}
	return f.img, f.record("screenshot")
}
func (f *fakeLaptop) called() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, ",")
}

func newLaptopServer(t *testing.T) (*Server, *fakeLaptop, *recordingAudit) {
	t.Helper()
	s, a := newTailnetServer(t)
	f := &fakeLaptop{img: []byte("\xff\xd8\xff\xe0jpeg")}
	s.laptop = f
	s.deployBusy = func() bool { return false }
	return s, f, a
}

func TestLaptop_JobsRunTheAction(t *testing.T) {
	for _, c := range []struct{ path, kind string }{
		{"/laptop/lock", "lock"},
		{"/laptop/reboot", "reboot"},
		{"/laptop/poweroff", "poweroff"},
	} {
		s, f, _ := newLaptopServer(t)
		w := tailnet(t, s, http.MethodPost, v1Prefix+c.path, adminLogin, testPIN)
		s.jobs.Wait()
		if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"kind":"`+c.kind+`"`) {
			t.Errorf("POST %s: %d %s, want 202 kind %s", c.path, w.Code, w.Body.String(), c.kind)
		}
		if f.called() != c.kind {
			t.Errorf("POST %s ran %q", c.path, f.called())
		}
	}
}

func TestLaptop_RolesAndPIN(t *testing.T) {
	s, f, _ := newLaptopServer(t)
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/laptop/lock", viewerLogin, testPIN); w.Code != http.StatusForbidden {
		t.Errorf("viewer lock: %d, want 403", w.Code)
	}
	if w := rolesDo(t, s, http.MethodPost, v1Prefix+"/laptop/reboot", operatorToken); w.Code != http.StatusForbidden {
		t.Errorf("operator reboot: %d, want 403", w.Code)
	}
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/laptop/poweroff", adminLogin, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("power off without the PIN: %d, want 401", w.Code)
	}
	if w := tailnet(t, s, http.MethodPost, v1Prefix+"/laptop/screenshot", adminLogin, "0000"); w.Code != http.StatusUnauthorized {
		t.Errorf("screenshot with a wrong PIN: %d, want 401", w.Code)
	}
	s.jobs.Wait()
	if f.called() != "" {
		t.Errorf("a refused request ran %q", f.called())
	}
}

func TestLaptop_PowerRefusedDuringADeploy(t *testing.T) {
	for _, path := range []string{"/laptop/reboot", "/laptop/poweroff"} {
		s, f, _ := newLaptopServer(t)
		s.deployBusy = func() bool { return true }
		w := tailnet(t, s, http.MethodPost, v1Prefix+path, adminLogin, testPIN)
		s.jobs.Wait()
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "deploy") {
			t.Errorf("POST %s during a deploy: %d %s, want 409 naming the deploy", path, w.Code, w.Body.String())
		}
		if f.called() != "" {
			t.Errorf("POST %s during a deploy ran %q", path, f.called())
		}
	}
	// Locking does not interrupt anything: allowed during a deploy.
	s, f, _ := newLaptopServer(t)
	s.deployBusy = func() bool { return true }
	tailnet(t, s, http.MethodPost, v1Prefix+"/laptop/lock", adminLogin, testPIN)
	s.jobs.Wait()
	if f.called() != "lock" {
		t.Errorf("lock during a deploy ran %q, want lock", f.called())
	}
}

func TestLaptop_ScreenshotIsAJPEGNeverCached(t *testing.T) {
	s, f, a := newLaptopServer(t)
	w := tailnet(t, s, http.MethodPost, v1Prefix+"/laptop/screenshot", adminLogin, testPIN)
	if w.Code != http.StatusOK || w.Body.String() != string(f.img) {
		t.Fatalf("screenshot: %d %q", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type %q, want image/jpeg", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", cc)
	}
	var audited bool
	for _, e := range a.all() {
		if e.Action == "screenshot" && e.Actor == "v1-admin" && e.Result == "success" {
			audited = true
		}
	}
	if !audited {
		t.Errorf("the screenshot was not audited: %+v", a.all())
	}
}

// A live view's frames are previews, audited once per caller per
// previewAuditEvery instead of once a frame.
func TestLaptop_PreviewFramesAreAuditedOncePerWindow(t *testing.T) {
	s, f, a := newLaptopServer(t)
	for range 3 {
		if w := tailnetBody(t, s, v1Prefix+"/laptop/screenshot", `{"preview":true}`, adminLogin, testPIN); w.Code != http.StatusOK {
			t.Fatalf("preview: %d %s", w.Code, w.Body.String())
		}
	}
	if f.called() != "preview,preview,preview" {
		t.Errorf("laptop ran %q", f.called())
	}
	n := 0
	for _, e := range a.all() {
		if e.Action == "screen-preview" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d screen-preview audit entries for 3 frames, want 1", n)
	}
	if !s.previews.due("v1-admin", time.Now().Add(previewAuditEvery+time.Second)) {
		t.Errorf("a preview after the window is not audited")
	}
}

func TestLaptop_ScreenshotWithoutASession(t *testing.T) {
	s, f, a := newLaptopServer(t)
	f.err = operations.ErrNoGraphicalSession
	w := tailnet(t, s, http.MethodPost, v1Prefix+"/laptop/screenshot", adminLogin, testPIN)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "no graphical session") {
		t.Errorf("no session: %d %s, want 503 saying so", w.Code, w.Body.String())
	}
	f.err = errors.New("grim exploded: /secret/path")
	w = tailnet(t, s, http.MethodPost, v1Prefix+"/laptop/screenshot", adminLogin, testPIN)
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "/secret/path") {
		t.Errorf("failure: %d %s, want 500 without details", w.Code, w.Body.String())
	}
	var failed bool
	for _, e := range a.all() {
		if e.Action == "screenshot" && e.Result == "failure" {
			failed = true
		}
	}
	if !failed {
		t.Error("a failed screenshot was not audited")
	}
}
