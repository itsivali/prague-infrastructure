// Package overview is the glance view shown when you cd into the repository
// (`ivali overview`, issue #143). It reads only the local state the platform
// already publishes — the deployment records, the health results, systemd,
// git and /proc — so it is accurate and fast enough to run on every cd: no
// repository scan, no network.
package overview

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/jobs"
	"github.com/itsivali/prague-infrastructure/internal/nixutil"
	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Snapshot is everything the overview shows, read at one moment.
type Snapshot struct {
	Now        time.Time
	Host       string
	OS         string
	Generation int
	GenAt      time.Time
	Health     Health
	Deploy     Deploy
	Units      []Unit
	Workspace  Workspace
	System     System
	Control    Control
}

// Control is the control plane's recent work: the API's background jobs
// (deploys, restarts, laptop actions, shell commands from the phone…),
// read from their records in /var/lib/ivali-api/jobs (issue #170).
type Control struct {
	Known bool
	Jobs  []JobLine // newest first, at most 3
	// Focus is the active Focus mode's label ("" when none), until
	// FocusUntil (nil: until turned off).
	Focus      string
	FocusUntil *time.Time
}

// JobLine is one job as the overview shows it.
type JobLine struct {
	Kind, Detail, State string
	At                  time.Time
}

// Health is the latest deployment-health run (deployment-health.service).
type Health struct {
	Known                         bool
	Passed, Warned, Failed, Total int
	At                            time.Time
	Failing                       []string
}

// Deploy is the deployment domain's published state (/var/lib/deployment).
type Deploy struct {
	State       string // the latest attempt: complete, staged, failed, …
	AttemptSHA  string // the latest attempt's commit
	DeployedSHA string // the newest complete or staged deploy
	DeployedAt  time.Time
	MainSHA     string // the GitOps branch head the reconciler last fetched
	FetchedAt   time.Time
}

// Unit is a critical service this host defines.
type Unit struct {
	Name  string
	State string // systemd ActiveState
}

// Workspace is the git checkout you are in.
type Workspace struct {
	IsRepo                      bool
	Branch                      string
	Ahead, Behind               int
	Modified, Staged, Untracked int
}

// System is a few /proc and statfs readings.
type System struct {
	DiskUsedPct       float64
	MemUsed, MemTotal uint64
	Load1             float64
	Uptime            time.Duration
	SwapUsed          uint64
	SwapTotal         uint64
	BatteryPct        int // with BatteryStatus; "" without a battery
	BatteryStatus     string
	TempC             float64 // 0 when unknown
}

// Runner executes a command and returns its standard output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Sources are where Collect reads from; Default is the running system.
type Sources struct {
	DeploymentDir string // /var/lib/deployment
	HealthDir     string // /var/lib/deployment-health
	SystemProfile string // /nix/var/nix/profiles/system
	OSRelease     string // /etc/os-release
	ProcDir       string // /proc
	SysDir        string // /sys
	JobsDir       string // /var/lib/ivali-api/jobs
	FocusState    string // /var/lib/ivali-api/focus.json
	FocusModes    string // /etc/ivali/focus-modes.json
	RepoDir       string // the working directory
	Units         []string
	Run           Runner
}

// Default reads the running system for the checkout at repoDir.
func Default(repoDir string, units []string) Sources {
	return Sources{
		DeploymentDir: "/var/lib/deployment",
		HealthDir:     "/var/lib/deployment-health",
		SystemProfile: "/nix/var/nix/profiles/system",
		OSRelease:     "/etc/os-release",
		ProcDir:       "/proc",
		SysDir:        "/sys",
		JobsDir:       "/var/lib/ivali-api/jobs",
		FocusState:    "/var/lib/ivali-api/focus.json",
		FocusModes:    "/etc/ivali/focus-modes.json",
		RepoDir:       repoDir,
		Units:         units,
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			// #nosec G204 -- fixed systemctl and git invocations.
			return exec.CommandContext(ctx, name, args...).Output()
		},
	}
}

