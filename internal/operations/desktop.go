package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Desktop automation from the phone (issue #170): launch the installed
// apps, see and steer the open windows, the volume, brightness and media,
// notifications, URLs, the clipboard, and commands. Everything runs in the
// user session (session.go), so it behaves as at the laptop's own terminal.
// Inputs are checked here; a bad one is an *InvalidError (HTTP 400).

const (
	quickTimeout = 10 * time.Second
	// MaxClipboard bounds the text read from or written to the clipboard.
	MaxClipboard = 64 << 10
)

// InvalidError is a request the desktop refuses before running anything.
type InvalidError struct{ msg string }

func (e *InvalidError) Error() string { return e.msg }

func invalid(format string, a ...any) error { return &InvalidError{fmt.Sprintf(format, a...)} }

// App is an installed desktop application (a .desktop entry).
type App struct {
	ID         string   `json:"id"` // e.g. "firefox.desktop"
	Name       string   `json:"name"`
	Comment    string   `json:"comment,omitempty"`
	Icon       string   `json:"icon,omitempty"`
	Categories []string `json:"categories,omitempty"`
}

// Window is an open Hyprland client.
type Window struct {
	Address   string `json:"address"`
	Class     string `json:"class"`
	Title     string `json:"title"`
	Workspace int    `json:"workspace"`
	PID       int    `json:"pid"`
	Focused   bool   `json:"focused"`
}

// Controls are the session's volume, brightness and media player.
type Controls struct {
	Volume     *float64 `json:"volume"` // 0–1; null when unknown
	Muted      bool     `json:"muted"`
	Brightness *int     `json:"brightness"` // percent; null without a backlight
	Media      *Media   `json:"media"`      // null without a player
	Workspace  int      `json:"workspace,omitempty"`
}

// Media is the active MPRIS player.
type Media struct {
	Player string `json:"player"`
	Status string `json:"status"` // Playing, Paused, Stopped
	Artist string `json:"artist,omitempty"`
	Title  string `json:"title,omitempty"`
}

// Routine is a named command declared in Nix (ivali.services.webUI.routines).
type Routine struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Command     string `json:"-"`
}

// sessionRunner is what the desktop needs from Session; tests fake it.
type sessionRunner interface {
	Run(ctx context.Context, timeout time.Duration, argv ...string) ([]byte, error)
	Stream(ctx context.Context, kind string, timeout time.Duration, workDir string, line func(string), argv ...string) (*CommandResult, error)
}

type desktop struct {
	run      sessionRunner
	home     string
	routines map[string]Routine

	mu       sync.Mutex
	dataDirs []string
	dirsAt   time.Time
}

// NewDesktop returns the desktop controller for the API user's session.
// routinesFile is a JSON object {name: {description, command}}; empty or
// missing means no routines.
func NewDesktop(routinesFile string) *desktop {
	home, _ := os.UserHomeDir()
	d := &desktop{run: NewSession(), home: home}
	d.routines, _ = LoadRoutines(routinesFile)
	return d
}

// LoadRoutines reads the routines file. A missing file is no routines.
func LoadRoutines(path string) (map[string]Routine, error) {
	out := map[string]Routine{}
	if path == "" {
		return out, nil
	}
	b, err := os.ReadFile(path) // #nosec G304 -- the deployment's routines file
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var raw map[string]struct {
		Description string `json:"description"`
		Command     string `json:"command"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return out, fmt.Errorf("routines: %w", err)
	}
	for name, r := range raw {
		if !routineName.MatchString(name) || strings.TrimSpace(r.Command) == "" {
			return map[string]Routine{}, fmt.Errorf("routines: invalid routine %q", name)
		}
		out[name] = Routine{Name: name, Description: r.Description, Command: r.Command}
	}
	return out, nil
}

var (
	routineName   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	desktopID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*\.desktop$`)
	windowAddress = regexp.MustCompile(`^0x[0-9a-f]{1,16}$`)
)

// ── Apps ────────────────────────────────────────────────────────────────

