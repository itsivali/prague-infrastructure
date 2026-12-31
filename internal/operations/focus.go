package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Focus modes, iPhone style: a named mode silences notifications (letting
// its allowed apps and urgent ones through, Caelestia's notifs.setFocus)
// and changes a few settings; turning it off puts back exactly what it
// changed. Modes are declared in Nix (ivali.desktop.focus.modes); the
// active one is a state file the API, the `ivali focus` command and the
// Settings app share, under a file lock.

// FocusMode is one declared mode.
type FocusMode struct {
	Name       string   `json:"name"`
	Label      string   `json:"label"`
	Icon       string   `json:"icon"`  // Material Symbols name
	Color      string   `json:"color"` // #rrggbb
	Silence    bool     `json:"silence"`
	Allow      []string `json:"allow,omitempty"` // apps let through while silenced
	KeepAwake  bool     `json:"keep_awake,omitempty"`
	GameMode   bool     `json:"game_mode,omitempty"`
	Brightness *int     `json:"brightness,omitempty"` // percent
	Volume     *float64 `json:"volume,omitempty"`     // 0–1
	Mute       *bool    `json:"mute,omitempty"`
	PauseMedia bool     `json:"pause_media,omitempty"`
	Workspace  int      `json:"workspace,omitempty"`
	Launch     []string `json:"launch,omitempty"` // desktop entry IDs
	OnEnter    string   `json:"on_enter,omitempty"`
	OnExit     string   `json:"on_exit,omitempty"`
	// ShortcutNames are the iPhone Focus names that select this mode from
	// a Shortcuts automation, besides Name and Label.
	ShortcutNames []string `json:"shortcut_names,omitempty"`
}

// FocusSaved is what a mode changed, as it was before; nil: not changed.
type FocusSaved struct {
	Silenced   *bool    `json:"silenced,omitempty"`
	KeepAwake  *bool    `json:"keep_awake,omitempty"`
	GameMode   *bool    `json:"game_mode,omitempty"`
	Brightness *int     `json:"brightness,omitempty"`
	Volume     *float64 `json:"volume,omitempty"`
	Muted      *bool    `json:"muted,omitempty"`
}

// FocusState is the active mode; Mode is empty when no Focus is on.
type FocusState struct {
	Mode   string     `json:"mode,omitempty"`
	Since  time.Time  `json:"since,omitzero"`
	Until  *time.Time `json:"until,omitempty"` // nil: until turned off
	By     string     `json:"by,omitempty"`
	Source string     `json:"source,omitempty"` // app, laptop, shortcut, schedule
	Saved  FocusSaved `json:"saved"`
}

// FocusStatus is the modes and the active one.
type FocusStatus struct {
	Modes  []FocusMode `json:"modes"`
	Active *FocusState `json:"active,omitempty"`
	// Warnings are steps of the last change that did not apply (a
	// setting the laptop lacks, a shell that was restarting).
	Warnings []string `json:"warnings,omitempty"`
}

var focusName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)

// LoadFocusModes reads the Nix-declared modes: a JSON array. A missing or
// empty path means no modes.
func LoadFocusModes(path string) ([]FocusMode, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path) // #nosec G304 -- Nix-declared config path
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var modes []FocusMode
	if err := json.Unmarshal(b, &modes); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, m := range modes {
		if !focusName.MatchString(m.Name) || m.Label == "" {
			return nil, fmt.Errorf("%s: focus mode %q needs a name (a-z, 0-9, -) and a label", path, m.Name)
		}
	}
	return modes, nil
}

// Focus switches Focus modes in the desktop session.
type Focus struct {
	d     *desktop
	modes []FocusMode
	path  string // state file
	now   func() time.Time
}

// NewFocus returns the Focus service over the desktop session d, with the
// modes in modesFile and the state in statePath.
func NewFocus(d *desktop, modesFile, statePath string) (*Focus, error) {
	modes, err := LoadFocusModes(modesFile)
	if err != nil {
		return nil, err
	}
	return &Focus{d: d, modes: modes, path: statePath, now: time.Now}, nil
}

// Modes returns the declared modes.
func (f *Focus) Modes() []FocusMode { return f.modes }

// Mode finds a mode by name, label or one of its iPhone Shortcut names,
// ignoring case.
func (f *Focus) Mode(name string) (FocusMode, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, m := range f.modes {
		if n == m.Name || n == strings.ToLower(m.Label) {
			return m, true
		}
		for _, s := range m.ShortcutNames {
			if n == strings.ToLower(s) {
				return m, true
			}
		}
	}
	return FocusMode{}, false
}

