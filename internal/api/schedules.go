package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/jobs"
	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Scheduled routines: a routine declared in Nix, run at a time of day on
// chosen weekdays, set from the phone. The schedules live in the API's
// state directory; the scheduler runs each one on the task lane, as if
// its creator had tapped it, and its job says which schedule started it.

const (
	maxSchedules = 50
	// scheduleTick is how often the scheduler looks for due schedules.
	scheduleTick = 20 * time.Second
	// scheduleCatchUp is how late a run may still start: the task lane was
	// busy, or the API was restarting. Past it, the run is skipped.
	scheduleCatchUp = 5 * time.Minute
)

var (
	scheduleTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	scheduleID   = regexp.MustCompile(`^[0-9a-f]{12}$`)
)

// Schedule runs a routine, or turns a Focus mode on until End, at Time
// (HH:MM, the laptop's local time) on Days (0 Sunday … 6 Saturday; empty:
// every day). An End at or before Time is the next day (Sleep 23:00–07:00).
type Schedule struct {
	ID        string     `json:"id"`
	Routine   string     `json:"routine,omitempty"`
	Focus     string     `json:"focus,omitempty"`
	End       string     `json:"end,omitempty"`
	Time      string     `json:"time"`
	Days      []int      `json:"days,omitempty"`
	Enabled   bool       `json:"enabled"`
	Actor     string     `json:"actor"`
	Created   time.Time  `json:"created"`
	LastRun   *time.Time `json:"last_run,omitempty"`
	LastJob   string     `json:"last_job,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	Next      *time.Time `json:"next,omitempty"` // computed, not stored
}

// occurrence is the most recent time at or before now that s is due, or
// the zero time when there is none in the last week.
func (sch Schedule) occurrence(now time.Time) time.Time {
	t, err := time.ParseInLocation("15:04", sch.Time, now.Location())
	if err != nil {
		return time.Time{}
	}
	for back := 0; back <= 7; back++ {
		d := now.AddDate(0, 0, -back)
		at := time.Date(d.Year(), d.Month(), d.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
		if at.After(now) || !sch.onDay(at.Weekday()) {
			continue
		}
		return at
	}
	return time.Time{}
}

// next is the first time after now that s is due.
func (sch Schedule) next(now time.Time) time.Time {
	t, err := time.ParseInLocation("15:04", sch.Time, now.Location())
	if err != nil {
		return time.Time{}
	}
	for ahead := 0; ahead <= 7; ahead++ {
		d := now.AddDate(0, 0, ahead)
		at := time.Date(d.Year(), d.Month(), d.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
		if at.After(now) && sch.onDay(at.Weekday()) {
			return at
		}
	}
	return time.Time{}
}

// endAfter is when a Focus schedule's run that started at occ ends.
func (sch Schedule) endAfter(occ time.Time) time.Time {
	t, err := time.ParseInLocation("15:04", sch.End, occ.Location())
	if err != nil {
		return time.Time{}
	}
	end := time.Date(occ.Year(), occ.Month(), occ.Day(), t.Hour(), t.Minute(), 0, 0, occ.Location())
	if !end.After(occ) {
		end = end.AddDate(0, 0, 1)
	}
	return end
}

func (sch Schedule) onDay(d time.Weekday) bool {
	return len(sch.Days) == 0 || slices.Contains(sch.Days, int(d))
}

// scheduleStore is the schedules file: read once, rewritten whole on
// every change (atomically, 0600).
type scheduleStore struct {
	path  string
	mu    sync.Mutex
	items []Schedule
}

func openSchedules(path string) (*scheduleStore, error) {
	st := &scheduleStore{path: path}
	b, err := os.ReadFile(path) // #nosec G304 -- the API's own state file
	switch {
	case errors.Is(err, os.ErrNotExist):
		return st, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, &st.items); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return st, nil
}

// saveLocked writes the file; the caller holds mu.
func (st *scheduleStore) saveLocked() error {
	b, err := json.MarshalIndent(st.items, "", "  ")
	if err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

func (st *scheduleStore) list(now time.Time) []Schedule {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]Schedule, len(st.items))
	for i, sch := range st.items {
		sch.Days = slices.Clone(sch.Days)
		if sch.Enabled {
			if n := sch.next(now); !n.IsZero() {
				sch.Next = &n
			}
		}
		out[i] = sch
	}
	return out
}

func (st *scheduleStore) add(sch Schedule) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.items) >= maxSchedules {
		return fmt.Errorf("at most %d schedules", maxSchedules)
	}
	st.items = append(st.items, sch)
	return st.saveLocked()
}

// update applies fn to the schedule with id; false when there is none.
func (st *scheduleStore) update(id string, fn func(*Schedule)) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.items {
		if st.items[i].ID == id {
			fn(&st.items[i])
			return true, st.saveLocked()
		}
	}
	return false, nil
}

func (st *scheduleStore) remove(id string) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.items {
		if st.items[i].ID == id {
			st.items = slices.Delete(st.items, i, i+1)
			return true, st.saveLocked()
		}
	}
	return false, nil
}

// runSchedules is the scheduler loop; it never returns.
func (s *Server) runSchedules() {
	t := time.NewTicker(scheduleTick)
	defer t.Stop()
	for now := range t.C {
		s.scheduleTick(now)
	}
}

// scheduleTick starts every schedule that is due at now and has not run
// for that occurrence. A busy task lane leaves it for the next tick, up to
// scheduleCatchUp late.
func (s *Server) scheduleTick(now time.Time) {
	if s.focus != nil {
		s.focus.Expire(context.Background())
	}
	if s.schedules == nil || s.desktop == nil {
		return
	}
	m := s.taskLane()
	if m == nil {
		return
	}
	for _, sch := range s.schedules.list(now) {
		if !sch.Enabled {
			continue
		}
		occ := sch.occurrence(now)
		if occ.IsZero() || occ.Before(sch.Created) {
			continue
		}
		if sch.LastRun != nil && !sch.LastRun.Before(occ) {
			continue
		}
		if sch.Focus != "" {
			if end := sch.endAfter(occ); now.Before(end) {
				s.startScheduledFocus(sch, now, end)
			}
			continue
		}
		if now.Sub(occ) > scheduleCatchUp {
			continue
		}
		jobID, err := s.startScheduled(m, sch)
		if errors.Is(err, jobs.ErrBusy) {
			continue // try again next tick
		}
		ran := now
		_, uerr := s.schedules.update(sch.ID, func(x *Schedule) {
			x.LastRun, x.LastJob, x.LastError = &ran, jobID, ""
			if err != nil {
				x.LastError = err.Error()
			}
		})
		if uerr != nil {
			log.Printf("schedule %s: save: %v", sch.ID, uerr)
		}
	}
}

// startScheduledFocus turns a schedule's Focus on until end.
func (s *Server) startScheduledFocus(sch Schedule, now, end time.Time) {
	var errText string
	if s.focus == nil {
		errText = "Focus modes are unavailable"
	} else if st, err := s.focus.On(context.Background(), sch.Focus, &end, sch.Actor+" (schedule)", "schedule"); err != nil {
		errText = err.Error()
	} else if p, ok := focusPush(sch.Focus, "on", "schedule", st, s.appURL); ok {
		s.push("schedule "+sch.ID, p)
	}
	if s.audit != nil {
		result := "success"
		if errText != "" {
			result = "failure"
		}
		_ = s.audit.Log(context.Background(), operations.AuditEntry{
			Timestamp: now,
			Actor:     sch.Actor + " (schedule)",
			Action:    "focus-on",
			Target:    fmt.Sprintf("%s (schedule %s, %s–%s)", sch.Focus, sch.ID, sch.Time, sch.End),
			Source:    "schedule",
			Result:    result,
			Error:     errText,
		})
	}
	ran := now
	if _, err := s.schedules.update(sch.ID, func(x *Schedule) { x.LastRun, x.LastJob, x.LastError = &ran, "", errText }); err != nil {
		log.Printf("schedule %s: save: %v", sch.ID, err)
	}
}

func (s *Server) startScheduled(m *jobs.Manager, sch Schedule) (string, error) {
	if _, ok := s.desktop.Routine(sch.Routine); !ok {
		return "", fmt.Errorf("routine %q is no longer declared", sch.Routine)
	}
	actor := sch.Actor + " (schedule)"
	job, err := m.Submit("routine", actor, "schedule-"+sch.ID, map[string]string{"routine": sch.Routine, "schedule": sch.ID},
		routineTimeout+10*time.Second, s.taskFunc(func(ctx context.Context, line func(string)) (*operations.CommandResult, error) {
			return s.desktop.RunRoutine(ctx, sch.Routine, routineTimeout, line)
		}))
	if err != nil {
		return "", err
	}
	if s.audit != nil {
		_ = s.audit.Log(context.Background(), operations.AuditEntry{
			Timestamp: time.Now(),
			Actor:     actor,
			Action:    "routine",
			Target:    fmt.Sprintf("job %s (schedule %s, %s at %s)", job.ID, sch.ID, sch.Routine, sch.Time),
			Source:    "schedule",
			Result:    "submitted",
		})
	}
	return job.ID, nil
}

// ── Routes ──────────────────────────────────────────────────────────────

func (s *Server) schedulesReady(w http.ResponseWriter, r *http.Request) bool {
	if s.schedules == nil || s.desktop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "scheduled routines are unavailable")
		return false
	}
	return true
}

// GET /api/v1/schedules
func (s *Server) v1Schedules(w http.ResponseWriter, r *http.Request) {
	if !s.schedulesReady(w, r) {
		return
	}
	s.v1Write(w, r, http.StatusOK, s.schedules.list(time.Now()))
}

// POST /api/v1/schedules — {routine, time, days?}
func (s *Server) v1ScheduleCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Routine string `json:"routine"`
		Focus   string `json:"focus"`
		Time    string `json:"time"`
		End     string `json:"end"`
		Days    []int  `json:"days"`
	}
	if !s.decodeStrict(w, r, &body) || !s.schedulesReady(w, r) {
		return
	}
	switch {
	case (body.Routine == "") == (body.Focus == ""):
		s.v1Error(w, r, http.StatusBadRequest, "invalid", "give a routine or a focus mode")
		return
	case body.Routine != "":
		if _, ok := s.desktop.Routine(body.Routine); !ok {
			s.v1Error(w, r, http.StatusBadRequest, "invalid", "no such routine")
			return
		}
		if body.End != "" {
			s.v1Error(w, r, http.StatusBadRequest, "invalid", "end is for Focus schedules")
			return
		}
	default:
		m, ok := s.focusMode(body.Focus)
		if !ok {
			s.v1Error(w, r, http.StatusBadRequest, "invalid", "no such Focus mode")
			return
		}
		body.Focus = m
		if !scheduleTime.MatchString(body.End) || body.End == body.Time {
			s.v1Error(w, r, http.StatusBadRequest, "invalid", "a Focus schedule needs an end (HH:MM) other than its start")
			return
		}
	}
	if !scheduleTime.MatchString(body.Time) {
		s.v1Error(w, r, http.StatusBadRequest, "invalid", "time must be HH:MM (24-hour)")
		return
	}
	days := slices.Clone(body.Days)
	slices.Sort(days)
	days = slices.Compact(days)
	for _, d := range days {
		if d < 0 || d > 6 {
			s.v1Error(w, r, http.StatusBadRequest, "invalid", "days are 0 (Sunday) to 6 (Saturday)")
			return
		}
	}
	if len(days) == 7 {
		days = nil
	}
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		s.v1Internal(w, r, "schedule id", err)
		return
	}
	sch := Schedule{
		ID:      hex.EncodeToString(id[:]),
		Routine: body.Routine,
		Focus:   body.Focus,
		End:     body.End,
		Time:    body.Time,
		Days:    days,
		Enabled: true,
		Actor:   callerOf(r).Name,
		Created: time.Now(),
	}
	if err := s.schedules.add(sch); err != nil {
		s.v1Error(w, r, http.StatusConflict, "conflict", err.Error())
		return
	}
	s.auditSchedule(r, "schedule-create", sch)
	if n := sch.next(time.Now()); !n.IsZero() {
		sch.Next = &n
	}
	s.v1Write(w, r, http.StatusCreated, sch)
}

// PATCH /api/v1/schedules/{id} — {enabled}
func (s *Server) v1ScheduleUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !s.decodeStrict(w, r, &body) || !s.schedulesReady(w, r) {
		return
	}
	if body.Enabled == nil {
		s.v1Error(w, r, http.StatusBadRequest, "invalid", "enabled is required")
		return
	}
	id := r.PathValue("id")
	var sch Schedule
	ok, err := s.schedules.update(id, func(x *Schedule) {
		x.Enabled = *body.Enabled
		sch = *x
	})
	s.scheduleResult(w, r, ok, err, "schedule-"+map[bool]string{true: "enable", false: "disable"}[*body.Enabled], sch)
}

// DELETE /api/v1/schedules/{id}
func (s *Server) v1ScheduleDelete(w http.ResponseWriter, r *http.Request) {
	if !s.schedulesReady(w, r) {
		return
	}
	id := r.PathValue("id")
	var sch Schedule
	for _, x := range s.schedules.list(time.Now()) {
		if x.ID == id {
			sch = x
		}
	}
	ok, err := s.schedules.remove(id)
	s.scheduleResult(w, r, ok, err, "schedule-delete", sch)
}

func (s *Server) scheduleResult(w http.ResponseWriter, r *http.Request, ok bool, err error, action string, sch Schedule) {
	switch {
	case !scheduleID.MatchString(r.PathValue("id")) || (!ok && err == nil):
		s.v1Error(w, r, http.StatusNotFound, "not_found", "no such schedule")
	case err != nil:
		s.v1Internal(w, r, action, err)
	default:
		s.auditSchedule(r, action, sch)
		if action == "schedule-delete" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.v1Write(w, r, http.StatusOK, sch)
	}
}

// focusMode is the declared mode's name for name, if there is one.
func (s *Server) focusMode(name string) (string, bool) {
	if s.focus == nil {
		return "", false
	}
	m, ok := s.focus.Mode(name)
	return m.Name, ok
}

func (s *Server) auditSchedule(r *http.Request, action string, sch Schedule) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Log(r.Context(), operations.AuditEntry{
		Timestamp: time.Now(),
		Actor:     callerOf(r).Name,
		Action:    action,
		Target:    fmt.Sprintf("schedule %s: %s%s at %s%s %v", sch.ID, sch.Routine, sch.Focus, sch.Time, map[bool]string{true: "–" + sch.End, false: ""}[sch.End != ""], sch.Days),
		Source:    "api",
		Result:    "success",
	})
}

// schedulesPath is the schedules file beside the job directory.
func schedulesPath(jobsDir string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(jobsDir)), "schedules.json")
}
