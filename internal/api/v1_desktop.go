package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/events"
	"github.com/itsivali/prague-infrastructure/internal/jobs"
	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Laptop automation, system information and the repository from the
// phone (issue #170). Roles are in v1Routes; on the tailnet every POST is
// confirmed with the PIN like every mutation.
//
//   - Quick desktop actions (launch an app, volume, media, a window…) run
//     in the request and are audited one by one.
//   - Commands, routines, fetch, pull and checks are background jobs on
//     their own lane (s.tasks), so a long check never blocks a deploy or a
//     rollback; one task runs at a time. Their output streams as job.log
//     events and its tail is the job's result.

const (
	desktopTimeout      = 15 * time.Second
	defaultShellTimeout = 10 * time.Minute
	maxShellTimeout     = 2 * time.Hour
	routineTimeout      = 30 * time.Minute
	maxTextBody         = 80 << 10 // clipboard text and its JSON quoting
)

// taskLane is the job manager for tasks: s.tasks, or the operations lane
// when there is none (tests).
func (s *Server) taskLane() *jobs.Manager {
	if s.tasks != nil {
		return s.tasks
	}
	return s.jobs
}

// desktopError answers a refused or failed desktop action.
func (s *Server) desktopError(w http.ResponseWriter, r *http.Request, op string, err error) {
	var inv *operations.InvalidError
	var exit *operations.ExitError
	switch {
	case errors.As(err, &inv):
		s.v1Error(w, r, http.StatusBadRequest, "bad_request", inv.Error())
	case errors.Is(err, operations.ErrDirty):
		s.v1Error(w, r, http.StatusConflict, "conflict", err.Error())
	case errors.As(err, &exit):
		// The session tool's own words (hyprctl, wpctl…): operator-facing
		// and about the operator's own desktop.
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", op+": "+exit.Error())
	default:
		s.v1Internal(w, r, op, err)
	}
}

// quick runs one desktop action in the request and audits it.
func (s *Server) quick(w http.ResponseWriter, r *http.Request, action, target string, fn func(ctx context.Context) (any, error)) {
	if s.desktop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "desktop automation is unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), desktopTimeout)
	defer cancel()
	out, err := fn(ctx)
	entry := operations.AuditEntry{
		Timestamp: time.Now(),
		Actor:     callerOf(r).Name,
		Action:    action,
		Target:    target,
		Source:    "api",
		Result:    "success",
	}
	if err != nil {
		entry.Result, entry.Error = "failure", err.Error()
	}
	if s.audit != nil {
		_ = s.audit.Log(r.Context(), entry)
	}
	if err != nil {
		s.desktopError(w, r, action, err)
		return
	}
	if out == nil {
		out = map[string]string{"action": action}
	}
	s.v1Write(w, r, http.StatusOK, out)
}

// task runs a session command as a job on the task lane, streaming its
// output lines as the job's log.
func (s *Server) task(w http.ResponseWriter, r *http.Request, kind string, params map[string]string, timeout time.Duration,
	fn func(ctx context.Context, line func(string)) (*operations.CommandResult, error)) {
	m := s.taskLane()
	if m == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "background operations are unavailable")
		return
	}
	s.submitOn(m, w, r, kind, params, timeout, s.taskFunc(fn))
}

// taskFunc is a session command as a job: its lines become job.log events
// and its result the job's.
func (s *Server) taskFunc(fn func(ctx context.Context, line func(string)) (*operations.CommandResult, error)) jobs.Func {
	return func(ctx context.Context) (any, error) {
		id := jobs.IDFromContext(ctx)
		line := func(l string) {
			if s.bus != nil {
				s.bus.Emit(events.EventJobLog, "api", truncate(l, maxLogLine), events.SeverityInfo, map[string]string{"job": id})
			}
		}
		res, err := fn(ctx, line)
		if res == nil {
			return nil, err
		}
		return res, err
	}
}

// ── System ──────────────────────────────────────────────────────────────

// GET /api/v1/system
func (s *Server) v1System(w http.ResponseWriter, r *http.Request) {
	if s.sysinfo == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "system information is unavailable")
		return
	}
	info, err := s.sysinfo.Info(r.Context())
	if err != nil {
		s.v1Internal(w, r, "system info", err)
		return
	}
	s.v1Write(w, r, http.StatusOK, info)
}

// ── Desktop reads ───────────────────────────────────────────────────────

func (s *Server) desktopRead(w http.ResponseWriter, r *http.Request, op string, fn func(ctx context.Context) (any, error)) {
	if s.desktop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "desktop automation is unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), desktopTimeout)
	defer cancel()
	out, err := fn(ctx)
	if err != nil {
		s.desktopError(w, r, op, err)
		return
	}
	s.v1Write(w, r, http.StatusOK, out)
}

