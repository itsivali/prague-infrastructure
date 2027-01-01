package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

type fakeFocus struct {
	mu     sync.Mutex
	active *operations.FocusState
	calls  []string
	warn   []string // warnings every change reports
}

var fakeModes = []operations.FocusMode{
	{Name: "work", Label: "Work", Silence: true},
	{Name: "sleep", Label: "Sleep", Silence: true, ShortcutNames: []string{"Bedtime"}},
}

func (f *fakeFocus) Modes() []operations.FocusMode { return fakeModes }
func (f *fakeFocus) Mode(name string) (operations.FocusMode, bool) {
	for _, m := range fakeModes {
		if strings.EqualFold(name, m.Name) || strings.EqualFold(name, m.Label) || (len(m.ShortcutNames) > 0 && strings.EqualFold(name, m.ShortcutNames[0])) {
			return m, true
		}
	}
	return operations.FocusMode{}, false
}
func (f *fakeFocus) status() *operations.FocusStatus {
	return &operations.FocusStatus{Modes: fakeModes, Active: f.active, Warnings: f.warn}
}
func (f *fakeFocus) Status(context.Context) (*operations.FocusStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status(), nil
}
func (f *fakeFocus) Expire(context.Context) {}
func (f *fakeFocus) On(_ context.Context, name string, until *time.Time, by, source string) (*operations.FocusStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.Mode(name)
	if !ok {
		return nil, &operations.InvalidError{}
	}
	f.calls = append(f.calls, "on "+m.Name+" "+source)
	f.active = &operations.FocusState{Mode: m.Name, Until: until, By: by, Source: source}
	return f.status(), nil
}
func (f *fakeFocus) Off(_ context.Context, mode string) (*operations.FocusStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "off "+mode)
	if f.active != nil && (mode == "" || strings.EqualFold(mode, f.active.Mode) || strings.EqualFold(mode, "Work") && f.active.Mode == "work") {
		f.active = nil
	}
	return f.status(), nil
}

func newFocusServer(t *testing.T) (*Server, *fakeFocus) {
	t.Helper()
	s, _ := newScheduleServer(t)
	s.jobsDir = t.TempDir() + "/jobs"
	f := &fakeFocus{}
	s.focus = f
	return s, f
}

func shortcut(t *testing.T, s *Server, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, v1Prefix+"/focus/shortcut", strings.NewReader(body))
	req.RemoteAddr = "@"
	req.Header.Set("Tailscale-User-Login", adminLogin)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(shortcutTokenHeader, token)
	}
	w := httptest.NewRecorder()
	s.TailnetHandler().ServeHTTP(w, req)
	return w
}