// Collect reads a Snapshot. Missing sources leave their part empty; the
// view shows them as unknown rather than failing.
func Collect(ctx context.Context, src Sources) Snapshot {
	host, _ := os.Hostname()
	s := Snapshot{Now: time.Now(), Host: host}
	if b, err := os.ReadFile(src.OSRelease); err == nil {
		s.OS = parseOSRelease(string(b))
	}
	s.Generation, s.GenAt = collectGeneration(src.SystemProfile)
	s.Health = collectHealth(src.HealthDir)
	s.Deploy = collectDeploy(src.DeploymentDir)
	s.Units = collectUnits(ctx, src.Run, src.Units)
	if out, err := src.Run(ctx, "git", "-C", src.RepoDir, "status", "--porcelain=v2", "--branch"); err == nil {
		s.Workspace = parsePorcelain(string(out))
	}
	s.System = collectSystem(src.ProcDir, "/")
	if b := operations.ReadBattery(src.SysDir); b != nil {
		s.System.BatteryPct, s.System.BatteryStatus = b.Percent, b.Status
	}
	if t := operations.ReadTemperature(src.SysDir); t != nil {
		s.System.TempC = *t
	}
	s.Control = collectJobs(src.JobsDir, 3)
	s.Control.Focus, s.Control.FocusUntil = collectFocus(src.FocusState, src.FocusModes, time.Now())
	return s
}

// collectJobs reads the newest job records (their IDs sort by time). It
// only reads: the API owns the directory.
func collectJobs(dir string, n int) Control {
	if dir == "" {
		return Control{}
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return Control{}
	}
	if _, err := os.Stat(dir); err != nil {
		return Control{}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	c := Control{Known: true}
	for _, name := range names {
		if len(c.Jobs) == n {
			break
		}
		b, err := os.ReadFile(name) // #nosec G304 -- job records in the API's directory
		if err != nil {
			continue
		}
		var j jobs.Job
		if json.Unmarshal(b, &j) != nil || j.Kind == "" {
			continue
		}
		detail := ""
		for _, k := range []string{"command", "routine", "check", "unit", "generation"} {
			if v := j.Params[k]; v != "" {
				detail = v
				break
			}
		}
		at := j.Created
		if j.Finished != nil {
			at = *j.Finished
		}
		c.Jobs = append(c.Jobs, JobLine{Kind: j.Kind, Detail: detail, State: string(j.State), At: at})
	}
	return c
}

type record struct {
	State     string `json:"state"`
	CommitSHA string `json:"commit_sha"`
	Timestamp string `json:"timestamp"`
	FetchedAt string `json:"fetched_at"`
}

func readRecord(path string) (record, bool) {
	b, err := os.ReadFile(path) // #nosec G304 -- fixed paths under the deployment state directory
	if err != nil {
		return record{}, false
	}
	var r record
	return r, json.Unmarshal(b, &r) == nil
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func deployed(r record) bool {
	return r.CommitSHA != "" && (r.State == "complete" || r.State == "staged")
}

func collectDeploy(dir string) Deploy {
	var d Deploy
	if r, ok := readRecord(filepath.Join(dir, "desired.json")); ok {
		d.MainSHA, d.FetchedAt = r.CommitSHA, parseTime(r.FetchedAt)
	}
	last, ok := readRecord(filepath.Join(dir, "last-deploy.json"))
	if ok {
		d.State, d.AttemptSHA = last.State, last.CommitSHA
		if deployed(last) {
			d.DeployedSHA, d.DeployedAt = last.CommitSHA, parseTime(last.Timestamp)
			return d
		}
	}
	// The latest attempt did not deploy: the newest complete or staged one.
	entries, _ := filepath.Glob(filepath.Join(dir, "history", "*.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(entries)))
	for _, e := range entries {
		if r, ok := readRecord(e); ok && deployed(r) {
			d.DeployedSHA, d.DeployedAt = r.CommitSHA, parseTime(r.Timestamp)
			break
		}
	}
	return d
}

func collectHealth(dir string) Health {
	b, err := os.ReadFile(filepath.Join(dir, "last-results.json")) // #nosec G304 -- fixed path
	if err != nil {
		return Health{}
	}
	var r struct {
		Timestamp string `json:"timestamp"`
		Passed    int    `json:"passed"`
		Warned    int    `json:"warned"`
		Failed    int    `json:"failed"`
		Total     int    `json:"total"`
		Checks    []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if json.Unmarshal(b, &r) != nil {
		return Health{}
	}
	h := Health{Known: true, Passed: r.Passed, Warned: r.Warned, Failed: r.Failed, Total: r.Total, At: parseTime(r.Timestamp)}
	for _, c := range r.Checks {
		if c.Status == "fail" {
			h.Failing = append(h.Failing, c.Name)
		}
	}
	return h
}

// collectGeneration is the active generation and when it was built (the
// profile link's modification time).
func collectGeneration(profile string) (int, time.Time) {
	target, err := os.Readlink(profile)
	if err != nil {
		return 0, time.Time{}
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(profile), target)
	}
	var at time.Time
	if fi, err := os.Lstat(target); err == nil {
		at = fi.ModTime()
	}
	return nixutil.ParseGeneration(target), at
}

func parseOSRelease(s string) string {
	kv := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			kv[k] = strings.Trim(v, `"`)
		}
	}
	if kv["NAME"] == "" {
		return ""
	}
	return strings.TrimSpace(kv["NAME"] + " " + kv["VERSION_ID"])
}

// collectUnits asks systemd about every unit in one call.
func collectUnits(ctx context.Context, run Runner, units []string) []Unit {
	if len(units) == 0 {
		return nil
	}
	args := append([]string{"show", "-p", "Id,LoadState,ActiveState"}, units...)
	out, err := run(ctx, "systemctl", args...)
	if err != nil {
		return nil
	}
	return parseUnits(string(out))
}

// parseUnits reads `systemctl show` output (blank-line separated blocks),
// leaving out units this host does not define.
func parseUnits(out string) []Unit {
	var units []Unit
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		kv := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				kv[k] = v
			}
		}
		if kv["Id"] == "" || kv["LoadState"] == "not-found" {
			continue
		}
		units = append(units, Unit{Name: kv["Id"], State: kv["ActiveState"]})
	}
	return units
}

