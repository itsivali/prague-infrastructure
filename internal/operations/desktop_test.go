package operations

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Issue #170: desktop automation, system information and the repository
// from the phone. Inputs are checked before anything runs; everything runs
// in the user session through systemd-run --user.

// fakeSession records each session command and answers from out by its
// first word(s).
type fakeSession struct {
	mu   sync.Mutex
	runs []string
	out  map[string]string
	err  map[string]error
}

func (f *fakeSession) answer(argv []string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := strings.Join(argv, " ")
	f.runs = append(f.runs, cmd)
	for k, v := range f.err {
		if strings.HasPrefix(cmd, k) {
			return nil, v
		}
	}
	for k, v := range f.out {
		if strings.HasPrefix(cmd, k) {
			return []byte(v), nil
		}
	}
	return nil, nil
}

func (f *fakeSession) Run(_ context.Context, _ time.Duration, argv ...string) ([]byte, error) {
	return f.answer(argv)
}

func (f *fakeSession) Stream(_ context.Context, kind string, _ time.Duration, _ string, line func(string), argv ...string) (*CommandResult, error) {
	out, err := f.answer(argv)
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != nil && l != "" {
			line(l)
		}
	}
	return &CommandResult{Output: string(out), Unit: "ivali-api-" + kind + "-test"}, err
}

func (f *fakeSession) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.runs...)
}

