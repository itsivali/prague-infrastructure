package operations

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestFocus(t *testing.T, modes []FocusMode) (*Focus, *fakeSession) {
	t.Helper()
	d, f := newTestDesktop(t)
	f.out["wpctl get-volume"] = "Volume: 0.40\n"
	f.out["brightnessctl -m"] = "amdgpu_bl0,backlight,80,80%,255\n"
	f.out["caelestia shell notifs isDndEnabled"] = "false\n"
	f.out["caelestia shell idleInhibitor isEnabled"] = "false\n"
	dir := t.TempDir()
	mf := filepath.Join(dir, "modes.json")
	b, _ := json.Marshal(modes)
	if err := os.WriteFile(mf, b, 0o600); err != nil {
		t.Fatal(err)
	}
	fc, err := NewFocus(d, mf, filepath.Join(dir, "state", "focus.json"))
	if err != nil {
		t.Fatal(err)
	}
	return fc, f
}

func ptr[T any](v T) *T { return &v }

var testModes = []FocusMode{
	{Name: "work", Label: "Work", Icon: "work", Silence: true, Allow: []string{"Slack", "thunderbird"}, KeepAwake: true},
	{Name: "sleep", Label: "Sleep", Icon: "bedtime", Silence: true, Brightness: ptr(25), Volume: ptr(0.15)},
	{Name: "gaming", Label: "Gaming", Icon: "sports_esports", GameMode: true, ShortcutNames: []string{"Gaming Time"}},
}

func since(f *fakeSession, n int) string { return strings.Join(f.commands()[n:], "\n") }

func TestFocus_OnSilencesWithAllowedAppsAndOffRestores(t *testing.T) {
	fc, f := newTestFocus(t, testModes)
	st, err := fc.On(context.Background(), "work", nil, "willis", "app")
	if err != nil {
		t.Fatal(err)
	}
	if st.Active == nil || st.Active.Mode != "work" || st.Active.Source != "app" || st.Active.Until != nil {
		t.Fatalf("active = %+v", st.Active)
	}
	ran := since(f, 0)
	for _, want := range []string{"caelestia shell notifs setFocus Work Slack,thunderbird", "caelestia shell idleInhibitor enable"} {
		if !strings.Contains(ran, want) {
			t.Errorf("on: did not run %q:\n%s", want, ran)
		}
	}

	// Another process (the CLI) sees it.
	other, err := NewFocus(fc.d, "", fc.path)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := other.Status(context.Background()); s.Active == nil || s.Active.Mode != "work" {
		t.Errorf("state not shared: %+v", s.Active)
	}

	n := len(f.commands())
	if _, err := fc.Off(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	ran = since(f, n)
	if !strings.Contains(ran, "caelestia shell notifs disableDnd") || !strings.Contains(ran, "caelestia shell idleInhibitor disable") {
		t.Errorf("off did not restore:\n%s", ran)
	}
	if strings.Contains(ran, "enableDnd") {
		t.Errorf("DND was off before; off turned it back on:\n%s", ran)
	}
	if s, _ := fc.Status(context.Background()); s.Active != nil {
		t.Errorf("still active: %+v", s.Active)
	}
}

func TestFocus_SwitchingRestoresTheFirstMode(t *testing.T) {
	fc, f := newTestFocus(t, testModes)
	ctx := context.Background()
	if _, err := fc.On(ctx, "sleep", nil, "w", "schedule"); err != nil {
		t.Fatal(err)
	}
	if ran := since(f, 0); !strings.Contains(ran, "brightnessctl -q set 25%") || !strings.Contains(ran, "wpctl set-volume -l 1 @DEFAULT_AUDIO_SINK@ 0.15") {
		t.Fatalf("sleep did not dim and quiet:\n%s", ran)
	}
	n := len(f.commands())
	if _, err := fc.On(ctx, "Gaming Time", nil, "w", "shortcut"); err != nil {
		t.Fatal(err)
	}
	ran := since(f, n)
	// Sleep's changes are put back before Gaming applies.
	for _, want := range []string{"brightnessctl -q set 80%", "wpctl set-volume -l 1 @DEFAULT_AUDIO_SINK@ 0.40", "caelestia shell gameMode enable", "caelestia shell toaster info Gaming Focus on"} {
		if !strings.Contains(ran, want) {
			t.Errorf("switch: did not run %q:\n%s", want, ran)
		}
	}
	if strings.Index(ran, "brightnessctl -q set 80%") > strings.Index(ran, "gameMode enable") {
		t.Errorf("restored after applying the new mode:\n%s", ran)
	}
}

func TestFocus_OffForAnotherModeIsIgnored(t *testing.T) {
	fc, _ := newTestFocus(t, testModes)
	ctx := context.Background()
	if _, err := fc.On(ctx, "sleep", nil, "w", "schedule"); err != nil {
		t.Fatal(err)
	}
	// The iPhone's Work Focus ending does not end the laptop's Sleep.
	if st, _ := fc.Off(ctx, "Work"); st.Active == nil || st.Active.Mode != "sleep" {
		t.Errorf("off(work) ended sleep: %+v", st.Active)
	}
	if st, _ := fc.Off(ctx, "sleep"); st.Active != nil {
		t.Errorf("off(sleep): %+v", st.Active)
	}
}

func TestFocus_EndsWhenItsTimeIsUp(t *testing.T) {
	fc, f := newTestFocus(t, testModes)
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	fc.now = func() time.Time { return now }
	until := now.Add(time.Hour)
	if _, err := fc.On(context.Background(), "work", &until, "w", "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := fc.On(context.Background(), "work", ptr(now.Add(-time.Minute)), "w", "app"); err == nil {
		t.Errorf("accepted an until in the past")
	}
	if ReadFocusState(fc.path, now).Mode != "work" || ReadFocusState(fc.path, until).Mode != "" {
		t.Errorf("ReadFocusState ignores until")
	}
	now = until.Add(time.Second)
	n := len(f.commands())
	fc.Expire(context.Background())
	if !strings.Contains(since(f, n), "notifs disableDnd") {
		t.Errorf("expiry did not turn Work off: %v", f.commands()[n:])
	}
	if st, _ := fc.Status(context.Background()); st.Active != nil {
		t.Errorf("still active after its time: %+v", st.Active)
	}
}

func TestFocus_UnknownModesAndBadFiles(t *testing.T) {
	fc, _ := newTestFocus(t, testModes)
	if _, err := fc.On(context.Background(), "nope", nil, "w", "app"); err == nil {
		t.Errorf("turned on an unknown mode")
	}
	bad := filepath.Join(t.TempDir(), "m.json")
	_ = os.WriteFile(bad, []byte(`[{"name":"Bad Name","label":"x"}]`), 0o600)
	if _, err := LoadFocusModes(bad); err == nil {
		t.Errorf("accepted an invalid mode name")
	}
	if m, err := LoadFocusModes(filepath.Join(t.TempDir(), "missing.json")); err != nil || m != nil {
		t.Errorf("missing file: %v %v", m, err)
	}
}