// GET /api/v1/desktop/apps
func (s *Server) v1DesktopApps(w http.ResponseWriter, r *http.Request) {
	s.desktopRead(w, r, "list apps", func(ctx context.Context) (any, error) { return s.desktop.Apps(ctx) })
}

// GET /api/v1/desktop/windows
func (s *Server) v1DesktopWindows(w http.ResponseWriter, r *http.Request) {
	s.desktopRead(w, r, "list windows", func(ctx context.Context) (any, error) { return s.desktop.Windows(ctx) })
}

// GET /api/v1/desktop/controls
func (s *Server) v1DesktopControls(w http.ResponseWriter, r *http.Request) {
	s.desktopRead(w, r, "read controls", func(ctx context.Context) (any, error) { return s.desktop.Controls(ctx) })
}

// ── Desktop actions ─────────────────────────────────────────────────────

// POST /api/v1/desktop/apps/{id}/launch
func (s *Server) v1DesktopLaunch(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	s.quick(w, r, "launch", id, func(ctx context.Context) (any, error) {
		return map[string]string{"launched": id}, s.desktop.Launch(ctx, id)
	})
}

// POST /api/v1/desktop/windows/{address}/focus and …/close
func (s *Server) v1DesktopWindowFocus(w http.ResponseWriter, r *http.Request) {
	s.windowAction(w, r, "focus")
}

func (s *Server) v1DesktopWindowClose(w http.ResponseWriter, r *http.Request) {
	s.windowAction(w, r, "close")
}

func (s *Server) windowAction(w http.ResponseWriter, r *http.Request, action string) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	addr := r.PathValue("address")
	s.quick(w, r, "window-"+action, addr, func(ctx context.Context) (any, error) {
		return nil, s.desktop.Window(ctx, addr, action)
	})
}

// POST /api/v1/desktop/workspace {"workspace": N}
func (s *Server) v1DesktopWorkspace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Workspace int `json:"workspace"`
	}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	s.quick(w, r, "workspace", "", func(ctx context.Context) (any, error) {
		return nil, s.desktop.Workspace(ctx, body.Workspace)
	})
}

// POST /api/v1/desktop/volume {"level": 0–1, "muted": bool}, either or both
func (s *Server) v1DesktopVolume(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Level *float64 `json:"level"`
		Muted *bool    `json:"muted"`
	}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	s.quick(w, r, "volume", "default sink", func(ctx context.Context) (any, error) {
		if err := s.desktop.SetVolume(ctx, body.Level, body.Muted); err != nil {
			return nil, err
		}
		return s.desktop.Controls(ctx)
	})
}

// POST /api/v1/desktop/brightness {"percent": 1–100}
func (s *Server) v1DesktopBrightness(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Percent int `json:"percent"`
	}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	s.quick(w, r, "brightness", "backlight", func(ctx context.Context) (any, error) {
		if err := s.desktop.SetBrightness(ctx, body.Percent); err != nil {
			return nil, err
		}
		return s.desktop.Controls(ctx)
	})
}

// POST /api/v1/desktop/media/{action}: play-pause, next, previous, stop
func (s *Server) v1DesktopMedia(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	action := r.PathValue("action")
	s.quick(w, r, "media", action, func(ctx context.Context) (any, error) {
		if err := s.desktop.Media(ctx, action); err != nil {
			return nil, err
		}
		return s.desktop.Controls(ctx)
	})
}

// POST /api/v1/desktop/notify {"title", "body"}
func (s *Server) v1DesktopNotify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	s.quick(w, r, "notify", "", func(ctx context.Context) (any, error) {
		return nil, s.desktop.Notify(ctx, body.Title, body.Body)
	})
}

// POST /api/v1/desktop/open {"url"}
func (s *Server) v1DesktopOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	s.quick(w, r, "open-url", body.URL, func(ctx context.Context) (any, error) {
		return nil, s.desktop.Open(ctx, body.URL)
	})
}

// POST /api/v1/desktop/clipboard {"text"} — copy to the laptop.
func (s *Server) v1DesktopClipboardSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !s.decodeText(w, r, &body) {
		return
	}
	s.quick(w, r, "clipboard-set", "", func(ctx context.Context) (any, error) {
		return nil, s.desktop.SetClipboard(ctx, body.Text)
	})
}

// POST /api/v1/desktop/clipboard/read — the laptop's clipboard text. A
// POST (with the PIN) because it may hold a password; never cached.
func (s *Server) v1DesktopClipboardRead(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.quick(w, r, "clipboard-read", "", func(ctx context.Context) (any, error) {
		text, err := s.desktop.Clipboard(ctx)
		return map[string]string{"text": text}, err
	})
}

// decodeText is decodeStrict for the one body larger than maxJobBody.
func (s *Server) decodeText(w http.ResponseWriter, r *http.Request, dst any) bool {
	return s.decodeStrictLimit(w, r, dst, maxTextBody)
}

