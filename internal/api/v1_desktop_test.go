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

	"github.com/itsivali/prague-infrastructure/internal/events"
	"github.com/itsivali/prague-infrastructure/internal/jobs"
	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Issue #170: laptop automation, system information and the repository
// from the phone. Quick desktop actions run in the request and are audited;
// commands, routines, fetch, pull and checks are jobs on the task lane, so
// they never block (or wait for) a deploy. On the tailnet every POST needs
// the PIN; the shell, pull and reading the clipboard need admin.

type fakeDesktop struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeDesktop) rec(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return f.err
}

func (f *fakeDesktop) called() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, ",")
}

func (f *fakeDesktop) Apps(context.Context) ([]operations.App, error) {
	return []operations.App{{ID: "firefox.desktop", Name: "Firefox"}}, nil
}
func (f *fakeDesktop) Launch(_ context.Context, id string) error { return f.rec("launch " + id) }
func (f *fakeDesktop) Windows(context.Context) ([]operations.Window, error) {
	return []operations.Window{{Address: "0xa", Class: "foot"}}, nil
}
func (f *fakeDesktop) Window(_ context.Context, a, act string) error { return f.rec(act + " " + a) }
func (f *fakeDesktop) Workspace(_ context.Context, n int) error {
	if n < 1 {
		return &operations.InvalidError{}
	}
	return f.rec("workspace")
}
func (f *fakeDesktop) Controls(context.Context) (*operations.Controls, error) {
	v := 0.4
	return &operations.Controls{Volume: &v}, nil
}
func (f *fakeDesktop) SetVolume(context.Context, *float64, *bool) error { return f.rec("volume") }
func (f *fakeDesktop) SetBrightness(context.Context, int) error         { return f.rec("brightness") }
func (f *fakeDesktop) Media(_ context.Context, a string) error          { return f.rec("media " + a) }
func (f *fakeDesktop) Notify(context.Context, string, string) error     { return f.rec("notify") }
func (f *fakeDesktop) Open(_ context.Context, u string) error           { return f.rec("open " + u) }
func (f *fakeDesktop) Clipboard(context.Context) (string, error)        { return "secret", f.rec("clipboard") }
func (f *fakeDesktop) SetClipboard(context.Context, string) error       { return f.rec("copy") }
func (f *fakeDesktop) Command(_ context.Context, c string, _ time.Duration, line func(string)) (*operations.CommandResult, error) {
	line("hello from " + c)
	return &operations.CommandResult{Output: "hello from " + c}, f.rec("shell " + c)
}
func (f *fakeDesktop) Routines() []operations.Routine {
	return []operations.Routine{{Name: "focus", Command: "dnd on"}}
}
func (f *fakeDesktop) Routine(n string) (operations.Routine, bool) {
	return operations.Routine{Name: n}, n == "focus"
}
func (f *fakeDesktop) RunRoutine(_ context.Context, n string, _ time.Duration, _ func(string)) (*operations.CommandResult, error) {
	return &operations.CommandResult{}, f.rec("routine " + n)
}

type fakeRepo struct {
	fakeDesktop
	status operations.RepoStatus
}

func (f *fakeRepo) Status(context.Context) (*operations.RepoStatus, error) { return &f.status, nil }
func (f *fakeRepo) Fetch(context.Context, func(string)) (*operations.CommandResult, error) {
	return &operations.CommandResult{}, f.rec("fetch")
}
func (f *fakeRepo) Pull(context.Context, func(string)) (*operations.CommandResult, error) {
	return &operations.CommandResult{}, f.rec("pull")
}
func (f *fakeRepo) Checks(context.Context) ([]string, error) { return []string{"api-polkit"}, nil }
func (f *fakeRepo) RunCheck(_ context.Context, n string, _ func(string)) (*operations.CommandResult, error) {
	return &operations.CommandResult{}, f.rec("check " + n)
}

func newDesktopServer(t *testing.T) (*Server, *fakeDesktop, *fakeRepo, *recordingAudit) {
	t.Helper()
	s, a := newTailnetServer(t)
	d, r := &fakeDesktop{}, &fakeRepo{}
	s.desktop, s.repo = d, r
	m, err := jobs.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.OnChange = s.publishJob
	s.tasks = m
	t.Cleanup(m.Wait)
	return s, d, r, a
}

