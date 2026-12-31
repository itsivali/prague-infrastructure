package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/jobs"
)

func tailnetMethod(t *testing.T, s *Server, method, path, body, login, pin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "@"
	req.Header.Set("Tailscale-User-Login", login)
	req.Header.Set("X-Ivali-PIN", pin)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.TailnetHandler().ServeHTTP(w, req)
	return w
}

func newScheduleServer(t *testing.T) (*Server, *fakeDesktop) {
	t.Helper()
	s, d, _, _ := newDesktopServer(t)
	st, err := openSchedules(filepath.Join(t.TempDir(), "schedules.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.schedules = st
	return s, d
}

func TestSchedule_OccurrenceAndNext(t *testing.T) {
	loc := time.FixedZone("EAT", 3*3600)
	// Thursday 2026-12-31 20:00.
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, loc)
	for _, c := range []struct {
		sch       Schedule
		occ, next string
	}{
		{Schedule{Time: "19:30"}, "2026-12-31 19:30", "2027-01-01 19:30"},
		{Schedule{Time: "23:00"}, "2026-12-30 23:00", "2026-12-31 23:00"},
		// Weekdays only (Mon-Fri): Friday is next, Thursday the last.
		{Schedule{Time: "07:00", Days: []int{1, 2, 3, 4, 5}}, "2026-12-31 07:00", "2027-01-01 07:00"},
		// Sundays: last on Dec 27, next on Jan 3.
		{Schedule{Time: "09:00", Days: []int{0}}, "2026-12-27 09:00", "2027-01-03 09:00"},
	} {
		if got := c.sch.occurrence(now).Format("2006-01-02 15:04"); got != c.occ {
			t.Errorf("%s %v: occurrence %s, want %s", c.sch.Time, c.sch.Days, got, c.occ)
		}
		if got := c.sch.next(now).Format("2006-01-02 15:04"); got != c.next {
			t.Errorf("%s %v: next %s, want %s", c.sch.Time, c.sch.Days, got, c.next)
		}
	}
}

func TestSchedules_CreateValidatesAndPersists(t *testing.T) {
	s, _ := newScheduleServer(t)
	for _, body := range []string{
		`{"routine":"nope","time":"07:00"}`,
		`{"routine":"focus","time":"7:00"}`,
		`{"routine":"focus","time":"24:00"}`,
		`{"routine":"focus","time":"07:00","days":[7]}`,
	} {
		if w := tailnetBody(t, s, v1Prefix+"/schedules", body, adminLogin, testPIN); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, w.Code)
		}
	}
	if w := tailnetBody(t, s, v1Prefix+"/schedules", `{"routine":"focus","time":"07:00"}`, adminLogin, ""); w.Code == http.StatusCreated {
		t.Errorf("created without the PIN")
	}
	w := tailnetBody(t, s, v1Prefix+"/schedules", `{"routine":"focus","time":"07:00","days":[5,1,1,3]}`, adminLogin, testPIN)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Data Schedule `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	sch := created.Data
	if !scheduleID.MatchString(sch.ID) || !sch.Enabled || sch.Next == nil || len(sch.Days) != 3 || sch.Days[0] != 1 || sch.Days[2] != 5 {
		t.Errorf("schedule = %+v", sch)
	}

	// The file survives a restart.
	st, err := openSchedules(s.schedules.path)
	if err != nil || len(st.items) != 1 || st.items[0].ID != sch.ID {
		t.Fatalf("reopened: %+v %v", st, err)
	}

	if w := tailnetMethod(t, s, http.MethodPatch, v1Prefix+"/schedules/"+sch.ID, `{"enabled":false}`, adminLogin, testPIN); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Errorf("disable: %d %s", w.Code, w.Body.String())
	}
	if w := tailnetMethod(t, s, http.MethodPatch, v1Prefix+"/schedules/000000000000", `{"enabled":true}`, adminLogin, testPIN); w.Code != http.StatusNotFound {
		t.Errorf("patch unknown: %d", w.Code)
	}
	if w := tailnetMethod(t, s, http.MethodDelete, v1Prefix+"/schedules/"+sch.ID, ``, adminLogin, testPIN); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", w.Code, w.Body.String())
	}
	if got := s.schedules.list(time.Now()); len(got) != 0 {
		t.Errorf("after delete: %+v", got)
	}
}

func TestScheduler_RunsOncePerOccurrenceAndRetriesWhenBusy(t *testing.T) {
	s, d := newScheduleServer(t)
	loc := time.Local
	created := time.Date(2026, 12, 31, 6, 0, 0, 0, loc)
	if err := s.schedules.add(Schedule{ID: "aaaaaaaaaaaa", Routine: "focus", Time: "07:00", Enabled: true, Actor: "willis", Created: created}); err != nil {
		t.Fatal(err)
	}
	if err := s.schedules.add(Schedule{ID: "bbbbbbbbbbbb", Routine: "focus", Time: "07:00", Enabled: false, Created: created}); err != nil {
		t.Fatal(err)
	}

	// Before it is due: nothing.
	s.scheduleTick(time.Date(2026, 12, 31, 6, 59, 0, 0, loc))
	s.tasks.Wait()
	if d.called() != "" {
		t.Fatalf("ran early: %q", d.called())
	}

	// The lane is busy at 07:00: left for the next tick.
	release := make(chan struct{})
	if _, err := s.tasks.Submit("shell", "x", "", nil, time.Minute, func(context.Context) (any, error) { <-release; return nil, nil }); err != nil {
		t.Fatal(err)
	}
	s.scheduleTick(time.Date(2026, 12, 31, 7, 0, 10, 0, loc))
	if sch := s.schedules.list(time.Now())[0]; sch.LastRun != nil {
		t.Fatalf("ran on a busy lane: %+v", sch)
	}
	close(release)
	s.tasks.Wait()

	// Free at 07:01: runs, once, as the creator, with the schedule's id.
	s.scheduleTick(time.Date(2026, 12, 31, 7, 1, 0, 0, loc))
	s.tasks.Wait()
	s.scheduleTick(time.Date(2026, 12, 31, 7, 1, 20, 0, loc))
	s.tasks.Wait()
	if d.called() != "routine focus" {
		t.Fatalf("ran %q, want one routine focus", d.called())
	}
	sch := s.schedules.list(time.Now())[0]
	j, err := s.tasks.Get(sch.LastJob)
	if err != nil || j.Kind != "routine" || j.Params["schedule"] != sch.ID || j.Actor != "willis (schedule)" || j.State != jobs.Succeeded {
		t.Errorf("job = %+v %v", j, err)
	}

	// More than scheduleCatchUp late (the API was down): skipped.
	s.scheduleTick(time.Date(2027, 1, 1, 7, 6, 0, 0, loc))
	s.tasks.Wait()
	if d.called() != "routine focus" {
		t.Errorf("a late run was not skipped: %q", d.called())
	}
}