// parsePorcelain reads `git status --porcelain=v2 --branch`.
func parsePorcelain(out string) Workspace {
	w := Workspace{IsRepo: true}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			w.Branch = strings.Trim(strings.TrimPrefix(line, "# branch.head "), "()")
		case strings.HasPrefix(line, "# branch.ab "):
			f := strings.Fields(strings.TrimPrefix(line, "# branch.ab "))
			if len(f) == 2 {
				w.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[0], "+"))
				w.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[1], "-"))
			}
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "), strings.HasPrefix(line, "u "):
			f := strings.Fields(line)
			if len(f) > 1 && len(f[1]) == 2 {
				if f[1][0] != '.' {
					w.Staged++
				}
				if f[1][1] != '.' {
					w.Modified++
				}
			}
		case strings.HasPrefix(line, "? "):
			w.Untracked++
		}
	}
	return w
}

func collectSystem(proc, root string) System {
	var s System
	if b, err := os.ReadFile(filepath.Join(proc, "meminfo")); err == nil { // #nosec G304 -- /proc
		kb := map[string]uint64{}
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				v, _ := strconv.ParseUint(f[1], 10, 64)
				kb[strings.TrimSuffix(f[0], ":")] = v
			}
		}
		s.MemTotal = kb["MemTotal"] * 1024
		if kb["MemTotal"] >= kb["MemAvailable"] {
			s.MemUsed = (kb["MemTotal"] - kb["MemAvailable"]) * 1024
		}
		s.SwapTotal = kb["SwapTotal"] * 1024
		if kb["SwapTotal"] >= kb["SwapFree"] {
			s.SwapUsed = (kb["SwapTotal"] - kb["SwapFree"]) * 1024
		}
	}
	if b, err := os.ReadFile(filepath.Join(proc, "loadavg")); err == nil { // #nosec G304 -- /proc
		if f := strings.Fields(string(b)); len(f) > 0 {
			s.Load1, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if b, err := os.ReadFile(filepath.Join(proc, "uptime")); err == nil { // #nosec G304 -- /proc
		if f := strings.Fields(string(b)); len(f) > 0 {
			secs, _ := strconv.ParseFloat(f[0], 64)
			s.Uptime = time.Duration(secs) * time.Second
		}
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(root, &fs) == nil && fs.Blocks > fs.Bfree {
		// As df reports it: used / (used + available to users).
		used := float64(fs.Blocks - fs.Bfree)
		s.DiskUsedPct = 100 * used / (used + float64(fs.Bavail))
	}
	return s
}

// collectFocus reads the active Focus (operations/focus.go's state file)
// and its mode's label; a mode past its until counts as off.
func collectFocus(statePath, modesPath string, now time.Time) (string, *time.Time) {
	if statePath == "" {
		return "", nil
	}
	b, err := os.ReadFile(statePath) // #nosec G304 -- the Focus state file
	if err != nil {
		return "", nil
	}
	var st struct {
		Mode  string     `json:"mode"`
		Until *time.Time `json:"until"`
	}
	if json.Unmarshal(b, &st) != nil || st.Mode == "" || (st.Until != nil && !now.Before(*st.Until)) {
		return "", nil
	}
	label := st.Mode
	if mb, err := os.ReadFile(modesPath); err == nil { // #nosec G304 -- Nix-declared modes
		var modes []struct{ Name, Label string }
		if json.Unmarshal(mb, &modes) == nil {
			for _, m := range modes {
				if m.Name == st.Mode && m.Label != "" {
					label = m.Label
				}
			}
		}
	}
	return label, st.Until
}
