package operations

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Issue #154: the operator controls the laptop from the phone. The API runs
// as the desktop user (ivali), so it can lock that user's own graphical
// session through logind (Caelestia's lock screen follows logind's Lock
// signal) and capture the screen through the user's Wayland socket. Reboot
// and power off go through systemd/logind, allowed by a polkit rule.

type call struct {
	name string
	args []string
	env  []string
}

type fakeRunner struct {
	calls []call
	out   map[string]string // "name arg0" → output
	err   map[string]error
}

func (f *fakeRunner) run(_ context.Context, env []string, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, call{name, args, env})
	key := filepath.Base(name)
	if len(args) > 0 {
		key += " " + args[0]
	}
	return []byte(f.out[key]), f.err[key]
}

func newFakeLaptop(t *testing.T) (*laptop, *fakeRunner) {
	t.Helper()
	f := &fakeRunner{out: map[string]string{}, err: map[string]error{}}
	l := &laptop{uid: 1000, runtimeDir: t.TempDir(), grim: "/nix/store/x-grim/bin/grim", run: f.run}
	return l, f
}

func (f *fakeRunner) argv(i int) string {
	return filepath.Base(f.calls[i].name) + " " + strings.Join(f.calls[i].args, " ")
}

func TestLaptop_LockLocksTheGraphicalSession(t *testing.T) {
	l, f := newFakeLaptop(t)
	f.out["loginctl show-user"] = "3\n"
	if err := l.Lock(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %d, want 2: %+v", len(f.calls), f.calls)
	}
	if got := f.argv(0); got != "loginctl show-user 1000 --property=Display --value" {
		t.Errorf("first call %q", got)
	}
	if got := f.argv(1); got != "loginctl lock-session 3" {
		t.Errorf("second call %q, want loginctl lock-session 3", got)
	}
}

func TestLaptop_LockWithoutAGraphicalSession(t *testing.T) {
	l, f := newFakeLaptop(t)
	f.out["loginctl show-user"] = "\n"
	err := l.Lock(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no graphical session") {
		t.Errorf("err = %v, want no graphical session", err)
	}
	if len(f.calls) != 1 {
		t.Errorf("locked something anyway: %+v", f.calls)
	}
}

func TestLaptop_RebootAndPowerOff(t *testing.T) {
	l, f := newFakeLaptop(t)
	if err := l.Reboot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := l.PowerOff(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.argv(0); got != "systemctl reboot" {
		t.Errorf("reboot ran %q", got)
	}
	if got := f.argv(1); got != "systemctl poweroff" {
		t.Errorf("power off ran %q", got)
	}
}

func TestLaptop_RebootRefusedIsAnError(t *testing.T) {
	l, f := newFakeLaptop(t)
	f.out["systemctl reboot"] = "Operation inhibited by \"steam\""
	f.err["systemctl reboot"] = errors.New("exit status 1")
	err := l.Reboot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "inhibited") {
		t.Errorf("err = %v, want the reason", err)
	}
}

func TestLaptop_ScreenshotThroughTheUsersWaylandSocket(t *testing.T) {
	l, f := newFakeLaptop(t)
	for _, n := range []string{"wayland-1", "wayland-1.lock"} {
		if err := os.WriteFile(filepath.Join(l.runtimeDir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	jpeg := "\xff\xd8\xff\xe0 fake jpeg"
	f.out["grim -t"] = jpeg
	img, err := l.Screenshot(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if string(img) != jpeg {
		t.Errorf("image = %q", img)
	}
	c := f.calls[0]
	if c.name != l.grim || strings.Join(c.args, " ") != "-t jpeg -q 75 -" {
		t.Errorf("ran %s %v", c.name, c.args)
	}
	if _, err := l.Screenshot(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls[1].args, " "); got != "-t jpeg -q 55 -s 0.5 -" {
		t.Errorf("preview ran grim %s", got)
	}
	env := strings.Join(c.env, " ")
	if !strings.Contains(env, "WAYLAND_DISPLAY=wayland-1") || !strings.Contains(env, "XDG_RUNTIME_DIR="+l.runtimeDir) {
		t.Errorf("env %q lacks the session's Wayland socket", env)
	}
}

func TestLaptop_ScreenshotFailures(t *testing.T) {
	l, f := newFakeLaptop(t)
	if _, err := l.Screenshot(context.Background(), false); err == nil || !strings.Contains(err.Error(), "no graphical session") {
		t.Errorf("no Wayland socket: err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(l.runtimeDir, "wayland-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.out["grim -t"] = "grim: failed to create display"
	if _, err := l.Screenshot(context.Background(), false); err == nil {
		t.Error("output that is not a JPEG was accepted")
	}
	l.grim = ""
	if _, err := l.Screenshot(context.Background(), false); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("no grim: err = %v", err)
	}
}