// tailnetBody is tailnet with a JSON body.
func tailnetBody(t *testing.T, s *Server, path, body, login, pin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = "@"
	req.Header.Set("Tailscale-User-Login", login)
	req.Header.Set("X-Ivali-PIN", pin)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.TailnetHandler().ServeHTTP(w, req)
	return w
}

func TestDesktop_QuickActionsRunAndAreAudited(t *testing.T) {
	for _, c := range []struct{ path, body, want, audit string }{
		{"/desktop/apps/firefox.desktop/launch", `{}`, "launch firefox.desktop", "launch"},
		{"/desktop/windows/0xa/close", `{}`, "close 0xa", "window-close"},
		{"/desktop/workspace", `{"workspace":2}`, "workspace", "workspace"},
		{"/desktop/volume", `{"level":0.5}`, "volume", "volume"},
		{"/desktop/brightness", `{"percent":30}`, "brightness", "brightness"},
		{"/desktop/media/next", `{}`, "media next", "media"},
		{"/desktop/notify", `{"title":"hi"}`, "notify", "notify"},
		{"/desktop/open", `{"url":"https://example.com"}`, "open https://example.com", "open-url"},
		{"/desktop/clipboard", `{"text":"x"}`, "copy", "clipboard-set"},
	} {
		s, d, _, a := newDesktopServer(t)
		w := tailnetBody(t, s, v1Prefix+c.path, c.body, adminLogin, testPIN)
		if w.Code != http.StatusOK {
			t.Errorf("POST %s: %d %s", c.path, w.Code, w.Body.String())
			continue
		}
		if d.called() != c.want {
			t.Errorf("POST %s ran %q, want %q", c.path, d.called(), c.want)
		}
		entries := a.all()
		if len(entries) == 0 || entries[len(entries)-1].Action != c.audit || entries[len(entries)-1].Actor != "v1-admin" {
			t.Errorf("POST %s audit = %+v", c.path, entries)
		}
	}
}

func TestDesktop_PINRolesAndBadInput(t *testing.T) {
	s, d, _, _ := newDesktopServer(t)
	if w := tailnetBody(t, s, v1Prefix+"/desktop/volume", `{"level":0.5}`, adminLogin, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("without the PIN: %d", w.Code)
	}
	if w := tailnetBody(t, s, v1Prefix+"/desktop/volume", `{"level":0.5}`, viewerLogin, testPIN); w.Code != http.StatusForbidden {
		t.Errorf("as a viewer: %d", w.Code)
	}
	if w := rolesDo(t, s, http.MethodPost, v1Prefix+"/shell", operatorToken); w.Code != http.StatusForbidden {
		t.Errorf("shell as operator: %d, want 403", w.Code)
	}
	if w := rolesDo(t, s, http.MethodPost, v1Prefix+"/desktop/clipboard/read", operatorToken); w.Code != http.StatusForbidden {
		t.Errorf("clipboard read as operator: %d, want 403", w.Code)
	}
	if w := tailnetBody(t, s, v1Prefix+"/desktop/workspace", `{"workspace":0}`, adminLogin, testPIN); w.Code != http.StatusBadRequest {
		t.Errorf("workspace 0: %d, want 400", w.Code)
	}
	if w := tailnetBody(t, s, v1Prefix+"/desktop/volume", `{"level":0.5,"x":1}`, adminLogin, testPIN); w.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d, want 400", w.Code)
	}
	if d.called() != "" {
		t.Errorf("refused requests ran %q", d.called())
	}
}

