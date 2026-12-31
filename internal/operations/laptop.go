package operations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Laptop actions (issue #154). The API runs as the desktop user, so:
//   - Lock asks logind to lock that user's own graphical session (logind
//     allows a session's owner without polkit); Caelestia's lock screen
//     follows logind's Lock signal.
//   - Screenshot runs grim against the user's Wayland socket in
//     /run/user/<uid>.
//   - Reboot and PowerOff go through systemctl to logind; a polkit rule
//     (services/web-ui) allows them for the API's user.

const (
	loginctlPath  = "/run/current-system/sw/bin/loginctl"
	systemctlPath = "/run/current-system/sw/bin/systemctl"
)

// ErrNoGraphicalSession means the desktop user is not logged in graphically.
var ErrNoGraphicalSession = errors.New("no graphical session is running")

type laptop struct {
	uid        int
	runtimeDir string // the user's XDG_RUNTIME_DIR
	grim       string // grim's path; empty disables screenshots
	// run executes a command with extra environment and returns its stdout
	// (stderr on failure); tests stub it.
	run func(ctx context.Context, env []string, name string, args ...string) ([]byte, error)
}

// NewLaptop returns the laptop controller for the calling user's session.
// grim is the screenshot tool's path (IVALI_API_GRIM).
func NewLaptop(grim string) *laptop {
	uid := os.Getuid()
	return &laptop{
		uid:        uid,
		runtimeDir: filepath.Join("/run/user", strconv.Itoa(uid)),
		grim:       grim,
		run: func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			// #nosec G204 -- fixed tool paths; no caller-controlled arguments.
			cmd := exec.CommandContext(ctx, name, args...)
			if env != nil {
				cmd.Env = append(os.Environ(), env...)
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				return append(stdout.Bytes(), stderr.Bytes()...), err
			}
			return stdout.Bytes(), nil
		},
	}
}

func (l *laptop) Lock(ctx context.Context) error {
	out, err := l.run(ctx, nil, loginctlPath, "show-user", strconv.Itoa(l.uid), "--property=Display", "--value")
	session := strings.TrimSpace(string(out))
	if err != nil || session == "" {
		return ErrNoGraphicalSession
	}
	if out, err := l.run(ctx, nil, loginctlPath, "lock-session", session); err != nil {
		return fmt.Errorf("lock session %s: %w: %s", session, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (l *laptop) Reboot(ctx context.Context) error { return l.power(ctx, "reboot") }

func (l *laptop) PowerOff(ctx context.Context) error { return l.power(ctx, "poweroff") }

// power asks systemd to reboot or power off. It never ignores inhibitors:
// a refusal comes back as the error.
func (l *laptop) power(ctx context.Context, verb string) error {
	if out, err := l.run(ctx, nil, systemctlPath, verb); err != nil {
		return fmt.Errorf("%s: %w: %s", verb, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Screenshot captures every output as a JPEG.
func (l *laptop) Screenshot(ctx context.Context, preview bool) ([]byte, error) {
	if l.grim == "" {
		return nil, errors.New("screenshots are not configured")
	}
	display := ""
	matches, _ := filepath.Glob(filepath.Join(l.runtimeDir, "wayland-*"))
	for _, m := range matches {
		if !strings.HasSuffix(m, ".lock") {
			display = filepath.Base(m)
			break
		}
	}
	if display == "" {
		return nil, ErrNoGraphicalSession
	}
	env := []string{"WAYLAND_DISPLAY=" + display, "XDG_RUNTIME_DIR=" + l.runtimeDir}
	args := []string{"-t", "jpeg", "-q", "75", "-"}
	if preview {
		args = []string{"-t", "jpeg", "-q", "55", "-s", "0.5", "-"}
	}
	img, err := l.run(ctx, env, l.grim, args...)
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w: %s", err, strings.TrimSpace(string(img)))
	}
	if !bytes.HasPrefix(img, []byte{0xff, 0xd8}) {
		return nil, errors.New("screenshot: grim did not return a JPEG")
	}
	return img, nil
}