// applicationDirs are the session's XDG application directories, most
// important first: XDG_DATA_HOME, then XDG_DATA_DIRS as the session has it
// (asked once a minute: home-manager and the system profile set it).
func (d *desktop) applicationDirs(ctx context.Context) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dataDirs == nil || time.Since(d.dirsAt) > time.Minute {
		dirs := []string{filepath.Join(d.home, ".local/share")}
		if out, err := d.run.Run(ctx, quickTimeout, "printenv", "XDG_DATA_DIRS"); err == nil {
			for _, p := range strings.Split(strings.TrimSpace(string(out)), ":") {
				if p != "" {
					dirs = append(dirs, p)
				}
			}
		} else {
			dirs = append(dirs, "/etc/profiles/per-user/"+filepath.Base(d.home)+"/share", "/run/current-system/sw/share")
		}
		d.dataDirs, d.dirsAt = dirs, time.Now()
	}
	out := make([]string, len(d.dataDirs))
	for i, p := range d.dataDirs {
		out[i] = filepath.Join(p, "applications")
	}
	return out
}

func (d *desktop) Apps(ctx context.Context) ([]App, error) {
	return scanApps(d.applicationDirs(ctx)), nil
}

// scanApps reads the .desktop entries under dirs; an ID found in an
// earlier directory hides later ones (the XDG rule). Hidden, NoDisplay
// and non-Application entries are left out.
func scanApps(dirs []string) []App {
	seen := map[string]bool{}
	var apps []App
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(path, ".desktop") {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			id := strings.ReplaceAll(rel, string(filepath.Separator), "-")
			if seen[id] {
				return nil
			}
			seen[id] = true
			// Not os.Root: profile entries are symlinks into /nix/store, which a
			// root-scoped open refuses. The dirs are the session's own XDG data dirs.
			b, err := os.ReadFile(path) // #nosec G304 G122 -- .desktop files under XDG data dirs
			if err != nil {
				return nil
			}
			if app, ok := parseDesktopEntry(id, string(b)); ok {
				apps = append(apps, app)
			}
			return nil
		})
	}
	sort.Slice(apps, func(i, j int) bool { return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name) })
	return apps
}

func parseDesktopEntry(id, s string) (App, bool) {
	if !desktopID.MatchString(id) {
		return App{}, false
	}
	kv := map[string]string{}
	inEntry := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if kv["Type"] != "Application" || kv["Name"] == "" || kv["NoDisplay"] == "true" || kv["Hidden"] == "true" {
		return App{}, false
	}
	app := App{ID: id, Name: kv["Name"], Comment: kv["Comment"], Icon: kv["Icon"]}
	for _, c := range strings.Split(kv["Categories"], ";") {
		if c != "" {
			app.Categories = append(app.Categories, c)
		}
	}
	return app, true
}

// Launch starts an installed app as its own service in the session's
// app-graphical.slice (as the launcher does), so it outlives the request.
func (d *desktop) Launch(ctx context.Context, id string) error {
	if !desktopID.MatchString(id) {
		return invalid("app id must be a .desktop file name")
	}
	apps, _ := d.Apps(ctx)
	for _, a := range apps {
		if a.ID == id {
			_, err := d.run.Run(ctx, quickTimeout, "uwsm", "app", "-t", "service", "--", id)
			return err
		}
	}
	return invalid("no installed app %q", id)
}

// ── Windows and workspaces ──────────────────────────────────────────────

func (d *desktop) Windows(ctx context.Context) ([]Window, error) {
	out, err := d.run.Run(ctx, quickTimeout, "hyprctl", "clients", "-j")
	if err != nil {
		return nil, err
	}
	var focused string
	if a, err := d.run.Run(ctx, quickTimeout, "hyprctl", "activewindow", "-j"); err == nil {
		var w struct {
			Address string `json:"address"`
		}
		_ = json.Unmarshal(a, &w)
		focused = w.Address
	}
	return parseClients(out, focused)
}