func TestFocus_OnForMinutesAndOffWithThePIN(t *testing.T) {
	s, f := newFocusServer(t)
	if w := tailnetBody(t, s, v1Prefix+"/focus", `{"mode":"work","minutes":60}`, adminLogin, ""); w.Code == http.StatusOK {
		t.Errorf("turned Focus on without the PIN")
	}
	for _, body := range []string{`{"mode":"work","minutes":0,"until":"2020-01-01T00:00:00Z"}`, `{"mode":"work","minutes":99999}`, `{"mode":"work","minutes":5,"until":"2099-01-01T00:00:00Z"}`} {
		if w := tailnetBody(t, s, v1Prefix+"/focus", body, adminLogin, testPIN); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, w.Code)
		}
	}
	w := tailnetBody(t, s, v1Prefix+"/focus", `{"mode":"work","minutes":60}`, adminLogin, testPIN)
	if w.Code != http.StatusOK || f.active == nil || f.active.Until == nil || time.Until(*f.active.Until) < 59*time.Minute {
		t.Fatalf("on: %d %s %+v", w.Code, w.Body.String(), f.active)
	}
	if w := tailnet(t, s, http.MethodGet, v1Prefix+"/focus", viewerLogin, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"mode":"work"`) || !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Errorf("get: %d %s", w.Code, w.Body.String())
	}
	if w := tailnetMethod(t, s, http.MethodDelete, v1Prefix+"/focus", ``, adminLogin, testPIN); w.Code != http.StatusOK || f.active != nil {
		t.Errorf("off: %d %s", w.Code, w.Body.String())
	}
}

func TestFocus_ShortcutNeedsItsToken(t *testing.T) {
	s, f := newFocusServer(t)
	if w := shortcut(t, s, "", `{"focus":"Work","state":"on"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("no token configured: %d", w.Code)
	}
	w := tailnetBody(t, s, v1Prefix+"/focus/shortcut-token", `{}`, adminLogin, testPIN)
	if w.Code != http.StatusCreated || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Data struct{ Token string } `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	tok := created.Data.Token
	if !strings.HasPrefix(tok, "ift_") || len(tok) != 68 {
		t.Fatalf("token = %q", tok)
	}

	if w := shortcut(t, s, "ift_wrong", `{"focus":"Work","state":"on"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", w.Code)
	}
	if w := shortcut(t, s, tok, `{"focus":"Bedtime","state":"on"}`); w.Code != http.StatusOK || f.active == nil || f.active.Mode != "sleep" || f.active.Source != "shortcut" || f.active.Until != nil {
		t.Fatalf("on via shortcut name: %d %s %+v", w.Code, w.Body.String(), f.active)
	}
	if w := shortcut(t, s, tok, `{"focus":"Work","state":"off"}`); w.Code != http.StatusOK || f.active == nil {
		t.Errorf("Work off ended Sleep: %d %+v", w.Code, f.active)
	}
	if w := shortcut(t, s, tok, `{"focus":"Sleep","state":"maybe"}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad state: %d", w.Code)
	}
	if w := tailnet(t, s, http.MethodGet, v1Prefix+"/focus", adminLogin, ""); !strings.Contains(w.Body.String(), `"configured":true`) {
		t.Errorf("token not reported: %s", w.Body.String())
	}

	// Not an operator on the tailnet: refused even with the token.
	req := httptest.NewRequest(http.MethodPost, v1Prefix+"/focus/shortcut", strings.NewReader(`{"focus":"Sleep","state":"off"}`))
	req.RemoteAddr = "@"
	req.Header.Set("Tailscale-User-Login", "stranger@example.org")
	req.Header.Set(shortcutTokenHeader, tok)
	rw := httptest.NewRecorder()
	s.TailnetHandler().ServeHTTP(rw, req)
	if rw.Code != http.StatusUnauthorized {
		t.Errorf("stranger with the token: %d", rw.Code)
	}

	// Revoked: the token stops working.
	if w := tailnetMethod(t, s, http.MethodDelete, v1Prefix+"/focus/shortcut-token", ``, adminLogin, testPIN); w.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d", w.Code)
	}
	if w := shortcut(t, s, tok, `{"focus":"Sleep","state":"off"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("revoked token: %d", w.Code)
	}
}

func TestSchedules_FocusWindowAcrossMidnight(t *testing.T) {
	s, f := newFocusServer(t)
	if w := tailnetBody(t, s, v1Prefix+"/schedules", `{"focus":"sleep","time":"23:00"}`, adminLogin, testPIN); w.Code != http.StatusBadRequest {
		t.Errorf("focus schedule without an end: %d", w.Code)
	}
	if w := tailnetBody(t, s, v1Prefix+"/schedules", `{"focus":"sleep","routine":"focus","time":"23:00","end":"07:00"}`, adminLogin, testPIN); w.Code != http.StatusBadRequest {
		t.Errorf("both routine and focus: %d", w.Code)
	}
	loc := time.Local
	created := time.Date(2026, 12, 31, 12, 0, 0, 0, loc)
	if err := s.schedules.add(Schedule{ID: "cccccccccccc", Focus: "sleep", Time: "23:00", End: "07:00", Enabled: true, Actor: "willis", Created: created}); err != nil {
		t.Fatal(err)
	}
	// The API was down at 23:00; at 02:00 the window is still open.
	s.scheduleTick(time.Date(2027, 1, 1, 2, 0, 0, 0, loc))
	if f.active == nil || f.active.Mode != "sleep" || f.active.Source != "schedule" || f.active.Until == nil ||
		!f.active.Until.Equal(time.Date(2027, 1, 1, 7, 0, 0, 0, loc)) {
		t.Fatalf("active = %+v", f.active)
	}
	// Turned off by hand at 03:00: not turned back on in the same window.
	f.active = nil
	s.scheduleTick(time.Date(2027, 1, 1, 3, 0, 0, 0, loc))
	if f.active != nil {
		t.Errorf("turned back on in the same window")
	}
	// After the window: nothing until 23:00.
	s.scheduleTick(time.Date(2027, 1, 1, 8, 0, 0, 0, loc))
	if f.active != nil {
		t.Errorf("on after its end")
	}
	s.scheduleTick(time.Date(2027, 1, 1, 23, 0, 30, 0, loc))
	if f.active == nil {
		t.Errorf("did not start the next night")
	}
}

// iOS Shortcuts sends {focus, state} in many shapes, depending on how the
// shortcut was built; each is accepted, and each mistake is named.
func TestFocus_ShortcutBodyShapes(t *testing.T) {
	s, f := newFocusServer(t)
	w := tailnetBody(t, s, v1Prefix+"/focus/shortcut-token", `{}`, adminLogin, testPIN)
	var created struct {
		Data struct{ Token string } `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	tok := created.Data.Token

	for _, c := range []struct {
		body   string
		active string // "" when it should be off afterwards
	}{
		{`{"focus":"Work","state":"on"}`, "work"},
		{`{"Focus":" Work ","State":"On "}`, "work"},
		{`{"focus":"work","state":false}`, ""},
		{`{"focus":"Sleep","state":true,"extra":"ignored"}`, "sleep"},
		{`{"focus":"Sleep","state":0}`, ""},
		{`{"focus":"Bedtime","state":"Turning On"}`, "sleep"},
		{`focus=Sleep&state=off`, ""},
	} {
		if w := shortcut(t, s, tok, c.body); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body.String())
			continue
		}
		got := ""
		if f.active != nil {
			got = f.active.Mode
		}
		if got != c.active {
			t.Errorf("%s: active %q, want %q", c.body, got, c.active)
		}
	}

	for _, c := range []struct{ body, want string }{
		{`{"focus":"Work"}`, "state is missing or empty"},
		{`{"focus":"Work","state":""}`, "state is missing or empty"},
		{`{"focus":"Work","state":"maybe"}`, `state was \"maybe\"`},
		{`{"focus":"Work","state":{"focus":"Work","state":"on"}}`, `state was \"{`},
		{`{"state":"on"}`, "focus is missing or empty"},
		{`{"focus":{"focus":"Work"},"state":"on"}`, "use Get Dictionary Value"},
		{`{"focus":"Driving","state":"on"}`, `no laptop Focus mode \"Driving\"; known: Work, Sleep`},
		{`{"focus":`, "not valid JSON"},
	} {
		w := shortcut(t, s, tok, c.body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s, want 400 containing %s", c.body, w.Code, w.Body.String(), c.want)
		}
	}

	// Query parameters work too (a Shortcut that only sets the URL).
	req := httptest.NewRequest(http.MethodPost, v1Prefix+"/focus/shortcut?focus=Work&state=on", nil)
	req.RemoteAddr = "@"
	req.Header.Set("Tailscale-User-Login", adminLogin)
	req.Header.Set(shortcutTokenHeader, tok)
	rw := httptest.NewRecorder()
	s.TailnetHandler().ServeHTTP(rw, req)
	if rw.Code != http.StatusOK || f.active == nil || f.active.Mode != "work" {
		t.Errorf("query parameters: %d %s", rw.Code, rw.Body.String())
	}
}

func TestFocusPush_OnlyForHalfAppliedChangesFromAfar(t *testing.T) {
	st := &operations.FocusStatus{Modes: fakeModes, Warnings: []string{"silence notifications: exited with status 1"}}
	p, ok := focusPush("work", "on", "shortcut", st, "https://prague.example/")
	if !ok || p.Priority != 4 || p.Click != "https://prague.example/#focus" || !strings.Contains(p.Title, "Work Focus not fully applied") ||
		!strings.Contains(p.Message, "Work Focus was turned on from your iPhone") || !strings.Contains(p.Message, "• silence notifications") {
		t.Errorf("push = %+v %v", p, ok)
	}
	if _, ok := focusPush("work", "on", "app", st, ""); ok {
		t.Errorf("pushed for a change made in the app")
	}
	if _, ok := focusPush("work", "on", "shortcut", &operations.FocusStatus{Modes: fakeModes}, ""); ok {
		t.Errorf("pushed for a change that fully applied")
	}
}

func TestFocus_ShortcutWithWarningsPushesToThePhone(t *testing.T) {
	s, f := newFocusServer(t)
	n := &fakeNotifier{pushes: make(chan Push, 4)}
	s.notifier = n
	w := tailnetBody(t, s, v1Prefix+"/focus/shortcut-token", `{}`, adminLogin, testPIN)
	var created struct {
		Data struct{ Token string } `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	if w := shortcut(t, s, created.Data.Token, `{"focus":"Work","state":"on"}`); w.Code != http.StatusOK {
		t.Fatalf("clean change: %d", w.Code)
	}
	f.warn = []string{"keep awake: Failed to find executable caelestia"}
	if w := shortcut(t, s, created.Data.Token, `{"focus":"Sleep","state":"on"}`); w.Code != http.StatusOK {
		t.Fatalf("half-applied change: %d", w.Code)
	}
	select {
	case p := <-n.pushes:
		if !strings.Contains(p.Title, "Sleep Focus not fully applied") || !strings.Contains(p.Message, "keep awake") {
			t.Errorf("push = %+v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no push for a half-applied Focus change")
	}
	select {
	case p := <-n.pushes:
		t.Errorf("a second push (the clean change?): %+v", p)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSchedules_HalfAppliedFocusPushes(t *testing.T) {
	s, f := newFocusServer(t)
	n := &fakeNotifier{pushes: make(chan Push, 4)}
	s.notifier = n
	f.warn = []string{"brightness: no backlight"}
	loc := time.Local
	if err := s.schedules.add(Schedule{ID: "dddddddddddd", Focus: "sleep", Time: "23:00", End: "07:00", Enabled: true, Actor: "w", Created: time.Date(2026, 12, 31, 12, 0, 0, 0, loc)}); err != nil {
		t.Fatal(err)
	}
	s.scheduleTick(time.Date(2026, 12, 31, 23, 0, 10, 0, loc))
	select {
	case p := <-n.pushes:
		if !strings.Contains(p.Message, "Sleep Focus was turned on by a schedule") {
			t.Errorf("push = %+v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no push for a half-applied scheduled Focus")
	}
}
