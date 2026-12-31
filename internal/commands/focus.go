package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/app"
	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Default paths of the Focus modes (Nix: ivali.services.webUI.focusModes)
// and the active Focus the API shares.
const (
	defaultFocusModes = "/etc/ivali/focus-modes.json"
	defaultFocusState = "/var/lib/ivali-api/focus.json"
)

// CmdFocus switches iPhone-style Focus modes on the laptop: the same modes
// and state as the phone app, so either one sees the other's change. The
// Caelestia Settings app's Focus page runs it.
func CmdFocus(a *app.App) *cobra.Command {
	open := func() (*operations.Focus, error) {
		modes := envOr("IVALI_FOCUS_MODES", defaultFocusModes)
		f, err := operations.NewFocus(operations.NewDesktop(""), modes, envOr("IVALI_FOCUS_STATE", defaultFocusState))
		if err != nil {
			return nil, err
		}
		if len(f.Modes()) == 0 {
			return nil, fmt.Errorf("no Focus modes are declared (%s)", modes)
		}
		return f, nil
	}
	show := func(st *operations.FocusStatus) error {
		if a.JSONOutput {
			stateDir := filepath.Dir(envOr("IVALI_FOCUS_STATE", defaultFocusState))
			b, err := json.MarshalIndent(focusJSON{
				FocusStatus:        st,
				Schedules:          focusSchedules(stateDir),
				ShortcutConfigured: fileExists(filepath.Join(stateDir, "focus-shortcut.json")),
			}, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		fmt.Println(focusLine(st, time.Now()))
		for _, w := range st.Warnings {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
		return nil
	}

	cmd := &cobra.Command{
		Use:   "focus",
		Short: "Focus modes: Do Not Disturb, Work, Sleep… (as on the iPhone)",
		Long: `Show or switch the laptop's Focus mode.

A mode silences notifications (letting its allowed apps and urgent ones
through) and can keep the screen awake, dim it, set the volume, open
apps or switch workspace. Turning it off puts back exactly what it
changed. The phone app, schedules and iOS Shortcuts use the same modes.

  ivali focus                      the active Focus
  ivali focus list                 the declared modes
  ivali focus on work --for 1h     Work for an hour
  ivali focus on sleep --until 07:00
  ivali focus off`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f, err := open()
			if err != nil {
				return err
			}
			st, err := f.Status(cmd.Context())
			if err != nil {
				return err
			}
			return show(st)
		},
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List the Focus modes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f, err := open()
			if err != nil {
				return err
			}
			st, err := f.Status(cmd.Context())
			if err != nil {
				return err
			}
			if a.JSONOutput {
				return show(st)
			}
			for _, m := range st.Modes {
				mark := " "
				if st.Active != nil && st.Active.Mode == m.Name {
					mark = "●"
				}
				fmt.Printf("%s %-10s %s\n", mark, m.Name, focusSummary(m))
			}
			return nil
		},
	}

	var forDur time.Duration
	var until string
	on := &cobra.Command{
		Use:   "on <mode>",
		Short: "Turn a Focus mode on",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := open()
			if err != nil {
				return err
			}
			end, err := focusEnd(forDur, until, time.Now())
			if err != nil {
				return err
			}
			st, err := f.On(cmd.Context(), args[0], end, os.Getenv("USER"), "laptop")
			if err != nil {
				return err
			}
			return show(st)
		},
	}
	on.Flags().DurationVar(&forDur, "for", 0, "how long, e.g. 1h or 30m")
	on.Flags().StringVar(&until, "until", "", "until a time today or tomorrow, HH:MM")

	off := &cobra.Command{
		Use:   "off",
		Short: "Turn the active Focus off",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f, err := open()
			if err != nil {
				return err
			}
			st, err := f.Off(cmd.Context(), "")
			if err != nil {
				return err
			}
			return show(st)
		},
	}

	cmd.AddCommand(list, on, off)
	return cmd
}

// focusJSON is `ivali focus --json`: the status, the Focus schedules and
// whether iPhone sync is set up (both kept by the API, read here).
type focusJSON struct {
	*operations.FocusStatus
	Schedules          []focusSchedule `json:"schedules"`
	ShortcutConfigured bool            `json:"shortcut_configured"`
}

type focusSchedule struct {
	Focus   string `json:"focus"`
	Time    string `json:"time"`
	End     string `json:"end"`
	Days    []int  `json:"days,omitempty"`
	Enabled bool   `json:"enabled"`
}

// focusSchedules reads the API's schedules file for the Focus ones.
func focusSchedules(stateDir string) []focusSchedule {
	out := []focusSchedule{}
	b, err := os.ReadFile(filepath.Join(stateDir, "schedules.json")) // #nosec G304 -- the API's state file
	if err != nil {
		return out
	}
	var all []focusSchedule
	if json.Unmarshal(b, &all) != nil {
		return out
	}
	for _, sch := range all {
		if sch.Focus != "" {
			out = append(out, sch)
		}
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// focusEnd turns --for or --until into an end time; neither: nil.
func focusEnd(d time.Duration, until string, now time.Time) (*time.Time, error) {
	switch {
	case d != 0 && until != "":
		return nil, fmt.Errorf("give --for or --until, not both")
	case d < 0:
		return nil, fmt.Errorf("--for must be positive")
	case d > 0:
		t := now.Add(d)
		return &t, nil
	case until != "":
		hm, err := time.ParseInLocation("15:04", until, now.Location())
		if err != nil {
			return nil, fmt.Errorf("--until must be HH:MM")
		}
		t := time.Date(now.Year(), now.Month(), now.Day(), hm.Hour(), hm.Minute(), 0, 0, now.Location())
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return &t, nil
	}
	return nil, nil
}

// focusLine says what Focus is on, for a person.
func focusLine(st *operations.FocusStatus, now time.Time) string {
	if st.Active == nil {
		return "Focus off"
	}
	label := st.Active.Mode
	for _, m := range st.Modes {
		if m.Name == st.Active.Mode {
			label = m.Label
		}
	}
	line := label + " Focus on"
	if st.Active.Until != nil {
		u := *st.Active.Until
		day := ""
		if u.YearDay() != now.YearDay() {
			day = " tomorrow"
		}
		line += " until " + u.Format("15:04") + day
	}
	if st.Active.Source != "" {
		line += " (" + st.Active.Source + ")"
	}
	return line
}

// focusSummary lists what a mode does.
func focusSummary(m operations.FocusMode) string {
	var parts []string
	if m.Silence {
		s := "silences notifications"
		if len(m.Allow) > 0 {
			s += " except " + strings.Join(m.Allow, ", ")
		}
		parts = append(parts, s)
	}
	if m.KeepAwake {
		parts = append(parts, "keeps awake")
	}
	if m.GameMode {
		parts = append(parts, "game mode")
	}
	if m.Brightness != nil {
		parts = append(parts, fmt.Sprintf("brightness %d%%", *m.Brightness))
	}
	if m.Volume != nil {
		parts = append(parts, fmt.Sprintf("volume %.0f%%", *m.Volume*100))
	}
	if len(m.Launch) > 0 {
		parts = append(parts, "opens "+strings.Join(m.Launch, ", "))
	}
	return m.Label + ": " + strings.Join(parts, ", ")
}
