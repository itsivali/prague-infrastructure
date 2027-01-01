package operations

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The user session (issue #170). The API is sandboxed (read-only home, no
// new privileges), so anything that must act as the operator at the
// desktop — launch an app, set the volume, run a command, pull the
// repository — runs as a transient unit of the user's own systemd manager
// (`systemd-run --user`). The unit gets the manager's environment, which
// UWSM fills with the Wayland and Hyprland variables, and none of the API's
// sandbox. `--wait --pipe` returns the unit's output and exit status.

const systemdRunPath = "/run/current-system/sw/bin/systemd-run"

// maxTail bounds the output a streamed command keeps for its result.
const maxTail = 64 << 10

// ExitError is a session command that ran and exited non-zero.
type ExitError struct {
	Code   int
	Output string
}

func (e *ExitError) Error() string {
	if e.Output == "" {
		return fmt.Sprintf("exited with status %d", e.Code)
	}
	return fmt.Sprintf("exited with status %d: %s", e.Code, e.Output)
}

// CommandResult is a streamed session command's outcome: its exit status
// and the tail of its combined output.
type CommandResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
	Unit     string `json:"unit"`
}

// Session runs commands in the API user's systemd user manager.
type Session struct {
	uid        int
	runtimeDir string
	// exec builds the command; tests replace it.
	exec func(ctx context.Context, name string, args ...string) *exec.Cmd
}

// NewSession returns the session runner for the calling user.
func NewSession() *Session {
	uid := os.Getuid()
	return &Session{
		uid:        uid,
		runtimeDir: filepath.Join("/run/user", strconv.Itoa(uid)),
		exec: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			// #nosec G204 -- systemd-run at a fixed path; arguments are built by the callers below.
			return exec.CommandContext(ctx, name, args...)
		},
	}
}

// env is the environment systemd-run itself runs with. systemd-run looks
// the command up in its own PATH, so that PATH leads with the user's
// profiles: the API's PATH has only the system's tools, and desktop tools
// such as caelestia are in the user's profile.
func (s *Session) env() []string {
	out := make([]string, 0, len(os.Environ())+3)
	path := os.Getenv("PATH")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return append(out,
		"PATH="+userPath(path),
		"XDG_RUNTIME_DIR="+s.runtimeDir,
		"DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(s.runtimeDir, "bus"),
	)
}

// userPath is path with the calling user's Nix profiles and the setuid
// wrappers in front, each once.
func userPath(path string) string {
	var dirs []string
	if u, err := user.Current(); err == nil {
		dirs = append(dirs, filepath.Join("/etc/profiles/per-user", u.Username, "bin"), filepath.Join(u.HomeDir, ".nix-profile/bin"))
	}
	dirs = append(dirs, "/run/wrappers/bin", "/run/current-system/sw/bin")
	seen := map[string]bool{}
	var out []string
	for _, d := range append(dirs, filepath.SplitList(path)...) {
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return strings.Join(out, string(filepath.ListSeparator))
}

func unitName(kind string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("ivali-api-%s-%s", kind, hex.EncodeToString(b))
}

// args is systemd-run's command line for one transient unit.
func (s *Session) args(unit string, maxRuntime time.Duration, workDir string, argv []string) []string {
	a := []string{"--user", "--wait", "--pipe", "--quiet", "--collect",
		"--unit=" + unit,
		"--property=RuntimeMaxSec=" + strconv.Itoa(int(maxRuntime.Seconds())),
	}
	if workDir != "" {
		a = append(a, "--working-directory="+workDir)
	}
	return append(append(a, "--"), argv...)
}

// Run runs argv in the session and returns its standard output. A
// non-zero exit is an *ExitError carrying the combined output.
func (s *Session) Run(ctx context.Context, timeout time.Duration, argv ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	unit := unitName("run")
	cmd := s.exec(ctx, systemdRunPath, s.args(unit, timeout+5*time.Second, "", argv)...)
	cmd.Env = s.env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		s.stop(unit)
		return nil, fmt.Errorf("%s: %w", argv[0], ctx.Err())
	}
	if err != nil {
		return stdout.Bytes(), exitError(err, strings.TrimSpace(stderr.String()+stdout.String()))
	}
	return stdout.Bytes(), nil
}

// Stream runs argv in the session under timeout, handing each output line
// (stdout and stderr together) to line as it comes. The result holds the
// exit status and the output's tail; a non-zero exit is also an error.
func (s *Session) Stream(ctx context.Context, kind string, timeout time.Duration, workDir string, line func(string), argv ...string) (*CommandResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	unit := unitName(kind)
	res := &CommandResult{Unit: unit}
	cmd := s.exec(ctx, systemdRunPath, s.args(unit, timeout+5*time.Second, workDir, argv)...)
	cmd.Env = s.env()
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw

	var tail tailBuffer
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			l := stripEscapes(sc.Text())
			tail.add(l)
			if line != nil {
				line(l)
			}
		}
		if err := sc.Err(); err != nil {
			l := fmt.Sprintf("[output not shown from here: %v]", err)
			tail.add(l)
			if line != nil {
				line(l)
			}
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	err := cmd.Run()
	_ = pw.Close()
	wg.Wait()
	res.Output = tail.String()

	if ctx.Err() != nil {
		s.stop(unit)
		res.ExitCode = -1
		return res, fmt.Errorf("stopped after %s: %w", timeout, ctx.Err())
	}
	if err != nil {
		var ee *ExitError
		if errors.As(exitError(err, ""), &ee) {
			res.ExitCode = ee.Code
			return res, ee
		}
		return res, err
	}
	return res, nil
}

// stop ends a unit whose caller gave up (timeout or shutdown): killing
// systemd-run would leave the unit running.
func (s *Session) stop(unit string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := s.exec(ctx, systemctlPath, "--user", "stop", unit+".service")
	cmd.Env = s.env()
	_ = cmd.Run()
}

func exitError(err error, output string) error {
	var xe *exec.ExitError
	if errors.As(err, &xe) {
		return &ExitError{Code: xe.ExitCode(), Output: truncateOutput(output)}
	}
	return err
}

func truncateOutput(s string) string {
	const max = 512
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

// escapes are terminal control sequences (colours, window titles a login
// shell sets): noise on a phone.
var escapes = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|[\x00-\x08\x0b-\x1f\x7f]`)

func stripEscapes(s string) string {
	// A carriage return redraws the line (progress bars): keep the last.
	if i := strings.LastIndex(strings.TrimRight(s, "\r"), "\r"); i >= 0 {
		s = s[i+1:]
	}
	return escapes.ReplaceAllString(s, "")
}

// tailBuffer keeps the last maxTail bytes of lines.
type tailBuffer struct {
	mu    sync.Mutex
	lines []string
	size  int
}

func (t *tailBuffer) add(l string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, l)
	t.size += len(l) + 1
	for t.size > maxTail && len(t.lines) > 1 {
		t.size -= len(t.lines[0]) + 1
		t.lines = t.lines[1:]
	}
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}