func newTestDesktop(t *testing.T) (*desktop, *fakeSession) {
	t.Helper()
	apps := filepath.Join(t.TempDir(), "share")
	writeFile(t, filepath.Join(apps, "applications/firefox.desktop"), "[Desktop Entry]\nType=Application\nName=Firefox\nComment=Browse\nIcon=firefox\nCategories=Network;WebBrowser;\n[Desktop Action new]\nName=New Window\n")
	writeFile(t, filepath.Join(apps, "applications/hidden.desktop"), "[Desktop Entry]\nType=Application\nName=Hidden\nNoDisplay=true\n")
	writeFile(t, filepath.Join(apps, "applications/kde/org.kde.dolphin.desktop"), "[Desktop Entry]\nType=Application\nName=Dolphin\n")
	f := &fakeSession{out: map[string]string{"printenv XDG_DATA_DIRS": apps + "\n"}}
	return &desktop{run: f, home: t.TempDir(), routines: map[string]Routine{"focus": {Name: "focus", Command: "echo focused"}}}, f
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDesktop_AppsFromTheSessionsDataDirs(t *testing.T) {
	d, _ := newTestDesktop(t)
	apps, _ := d.Apps(context.Background())
	var ids []string
	for _, a := range apps {
		ids = append(ids, a.ID)
	}
	// Sorted by name; NoDisplay left out; subdirectories joined with "-".
	if got := strings.Join(ids, ","); got != "kde-org.kde.dolphin.desktop,firefox.desktop" {
		t.Fatalf("apps = %s", got)
	}
	if apps[1].Name != "Firefox" || apps[1].Comment != "Browse" || strings.Join(apps[1].Categories, ";") != "Network;WebBrowser" {
		t.Errorf("firefox = %+v (the action's Name must not win)", apps[1])
	}
}

func TestDesktop_LaunchOnlyInstalledApps(t *testing.T) {
	d, f := newTestDesktop(t)
	if err := d.Launch(context.Background(), "firefox.desktop"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.commands(), "uwsm app -t service -- firefox.desktop") {
		t.Errorf("launch ran %q", f.commands())
	}
	for _, id := range []string{"evil.desktop", "../x.desktop", "firefox", "-x.desktop", "a b.desktop"} {
		var inv *InvalidError
		if err := d.Launch(context.Background(), id); !errors.As(err, &inv) {
			t.Errorf("launch %q: %v, want InvalidError", id, err)
		}
	}
	for _, c := range f.commands() {
		if strings.HasPrefix(c, "uwsm") && c != "uwsm app -t service -- firefox.desktop" {
			t.Errorf("a refused launch ran %q", c)
		}
	}
}

func TestDesktop_InputsAreCheckedBeforeAnythingRuns(t *testing.T) {
	d, f := newTestDesktop(t)
	ctx := context.Background()
	lvl := func(v float64) *float64 { return &v }
	for name, err := range map[string]error{
		"window address":   d.Window(ctx, "0x12; rm -rf", "focus"),
		"window action":    d.Window(ctx, "0x1a", "kill"),
		"workspace 0":      d.Workspace(ctx, 0),
		"workspace 11":     d.Workspace(ctx, 11),
		"no volume change": d.SetVolume(ctx, nil, nil),
		"volume > 1":       d.SetVolume(ctx, lvl(1.5), nil),
		"brightness 0":     d.SetBrightness(ctx, 0),
		"media action":     d.Media(ctx, "eject"),
		"empty title":      d.Notify(ctx, " ", "x"),
		"file url":         d.Open(ctx, "file:///etc/shadow"),
		"js url":           d.Open(ctx, "javascript:alert(1)"),
		"empty clipboard":  d.SetClipboard(ctx, ""),
		"huge clipboard":   d.SetClipboard(ctx, strings.Repeat("x", MaxClipboard+1)),
	} {
		var inv *InvalidError
		if !errors.As(err, &inv) {
			t.Errorf("%s: %v, want InvalidError", name, err)
		}
	}
	if _, err := d.Command(ctx, "  ", time.Second, nil); err == nil {
		t.Error("an empty command was accepted")
	}
	if _, err := d.RunRoutine(ctx, "nope", time.Second, nil); err == nil {
		t.Error("an unknown routine ran")
	}
	if c := f.commands(); len(c) != 0 {
		t.Errorf("refused inputs ran %q", c)
	}
}

func TestDesktop_ActionsRunTheSessionTools(t *testing.T) {
	d, f := newTestDesktop(t)
	ctx := context.Background()
	lvl, mute := 0.5, true
	f.out["hyprctl dispatch"] = "ok"
	steps := []error{
		d.Window(ctx, "0x5de0a8abca10", "close"),
		d.Workspace(ctx, 3),
		d.SetVolume(ctx, &lvl, &mute),
		d.SetBrightness(ctx, 40),
		d.Media(ctx, "next"),
		d.Notify(ctx, "Hi", "from the phone"),
		d.Open(ctx, "https://example.com/a?b=c"),
		d.SetClipboard(ctx, "hello"),
	}
	for i, err := range steps {
		if err != nil {
			t.Errorf("step %d: %v", i, err)
		}
	}
	want := []string{
		`hyprctl dispatch hl.dsp.window.close({ window = "address:0x5de0a8abca10" })`,
		"hyprctl dispatch hl.dsp.focus({ workspace = 3 })",
		"wpctl set-volume -l 1 @DEFAULT_AUDIO_SINK@ 0.50",
		"wpctl set-mute @DEFAULT_AUDIO_SINK@ 1",
		"brightnessctl -q set 40%",
		"playerctl next",
		"notify-send --app-name=prague -- Hi from the phone",
		"uwsm app -t service -- xdg-open https://example.com/a?b=c",
		"uwsm app -t service -a prague-clipboard -- wl-copy --foreground --type text/plain -- hello",
	}
	if got := strings.Join(f.commands(), "\n"); got != strings.Join(want, "\n") {
		t.Errorf("ran\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
	f.out["hyprctl dispatch"] = "No such window found"
	if err := d.Window(ctx, "0x1", "focus"); err == nil || !strings.Contains(err.Error(), "No such window") {
		t.Errorf("hyprctl's refusal: %v", err)
	}
}

func TestDesktop_ControlsParseTheTools(t *testing.T) {
	d, f := newTestDesktop(t)
	f.out["wpctl get-volume"] = "Volume: 0.40 [MUTED]\n"
	f.out["brightnessctl -m"] = "amdgpu_bl1,backlight,65535,73%,65535\n"
	f.out["playerctl metadata"] = "spotify\tPlaying\tNils Frahm\tSays\n"
	f.out["hyprctl activeworkspace"] = `{"id": 2, "name": "2"}`
	c, _ := d.Controls(context.Background())
	if c.Volume == nil || *c.Volume != 0.40 || !c.Muted {
		t.Errorf("volume = %v muted %v", c.Volume, c.Muted)
	}
	if c.Brightness == nil || *c.Brightness != 73 {
		t.Errorf("brightness = %v", c.Brightness)
	}
	if c.Media == nil || *c.Media != (Media{Player: "spotify", Status: "Playing", Artist: "Nils Frahm", Title: "Says"}) {
		t.Errorf("media = %+v", c.Media)
	}
	if c.Workspace != 2 {
		t.Errorf("workspace = %d", c.Workspace)
	}
	// No player, no backlight: null, not an error.
	f.err = map[string]error{"playerctl": &ExitError{Code: 1, Output: "No players found"}, "brightnessctl": &ExitError{Code: 1}}
	c, err := d.Controls(context.Background())
	if err != nil || c.Media != nil || c.Brightness != nil {
		t.Errorf("without player and backlight: %+v %v", c, err)
	}
}

func TestDesktop_WindowsSkipSpecialWorkspaces(t *testing.T) {
	ws, err := parseClients([]byte(`[
		{"address":"0xb","mapped":true,"class":"foot","title":"zsh","pid":2,"workspace":{"id":2}},
		{"address":"0xa","mapped":true,"class":"firefox","title":"Docs","pid":1,"workspace":{"id":1}},
		{"address":"0xc","mapped":true,"class":"scratch","title":"","pid":3,"workspace":{"id":-98}},
		{"address":"0xd","mapped":false,"class":"x","title":"","pid":4,"workspace":{"id":1}}]`), "0xb")
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 2 || ws[0].Address != "0xa" || ws[1].Address != "0xb" || !ws[1].Focused || ws[0].Focused {
		t.Errorf("windows = %+v", ws)
	}
}

func TestLoadRoutines(t *testing.T) {
	dir := t.TempDir()
	if r, err := LoadRoutines(filepath.Join(dir, "missing.json")); err != nil || len(r) != 0 {
		t.Errorf("missing file: %v %v", r, err)
	}
	good := filepath.Join(dir, "good.json")
	writeFile(t, good, `{"focus":{"description":"Quiet","command":"makoctl mode -s dnd"}}`)
	r, err := LoadRoutines(good)
	if err != nil || r["focus"].Command != "makoctl mode -s dnd" || r["focus"].Description != "Quiet" {
		t.Errorf("good: %+v %v", r, err)
	}
	bad := filepath.Join(dir, "bad.json")
	writeFile(t, bad, `{"Bad Name":{"command":"x"}}`)
	if _, err := LoadRoutines(bad); err == nil {
		t.Error("an invalid routine name was accepted")
	}
}

// The session runner: systemd-run --user --wait --pipe with a named unit,
// RuntimeMaxSec and the user's bus; output streams line by line, the exit
// status comes back, and a timed-out unit is stopped.
func TestSession_StreamsOutputAndExitStatus(t *testing.T) {
	var mu sync.Mutex
	var calls [][]string
	s := &Session{runtimeDir: "/run/user/1000", exec: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, append([]string{name}, args...))
		mu.Unlock()
		// Run what follows "--" as systemd-run would.
		for i, a := range args {
			if a == "--" {
				return exec.CommandContext(ctx, args[i+1], args[i+2:]...)
			}
		}
		return exec.CommandContext(ctx, "true")
	}}
	var lines []string
	res, err := s.Stream(context.Background(), "shell", time.Minute, "/tmp", func(l string) { lines = append(lines, l) },
		"sh", "-c", "echo one; echo two >&2; exit 3")
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 3 || res.ExitCode != 3 {
		t.Fatalf("exit: %v %+v", err, res)
	}
	if strings.Join(lines, ",") != "one,two" || res.Output != "one\ntwo" {
		t.Errorf("lines %q output %q", lines, res.Output)
	}
	a := strings.Join(calls[0], " ")
	for _, want := range []string{systemdRunPath + " --user --wait --pipe --quiet --collect --unit=ivali-api-shell-", "--property=RuntimeMaxSec=65", "--working-directory=/tmp", "-- sh -c"} {
		if !strings.Contains(a, want) {
			t.Errorf("systemd-run args %q lack %q", a, want)
		}
	}

	calls = nil
	_, err = s.Stream(context.Background(), "shell", 200*time.Millisecond, "", nil, "sleep", "5")
	if err == nil || !strings.Contains(err.Error(), "stopped after") {
		t.Errorf("timeout: %v", err)
	}
	if last := strings.Join(calls[len(calls)-1], " "); !strings.Contains(last, "--user stop ivali-api-shell-") {
		t.Errorf("a timed-out unit was not stopped: last call %q", last)
	}

	out, err := s.Run(context.Background(), time.Minute, "sh", "-c", "echo hi; echo oops >&2; exit 1")
	if !errors.As(err, &ee) || !strings.Contains(ee.Output, "oops") || string(out) != "hi\n" {
		t.Errorf("run: %q %v", out, err)
	}
}

func TestRepo_StatusParsesPorcelainAndLog(t *testing.T) {
	st := &RepoStatus{Changes: []FileChange{}}
	parseStatusZ("# branch.oid abc123\x00# branch.head main\x00# branch.upstream gitlab/main\x00# branch.ab +2 -1\x00"+
		"1 .M N... 100644 100644 100644 aaa bbb flake.nix\x00"+
		"2 R. N... 100644 100644 100644 aaa bbb R100 new name.go\x00old.go\x00"+
		"? scratch.txt\x00", st)
	if st.Head != "abc123" || st.Branch != "main" || st.Upstream != "gitlab/main" || st.Ahead != 2 || st.Behind != 1 {
		t.Errorf("branch = %+v", st)
	}
	want := []FileChange{{".M", "flake.nix"}, {"R.", "new name.go"}, {"??", "scratch.txt"}}
	if st.Changed != 3 || len(st.Changes) != 3 {
		t.Fatalf("changes = %+v", st.Changes)
	}
	for i := range want {
		if st.Changes[i] != want[i] {
			t.Errorf("change %d = %+v, want %+v", i, st.Changes[i], want[i])
		}
	}
	cs := parseLog("aaa\x1ffix: a thing\x1fWillis\x1f2026-12-30T10:00:00+03:00\x1e\nbbb\x1ffeat: b\x1fWillis\x1f2026-12-29T10:00:00Z\x1e\n")
	if len(cs) != 2 || cs[0].SHA != "aaa" || cs[0].Subject != "fix: a thing" || cs[1].Date.IsZero() {
		t.Errorf("log = %+v", cs)
	}
}

func TestRepo_PullRefusesTrackedChanges(t *testing.T) {
	f := &fakeSession{}
	r := &repo{dir: "/repo", session: f, git: func(_ context.Context, args ...string) ([]byte, error) {
		return []byte(" M flake.nix\n"), nil
	}}
	if _, err := r.Pull(context.Background(), nil); !errors.Is(err, ErrDirty) {
		t.Errorf("dirty pull: %v", err)
	}
	r.git = func(context.Context, ...string) ([]byte, error) { return nil, nil }
	if _, err := r.Pull(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if c := f.commands(); len(c) != 1 || c[0] != "git -C /repo pull --ff-only --progress" {
		t.Errorf("pull ran %q", c)
	}
}

func TestRepo_RunCheckOnlyKnownChecks(t *testing.T) {
	f := &fakeSession{out: map[string]string{"nix eval": `["api-polkit","prague-only"]`}}
	r := &repo{dir: "/repo", session: f}
	if _, err := r.RunCheck(context.Background(), "prague-only", nil); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"nope", "x; rm -rf /", "../a"} {
		if _, err := r.RunCheck(context.Background(), bad, nil); err == nil {
			t.Errorf("check %q ran", bad)
		}
	}
	if _, err := r.RunCheck(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	var builds []string
	for _, c := range f.commands() {
		if !strings.HasPrefix(c, "nix eval") {
			builds = append(builds, c)
		}
	}
	want := "nix build -L --no-link /repo#checks.x86_64-linux.prague-only\nnix flake check -L --keep-going /repo"
	if strings.Join(builds, "\n") != want {
		t.Errorf("ran %q", builds)
	}
}

func TestSession_OutputWithoutTerminalEscapes(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b]0;\x07":                     "",
		"\x1b[1;32mok\x1b[0m":             "ok",
		"10%\r50%\r100% done":             "100% done",
		"copying\x1b]0;title\x1b\\ files": "copying files",
		"plain\ttext":                     "plain\ttext",
	} {
		if got := stripEscapes(in); got != want {
			t.Errorf("stripEscapes(%q) = %q, want %q", in, got, want)
		}
	}
}

// systemd-run finds commands in its own PATH: the API's has only the
// system's tools, so the user's profile must come first (caelestia lives
// there), keeping what the API had.
func TestSession_PathFindsUserProfileTools(t *testing.T) {
	t.Setenv("PATH", "/run/current-system/sw/bin")
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	var path string
	for _, kv := range (&Session{runtimeDir: "/run/user/1000"}).env() {
		if strings.HasPrefix(kv, "PATH=") {
			if path != "" {
				t.Fatalf("PATH set twice")
			}
			path = strings.TrimPrefix(kv, "PATH=")
		}
	}
	want := strings.Join([]string{
		filepath.Join("/etc/profiles/per-user", u.Username, "bin"),
		filepath.Join(u.HomeDir, ".nix-profile/bin"),
		"/run/wrappers/bin",
		"/run/current-system/sw/bin",
	}, ":")
	if path != want {
		t.Errorf("PATH = %q, want %q", path, want)
	}
}