func TestDesktop_ClipboardReadIsNeverCached(t *testing.T) {
	s, _, _, _ := newDesktopServer(t)
	w := tailnetBody(t, s, v1Prefix+"/desktop/clipboard/read", `{}`, adminLogin, testPIN)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"text":"secret"`) || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("clipboard read: %d %q cache %q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
	}
}

func TestDesktop_ReadsAnswerTheData(t *testing.T) {
	s, _, r, _ := newDesktopServer(t)
	r.status = operations.RepoStatus{Branch: "main", Ahead: 1}
	for path, want := range map[string]string{
		"/desktop/apps":     `"id":"firefox.desktop"`,
		"/desktop/windows":  `"address":"0xa"`,
		"/desktop/controls": `"volume":0.4`,
		"/routines":         `"name":"focus"`,
		"/repo":             `"branch":"main"`,
		"/repo/checks":      `"api-polkit"`,
	} {
		w := tailnet(t, s, http.MethodGet, v1Prefix+path, viewerLogin, "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("GET %s: %d %s, want %s", path, w.Code, w.Body.String(), want)
		}
	}
	// The routine's command is not shown.
	if w := tailnet(t, s, http.MethodGet, v1Prefix+"/routines", viewerLogin, ""); strings.Contains(w.Body.String(), "dnd on") {
		t.Errorf("routines show the command: %s", w.Body.String())
	}
}

// A task is a job on its own lane: it runs while a deploy holds the
// operations lane, and its output is the job's result and log.
func TestDesktop_ShellIsATaskBesideADeploy(t *testing.T) {
	s, d, _, _ := newDesktopServer(t)
	release := make(chan struct{})
	_, err := s.jobs.Submit("deploy", "v1-admin", "r", nil, time.Minute, func(context.Context) (any, error) {
		<-release
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer close(release)

	w := tailnetBody(t, s, v1Prefix+"/shell", `{"command":"uptime"}`, adminLogin, testPIN)
	if w.Code != http.StatusAccepted {
		t.Fatalf("shell during a deploy: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Data jobs.Job `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	s.tasks.Wait()
	if d.called() != "shell uptime" {
		t.Errorf("ran %q", d.called())
	}
	j, err := s.tasks.Get(body.Data.ID)
	if err != nil || j.State != jobs.Succeeded || j.Kind != "shell" || j.Params["command"] != "uptime" || !strings.Contains(string(j.Result), "hello from uptime") {
		t.Errorf("job = %+v %v", j, err)
	}
	if !hasJobLog(s.bus.HistoryByType(events.EventJobLog), body.Data.ID, "hello from uptime") {
		t.Errorf("no job.log line for the shell's output")
	}

	if w := tailnetBody(t, s, v1Prefix+"/shell", `{"command":"x","timeout_seconds":99999}`, adminLogin, testPIN); w.Code != http.StatusBadRequest {
		t.Errorf("a 99999 s timeout: %d, want 400", w.Code)
	}
}

func TestDesktop_RoutinesAndRepoTasks(t *testing.T) {
	s, _, r, _ := newDesktopServer(t)
	if w := tailnetBody(t, s, v1Prefix+"/routines/nope/run", `{}`, adminLogin, testPIN); w.Code != http.StatusNotFound {
		t.Errorf("unknown routine: %d", w.Code)
	}
	for _, c := range []struct{ path, body string }{
		{"/routines/focus/run", `{}`},
		{"/repo/fetch", `{}`},
		{"/repo/checks", `{"name":"api-polkit"}`},
	} {
		if w := tailnetBody(t, s, v1Prefix+c.path, c.body, adminLogin, testPIN); w.Code != http.StatusAccepted {
			t.Errorf("POST %s: %d %s", c.path, w.Code, w.Body.String())
		}
		s.tasks.Wait()
	}
	if w := tailnetBody(t, s, v1Prefix+"/repo/checks", `{"name":"nope"}`, adminLogin, testPIN); w.Code != http.StatusBadRequest {
		t.Errorf("unknown check: %d, want 400", w.Code)
	}
	// Pull: refused with tracked changes, allowed with only untracked ones.
	r.status.Changes = []operations.FileChange{{Status: ".M", Path: "flake.nix"}}
	if w := tailnetBody(t, s, v1Prefix+"/repo/pull", `{}`, adminLogin, testPIN); w.Code != http.StatusConflict {
		t.Errorf("dirty pull: %d, want 409", w.Code)
	}
	r.status.Changes = []operations.FileChange{{Status: "??", Path: "notes.txt"}}
	if w := tailnetBody(t, s, v1Prefix+"/repo/pull", `{}`, adminLogin, testPIN); w.Code != http.StatusAccepted {
		t.Errorf("pull: %d", w.Code)
	}
	s.tasks.Wait()
	if got := r.called(); got != "fetch,check api-polkit,pull" {
		t.Errorf("repo ran %q", got)
	}
}

func hasJobLog(evs []events.Event, job, text string) bool {
	for _, e := range evs {
		if e.Metadata["job"] == job && e.Message == text {
			return true
		}
	}
	return false
}