// Status returns the modes and the active Focus, ending it first if its
// time is up.
func (f *Focus) Status(ctx context.Context) (*FocusStatus, error) {
	var st *FocusStatus
	err := f.locked(func(s *FocusState) (bool, error) {
		var warn []string
		changed := false
		if s.Mode != "" && s.Until != nil && !f.now().Before(*s.Until) {
			warn = f.restore(ctx, s)
			*s = FocusState{}
			changed = true
		}
		st = f.status(s, warn)
		return changed, nil
	})
	return st, err
}

// Expire ends the active Focus when its time is up; the API calls it on
// its scheduler tick.
func (f *Focus) Expire(ctx context.Context) {
	_, _ = f.Status(ctx)
}

// On turns mode on until until (nil: until turned off), first turning off
// any other mode. by and source say who asked, for the status.
func (f *Focus) On(ctx context.Context, name string, until *time.Time, by, source string) (*FocusStatus, error) {
	m, ok := f.Mode(name)
	if !ok {
		return nil, invalid("no Focus mode %q", name)
	}
	if until != nil && !until.After(f.now()) {
		return nil, invalid("until must be in the future")
	}
	var st *FocusStatus
	err := f.locked(func(s *FocusState) (bool, error) {
		var warn []string
		if s.Mode != "" {
			warn = append(warn, f.restore(ctx, s)...)
		}
		saved, w := f.apply(ctx, m)
		warn = append(warn, w...)
		*s = FocusState{Mode: m.Name, Since: f.now(), Until: until, By: by, Source: source, Saved: saved}
		st = f.status(s, warn)
		return true, nil
	})
	return st, err
}

// Off turns the active Focus off. With mode set, only that mode: an
// iPhone turning its Work Focus off leaves the laptop's Sleep alone.
func (f *Focus) Off(ctx context.Context, mode string) (*FocusStatus, error) {
	var st *FocusStatus
	err := f.locked(func(s *FocusState) (bool, error) {
		if s.Mode == "" {
			st = f.status(s, nil)
			return false, nil
		}
		if mode != "" {
			if m, ok := f.Mode(mode); !ok || m.Name != s.Mode {
				st = f.status(s, nil)
				return false, nil
			}
		}
		warn := f.restore(ctx, s)
		*s = FocusState{}
		st = f.status(s, warn)
		return true, nil
	})
	return st, err
}

func (f *Focus) status(s *FocusState, warn []string) *FocusStatus {
	st := &FocusStatus{Modes: f.modes, Warnings: warn}
	if st.Modes == nil {
		st.Modes = []FocusMode{}
	}
	if s.Mode != "" {
		cp := *s
		st.Active = &cp
	}
	return st
}

// caelestia runs one Caelestia shell IPC call in the session.
func (f *Focus) caelestia(ctx context.Context, args ...string) (string, error) {
	out, err := f.d.run.Run(ctx, quickTimeout, append([]string{"caelestia", "shell"}, args...)...)
	return strings.TrimSpace(string(out)), err
}

func (f *Focus) flag(ctx context.Context, target, fn string) *bool {
	out, err := f.caelestia(ctx, target, fn)
	if err != nil {
		return nil
	}
	v := out == "true"
	return &v
}