func parseClients(b []byte, focused string) ([]Window, error) {
	var raw []struct {
		Address   string `json:"address"`
		Mapped    bool   `json:"mapped"`
		Class     string `json:"class"`
		Title     string `json:"title"`
		PID       int    `json:"pid"`
		Workspace struct {
			ID int `json:"id"`
		} `json:"workspace"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("hyprctl clients: %w", err)
	}
	wins := []Window{}
	for _, c := range raw {
		if !c.Mapped || c.Workspace.ID < 0 {
			continue // special and hidden workspaces
		}
		wins = append(wins, Window{Address: c.Address, Class: c.Class, Title: c.Title, Workspace: c.Workspace.ID, PID: c.PID, Focused: c.Address == focused})
	}
	sort.SliceStable(wins, func(i, j int) bool { return wins[i].Workspace < wins[j].Workspace })
	return wins, nil
}

// Window focuses or closes an open window.
func (d *desktop) Window(ctx context.Context, address, action string) error {
	if !windowAddress.MatchString(address) {
		return invalid("window address must look like 0x5de0a8abca10")
	}
	// Hyprland's Lua dispatchers (home/hyprland); the address is checked
	// above, so it cannot break out of the string.
	dispatch := map[string]string{
		"focus": `hl.dsp.focus({ window = "address:%s" })`,
		"close": `hl.dsp.window.close({ window = "address:%s" })`,
	}[action]
	if dispatch == "" {
		return invalid("window action must be focus or close")
	}
	return d.hyprDispatch(ctx, fmt.Sprintf(dispatch, address))
}

func (d *desktop) Workspace(ctx context.Context, n int) error {
	if n < 1 || n > 10 {
		return invalid("workspace must be from 1 to 10")
	}
	return d.hyprDispatch(ctx, fmt.Sprintf("hl.dsp.focus({ workspace = %d })", n))
}

// hyprDispatch runs a Lua dispatcher; hyprctl answers "ok", or the error
// on stdout or with a non-zero status.
func (d *desktop) hyprDispatch(ctx context.Context, dispatcher string) error {
	out, err := d.run.Run(ctx, quickTimeout, "hyprctl", "dispatch", dispatcher)
	if err != nil {
		return err
	}
	if s := strings.TrimSpace(string(out)); s != "ok" && s != "" {
		return fmt.Errorf("hyprctl: %s", s)
	}
	return nil
}

// ── Volume, brightness, media ───────────────────────────────────────────

func (d *desktop) Controls(ctx context.Context) (*Controls, error) {
	c := &Controls{}
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		if out, err := d.run.Run(ctx, quickTimeout, "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@"); err == nil {
			c.Volume, c.Muted = parseVolume(string(out))
		}
	}()
	go func() {
		defer wg.Done()
		if out, err := d.run.Run(ctx, quickTimeout, "brightnessctl", "-m"); err == nil {
			c.Brightness = parseBrightness(string(out))
		}
	}()
	go func() {
		defer wg.Done()
		// Exit 1 and "No players found" when nothing plays: no media.
		if out, err := d.run.Run(ctx, quickTimeout, "playerctl", "metadata", "--format", "{{playerName}}\t{{status}}\t{{artist}}\t{{title}}"); err == nil {
			c.Media = parseMedia(string(out))
		}
	}()
	go func() {
		defer wg.Done()
		if out, err := d.run.Run(ctx, quickTimeout, "hyprctl", "activeworkspace", "-j"); err == nil {
			var w struct {
				ID int `json:"id"`
			}
			if json.Unmarshal(out, &w) == nil {
				c.Workspace = w.ID
			}
		}
	}()
	wg.Wait()
	return c, nil
}

// parseVolume reads `wpctl get-volume`: "Volume: 0.40" or "Volume: 0.40 [MUTED]".
func parseVolume(s string) (*float64, bool) {
	f := strings.Fields(s)
	if len(f) < 2 || f[0] != "Volume:" {
		return nil, false
	}
	v, err := strconv.ParseFloat(f[1], 64)
	if err != nil {
		return nil, false
	}
	return &v, strings.Contains(s, "[MUTED]")
}

// parseBrightness reads `brightnessctl -m`: "amdgpu_bl1,backlight,65535,100%,65535".
func parseBrightness(s string) *int {
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		f := strings.Split(line, ",")
		if len(f) >= 4 && f[1] == "backlight" {
			if n, err := strconv.Atoi(strings.TrimSuffix(f[3], "%")); err == nil {
				return &n
			}
		}
	}
	return nil
}

func parseMedia(s string) *Media {
	f := strings.SplitN(strings.TrimRight(s, "\n"), "\t", 4)
	if len(f) < 2 || f[0] == "" {
		return nil
	}
	m := &Media{Player: f[0], Status: f[1]}
	if len(f) == 4 {
		m.Artist, m.Title = f[2], f[3]
	}
	return m
}

// SetVolume sets the default sink's level (0–1) and/or mute.
func (d *desktop) SetVolume(ctx context.Context, level *float64, mute *bool) error {
	if level == nil && mute == nil {
		return invalid("give level (0 to 1) or mute")
	}
	if level != nil {
		if *level < 0 || *level > 1 {
			return invalid("level must be from 0 to 1")
		}
		if _, err := d.run.Run(ctx, quickTimeout, "wpctl", "set-volume", "-l", "1", "@DEFAULT_AUDIO_SINK@", strconv.FormatFloat(*level, 'f', 2, 64)); err != nil {
			return err
		}
	}
	if mute != nil {
		v := map[bool]string{true: "1", false: "0"}[*mute]
		if _, err := d.run.Run(ctx, quickTimeout, "wpctl", "set-mute", "@DEFAULT_AUDIO_SINK@", v); err != nil {
			return err
		}
	}
	return nil
}

func (d *desktop) SetBrightness(ctx context.Context, pct int) error {
	if pct < 1 || pct > 100 {
		return invalid("brightness must be from 1 to 100")
	}
	_, err := d.run.Run(ctx, quickTimeout, "brightnessctl", "-q", "set", strconv.Itoa(pct)+"%")
	return err
}

func (d *desktop) Media(ctx context.Context, action string) error {
	switch action {
	case "play-pause", "next", "previous", "stop":
	default:
		return invalid("media action must be play-pause, next, previous or stop")
	}
	_, err := d.run.Run(ctx, quickTimeout, "playerctl", action)
	return err
}

// ── Notifications, URLs, clipboard ──────────────────────────────────────

func (d *desktop) Notify(ctx context.Context, title, body string) error {
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	if title == "" || utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(body) > 1000 {
		return invalid("title is required (at most 120 characters); body at most 1000")
	}
	_, err := d.run.Run(ctx, quickTimeout, "notify-send", "--app-name=prague", "--", title, body)
	return err
}

// Open opens an http(s) URL in the default browser.
func (d *desktop) Open(ctx context.Context, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 4096 {
		return invalid("url must be an http or https address")
	}
	_, err = d.run.Run(ctx, quickTimeout, "uwsm", "app", "-t", "service", "--", "xdg-open", u.String())
	return err
}

func (d *desktop) Clipboard(ctx context.Context) (string, error) {
	out, err := d.run.Run(ctx, quickTimeout, "wl-paste", "--no-newline", "--type", "text/plain")
	var ee *ExitError
	if errors.As(err, &ee) {
		return "", nil // empty clipboard, or no text in it
	}
	if err != nil {
		return "", err
	}
	if len(out) > MaxClipboard {
		out = out[:MaxClipboard]
	}
	return strings.ToValidUTF8(string(out), "�"), nil
}

// SetClipboard copies text. wl-copy serves the selection until something
// else is copied, so it runs as its own service with --foreground.
func (d *desktop) SetClipboard(ctx context.Context, text string) error {
	if text == "" || len(text) > MaxClipboard || !utf8.ValidString(text) {
		return invalid("text must be 1 byte to 64 KiB of UTF-8")
	}
	_, err := d.run.Run(ctx, quickTimeout, "uwsm", "app", "-t", "service", "-a", "prague-clipboard", "--", "wl-copy", "--foreground", "--type", "text/plain", "--", text)
	return err
}

// ── Commands and routines ───────────────────────────────────────────────

// Command runs a shell command line in the session from the home
// directory, streaming its output.
func (d *desktop) Command(ctx context.Context, command string, timeout time.Duration, line func(string)) (*CommandResult, error) {
	if strings.TrimSpace(command) == "" || len(command) > 4096 {
		return nil, invalid("command must be 1 to 4096 characters")
	}
	return d.run.Stream(ctx, "shell", timeout, d.home, line, "bash", "-lc", command)
}

func (d *desktop) Routines() []Routine {
	out := make([]Routine, 0, len(d.routines))
	for _, r := range d.routines {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *desktop) Routine(name string) (Routine, bool) {
	r, ok := d.routines[name]
	return r, ok
}

func (d *desktop) RunRoutine(ctx context.Context, name string, timeout time.Duration, line func(string)) (*CommandResult, error) {
	r, ok := d.routines[name]
	if !ok {
		return nil, invalid("no routine %q", name)
	}
	return d.run.Stream(ctx, "routine", timeout, d.home, line, "bash", "-lc", r.Command)
}
