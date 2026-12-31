package commands

import (
	"testing"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

func TestFocusEnd(t *testing.T) {
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		d     time.Duration
		until string
		want  string
		err   bool
	}{
		{0, "", "", false},
		{time.Hour, "", "2026-12-31 21:00", false},
		{0, "23:30", "2026-12-31 23:30", false},
		{0, "07:00", "2027-01-01 07:00", false},
		{0, "20:00", "2027-01-01 20:00", false},
		{time.Hour, "07:00", "", true},
		{0, "7am", "", true},
	} {
		got, err := focusEnd(c.d, c.until, now)
		if (err != nil) != c.err {
			t.Errorf("%v %q: err %v", c.d, c.until, err)
			continue
		}
		s := ""
		if got != nil {
			s = got.Format("2006-01-02 15:04")
		}
		if s != c.want {
			t.Errorf("%v %q: %q, want %q", c.d, c.until, s, c.want)
		}
	}
}

func TestFocusLine(t *testing.T) {
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	until := time.Date(2027, 1, 1, 7, 0, 0, 0, time.UTC)
	modes := []operations.FocusMode{{Name: "sleep", Label: "Sleep"}}
	if got := focusLine(&operations.FocusStatus{Modes: modes}, now); got != "Focus off" {
		t.Errorf("off: %q", got)
	}
	st := &operations.FocusStatus{Modes: modes, Active: &operations.FocusState{Mode: "sleep", Until: &until, Source: "schedule"}}
	if got := focusLine(st, now); got != "Sleep Focus on until 07:00 tomorrow (schedule)" {
		t.Errorf("on: %q", got)
	}
}