// apply turns m on and returns what it changed, as it was.
func (f *Focus) apply(ctx context.Context, m FocusMode) (FocusSaved, []string) {
	var saved FocusSaved
	var warn []string
	step := func(what string, err error) {
		if err != nil {
			warn = append(warn, fmt.Sprintf("%s: %v", what, err))
		}
	}
	c, _ := f.d.Controls(ctx)

	if m.Silence {
		saved.Silenced = f.flag(ctx, "notifs", "isDndEnabled")
		_, err := f.caelestia(ctx, "notifs", "setFocus", m.Label, strings.Join(m.Allow, ","))
		step("silence notifications", err)
	}
	if m.KeepAwake {
		saved.KeepAwake = f.flag(ctx, "idleInhibitor", "isEnabled")
		_, err := f.caelestia(ctx, "idleInhibitor", "enable")
		step("keep awake", err)
	}
	if m.GameMode {
		saved.GameMode = f.flag(ctx, "gameMode", "isEnabled")
		_, err := f.caelestia(ctx, "gameMode", "enable")
		step("game mode", err)
	}
	if m.Brightness != nil {
		if c != nil {
			saved.Brightness = c.Brightness
		}
		step("brightness", f.d.SetBrightness(ctx, *m.Brightness))
	}
	if m.Volume != nil || m.Mute != nil {
		if c != nil {
			saved.Volume = c.Volume
			muted := c.Muted
			saved.Muted = &muted
		}
		step("volume", f.d.SetVolume(ctx, m.Volume, m.Mute))
	}
	if m.PauseMedia {
		_, err := f.d.run.Run(ctx, quickTimeout, "playerctl", "--all-players", "pause")
		var ee *ExitError
		if errors.As(err, &ee) {
			err = nil // nothing playing
		}
		step("pause media", err)
	}
	if m.Workspace > 0 {
		step("workspace", f.d.Workspace(ctx, m.Workspace))
	}
	for _, id := range m.Launch {
		step("open "+id, f.d.Launch(ctx, id))
	}
	if m.OnEnter != "" {
		_, err := f.d.run.Run(ctx, routineLimit, "bash", "-lc", m.OnEnter)
		step("on enter", err)
	}
	if !m.Silence {
		_, err := f.caelestia(ctx, "toaster", "info", m.Label+" Focus on", "", m.Icon)
		step("toast", err)
	}
	return saved, warn
}

// restore turns s's mode off: back to what it saved.
func (f *Focus) restore(ctx context.Context, s *FocusState) []string {
	var warn []string
	step := func(what string, err error) {
		if err != nil {
			warn = append(warn, fmt.Sprintf("%s: %v", what, err))
		}
	}
	m, known := f.Mode(s.Mode)
	sv := s.Saved
	if sv.Silenced != nil {
		_, err := f.caelestia(ctx, "notifs", "disableDnd")
		step("notifications", err)
		if *sv.Silenced {
			_, err := f.caelestia(ctx, "notifs", "enableDnd")
			step("do not disturb", err)
		}
	}
	if sv.KeepAwake != nil && !*sv.KeepAwake {
		_, err := f.caelestia(ctx, "idleInhibitor", "disable")
		step("keep awake", err)
	}
	if sv.GameMode != nil && !*sv.GameMode {
		_, err := f.caelestia(ctx, "gameMode", "disable")
		step("game mode", err)
	}
	if sv.Brightness != nil && *sv.Brightness > 0 {
		step("brightness", f.d.SetBrightness(ctx, *sv.Brightness))
	}
	if sv.Volume != nil || sv.Muted != nil {
		step("volume", f.d.SetVolume(ctx, sv.Volume, sv.Muted))
	}
	if known && m.OnExit != "" {
		_, err := f.d.run.Run(ctx, routineLimit, "bash", "-lc", m.OnExit)
		step("on exit", err)
	}
	if known && !m.Silence {
		_, err := f.caelestia(ctx, "toaster", "info", m.Label+" Focus off", "", m.Icon)
		step("toast", err)
	}
	return warn
}

// routineLimit bounds a mode's on_enter / on_exit command.
const routineLimit = 2 * time.Minute

// locked runs fn on the state under an exclusive lock, saving it when fn
// reports a change.
func (f *Focus) locked(fn func(*FocusState) (bool, error)) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	lf, err := os.OpenFile(f.path+".lock", os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- the Focus state's own lock
	if err != nil {
		return err
	}
	defer func() { _ = lf.Close() }()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil { // #nosec G115 -- a file descriptor fits in int
		return err
	}
	defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) }() // #nosec G115

	var s FocusState
	b, err := os.ReadFile(f.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(b, &s); err != nil {
			s = FocusState{} // a damaged file: start over rather than wedge Focus
		}
	}
	changed, err := fn(&s)
	if err != nil || !changed {
		return err
	}
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

// ReadFocusState reads the state file without the lock or the session, for
// read-only views (the overview card). Mode is empty when none is on or
// its time is up.
func ReadFocusState(path string, now time.Time) FocusState {
	var s FocusState
	b, err := os.ReadFile(path) // #nosec G304 -- the Focus state file
	if err != nil || json.Unmarshal(b, &s) != nil {
		return FocusState{}
	}
	if s.Until != nil && !now.Before(*s.Until) {
		return FocusState{}
	}
	return s
}

// SortedFocusNames lists the modes' names, for messages.
func SortedFocusNames(modes []FocusMode) []string {
	out := make([]string, len(modes))
	for i, m := range modes {
		out[i] = m.Name
	}
	sort.Strings(out)
	return out
}