// ── Commands and routines ───────────────────────────────────────────────

// POST /api/v1/shell {"command", "timeout_seconds"} — admin. Runs the
// command line in the session with bash -lc from the home directory.
func (s *Server) v1Shell(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command        string `json:"command"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	if s.desktop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "desktop automation is unavailable")
		return
	}
	if body.Command == "" || len(body.Command) > 4096 {
		s.v1Error(w, r, http.StatusBadRequest, "bad_request", "command must be 1 to 4096 characters")
		return
	}
	timeout := defaultShellTimeout
	if body.TimeoutSeconds != 0 {
		timeout = time.Duration(body.TimeoutSeconds) * time.Second
		if timeout < time.Second || timeout > maxShellTimeout {
			s.v1Error(w, r, http.StatusBadRequest, "bad_request", "timeout_seconds must be from 1 to 7200")
			return
		}
	}
	s.task(w, r, "shell", map[string]string{"command": body.Command}, timeout+10*time.Second,
		func(ctx context.Context, line func(string)) (*operations.CommandResult, error) {
			return s.desktop.Command(ctx, body.Command, timeout, line)
		})
}

// GET /api/v1/routines
func (s *Server) v1Routines(w http.ResponseWriter, r *http.Request) {
	if s.desktop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "desktop automation is unavailable")
		return
	}
	s.v1Write(w, r, http.StatusOK, s.desktop.Routines())
}

// POST /api/v1/routines/{name}/run — a routine declared in Nix.
func (s *Server) v1RoutineRun(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	if s.desktop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "desktop automation is unavailable")
		return
	}
	name := r.PathValue("name")
	if _, ok := s.desktop.Routine(name); !ok {
		s.v1Error(w, r, http.StatusNotFound, "not_found", "no such routine")
		return
	}
	s.task(w, r, "routine", map[string]string{"routine": name}, routineTimeout+10*time.Second,
		func(ctx context.Context, line func(string)) (*operations.CommandResult, error) {
			return s.desktop.RunRoutine(ctx, name, routineTimeout, line)
		})
}

// ── Repository ──────────────────────────────────────────────────────────

func (s *Server) repoUnavailable(w http.ResponseWriter, r *http.Request) bool {
	if s.repo == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "the repository is unavailable")
		return true
	}
	return false
}

// GET /api/v1/repo
func (s *Server) v1Repo(w http.ResponseWriter, r *http.Request) {
	if s.repoUnavailable(w, r) {
		return
	}
	st, err := s.repo.Status(r.Context())
	if err != nil {
		s.v1Internal(w, r, "repo status", err)
		return
	}
	s.v1Write(w, r, http.StatusOK, st)
}

// POST /api/v1/repo/fetch
func (s *Server) v1RepoFetch(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) || s.repoUnavailable(w, r) {
		return
	}
	s.task(w, r, "fetch", nil, operations.FetchTimeout+10*time.Second, s.repo.Fetch)
}

// POST /api/v1/repo/pull — fast-forward only; 409 with tracked changes.
func (s *Server) v1RepoPull(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) || s.repoUnavailable(w, r) {
		return
	}
	// Refuse a dirty tree now rather than as a failed job.
	if st, err := s.repo.Status(r.Context()); err == nil {
		for _, c := range st.Changes {
			if c.Status != "??" {
				s.v1Error(w, r, http.StatusConflict, "conflict", operations.ErrDirty.Error())
				return
			}
		}
	}
	s.task(w, r, "pull", nil, operations.PullTimeout+10*time.Second, s.repo.Pull)
}

// GET /api/v1/repo/checks — the flake's check names.
func (s *Server) v1RepoChecks(w http.ResponseWriter, r *http.Request) {
	if s.repoUnavailable(w, r) {
		return
	}
	names, err := s.repo.Checks(r.Context())
	if err != nil {
		s.desktopError(w, r, "list checks", err)
		return
	}
	s.v1Write(w, r, http.StatusOK, names)
}

// POST /api/v1/repo/checks {"name"} — build one check; no name runs the
// whole flake check.
func (s *Server) v1RepoCheckRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !s.decodeStrict(w, r, &body) || s.repoUnavailable(w, r) {
		return
	}
	params := map[string]string{"check": body.Name}
	if body.Name == "" {
		params["check"] = "all"
	} else if names, err := s.repo.Checks(r.Context()); err != nil {
		s.desktopError(w, r, "list checks", err)
		return
	} else if !slices.Contains(names, body.Name) {
		s.v1Error(w, r, http.StatusBadRequest, "bad_request", "no such check: see GET /api/v1/repo/checks")
		return
	}
	s.task(w, r, "check", params, operations.CheckTimeout+10*time.Second,
		func(ctx context.Context, line func(string)) (*operations.CommandResult, error) {
			return s.repo.RunCheck(ctx, body.Name, line)
		})
}
