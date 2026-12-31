package operations

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// System information for the phone (issue #170): live readings from /proc
// and /sys on every request (memory, CPU, load, temperature, battery, the
// busiest processes), and the fastfetch summary of the machine (OS,
// kernel, packages, CPU, GPU, shell, WM…), taken in the session and kept
// for a minute.

// SystemInfo is GET /api/v1/system.
type SystemInfo struct {
	Timestamp time.Time  `json:"timestamp"`
	Live      LiveStats  `json:"live"`
	About     *Fastfetch `json:"about"` // null when fastfetch failed
}

// LiveStats are the changing readings.
type LiveStats struct {
	CPUPercent    float64     `json:"cpu_percent"`
	Cores         int         `json:"cores"`
	Load          [3]float64  `json:"load"`
	MemTotal      uint64      `json:"mem_total"`
	MemUsed       uint64      `json:"mem_used"`
	MemAvailable  uint64      `json:"mem_available"`
	MemCached     uint64      `json:"mem_cached"`
	SwapTotal     uint64      `json:"swap_total"`
	SwapUsed      uint64      `json:"swap_used"`
	UptimeSeconds int64       `json:"uptime_seconds"`
	TempCelsius   *float64    `json:"temp_celsius"`
	Battery       *Battery    `json:"battery"`
	Disks         []DiskUsage `json:"disks"`
	Processes     []Process   `json:"processes"` // by resident memory, largest first
}

// Battery is the first battery in /sys/class/power_supply.
type Battery struct {
	Percent int     `json:"percent"`
	Status  string  `json:"status"` // Charging, Discharging, Full, Not charging
	Watts   float64 `json:"watts,omitempty"`
}

// DiskUsage is one mounted filesystem, as df reports it.
type DiskUsage struct {
	Mount string `json:"mount"`
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}

// Process is one process by resident memory.
type Process struct {
	PID     int     `json:"pid"`
	Name    string  `json:"name"`
	RSS     uint64  `json:"rss"`
	Percent float64 `json:"mem_percent"`
}

// Fastfetch is the subset of `fastfetch --format json` the app shows.
type Fastfetch struct {
	User     string   `json:"user"`
	Host     string   `json:"host"`
	OS       string   `json:"os"`
	Kernel   string   `json:"kernel"`
	Packages string   `json:"packages"`
	Shell    string   `json:"shell"`
	WM       string   `json:"wm"`
	CPU      string   `json:"cpu"`
	GPU      []string `json:"gpu"`
	Theme    string   `json:"theme,omitempty"`
	Icons    string   `json:"icons,omitempty"`
	Font     string   `json:"font,omitempty"`
	Cursor   string   `json:"cursor,omitempty"`
	Locale   string   `json:"locale,omitempty"`
}

type sysInfo struct {
	proc, sys string
	mounts    []string
	session   sessionRunner

	mu      sync.Mutex
	lastCPU [2]uint64 // busy, total jiffies at the last reading
	about   *Fastfetch
	aboutAt time.Time
}

// NewSystemInfo reads the running system.
func NewSystemInfo() *sysInfo {
	return &sysInfo{proc: "/proc", sys: "/sys", mounts: []string{"/", "/home", "/nix"}, session: NewSession()}
}

func (s *sysInfo) Info(ctx context.Context) (*SystemInfo, error) {
	return &SystemInfo{Timestamp: time.Now().UTC(), Live: s.live(), About: s.fastfetch(ctx)}, nil
}

func (s *sysInfo) live() LiveStats {
	var l LiveStats
	kb := readKV(filepath.Join(s.proc, "meminfo"))
	l.MemTotal = kb["MemTotal"] * 1024
	l.MemAvailable = kb["MemAvailable"] * 1024
	if l.MemTotal >= l.MemAvailable {
		l.MemUsed = l.MemTotal - l.MemAvailable
	}
	l.MemCached = (kb["Cached"] + kb["Buffers"]) * 1024
	l.SwapTotal = kb["SwapTotal"] * 1024
	if kb["SwapTotal"] >= kb["SwapFree"] {
		l.SwapUsed = (kb["SwapTotal"] - kb["SwapFree"]) * 1024
	}
	if f := readFields(filepath.Join(s.proc, "loadavg")); len(f) >= 3 {
		for i := range 3 {
			l.Load[i], _ = strconv.ParseFloat(f[i], 64)
		}
	}
	if f := readFields(filepath.Join(s.proc, "uptime")); len(f) > 0 {
		secs, _ := strconv.ParseFloat(f[0], 64)
		l.UptimeSeconds = int64(secs)
	}
	l.CPUPercent, l.Cores = s.cpu()
	l.TempCelsius = s.temperature()
	l.Battery = s.battery()
	seen := map[[3]uint64]bool{}
	for _, m := range s.mounts {
		var fs syscall.Statfs_t
		if syscall.Statfs(m, &fs) != nil || fs.Blocks == 0 {
			continue
		}
		// One entry per filesystem: btrfs subvolumes have their own fsid
		// but the same space.
		id := [3]uint64{fs.Blocks, fs.Bfree, fs.Bavail}
		if seen[id] {
			continue
		}
		seen[id] = true
		bs := uint64(fs.Bsize) // #nosec G115 -- block size is positive
		used := (fs.Blocks - fs.Bfree) * bs
		l.Disks = append(l.Disks, DiskUsage{Mount: m, Total: used + fs.Bavail*bs, Used: used})
	}
	l.Processes = s.processes(l.MemTotal, 8)
	return l
}

// cpu is the busy share since the previous reading (the first reading
// samples 250 ms) and the number of CPUs.
func (s *sysInfo) cpu() (float64, int) {
	read := func() (busy, total uint64, cores int) {
		b, err := os.ReadFile(filepath.Join(s.proc, "stat")) // #nosec G304 -- /proc
		if err != nil {
			return 0, 0, 0
		}
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 5 {
				continue
			}
			if f[0] == "cpu" {
				for i, v := range f[1:] {
					n, _ := strconv.ParseUint(v, 10, 64)
					total += n
					if i != 3 && i != 4 { // idle, iowait
						busy += n
					}
				}
			} else if strings.HasPrefix(f[0], "cpu") {
				cores++
			}
		}
		return busy, total, cores
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	busy, total, cores := read()
	prev := s.lastCPU
	if prev[1] == 0 || total <= prev[1] {
		s.mu.Unlock()
		time.Sleep(250 * time.Millisecond)
		s.mu.Lock()
		prev = [2]uint64{busy, total}
		busy, total, cores = read()
	}
	s.lastCPU = [2]uint64{busy, total}
	if total <= prev[1] {
		return 0, cores
	}
	return 100 * float64(busy-prev[0]) / float64(total-prev[1]), cores
}

// temperature is the hottest CPU-ish sensor: k10temp/coretemp/zenpower
// hwmon inputs, else any thermal zone.
func (s *sysInfo) temperature() *float64 {
	best := -1.0
	hw, _ := filepath.Glob(filepath.Join(s.sys, "class/hwmon/hwmon*"))
	for _, h := range hw {
		name := strings.TrimSpace(readString(filepath.Join(h, "name")))
		switch name {
		case "k10temp", "coretemp", "zenpower", "cpu_thermal", "acpitz":
		default:
			continue
		}
		inputs, _ := filepath.Glob(filepath.Join(h, "temp*_input"))
		for _, in := range inputs {
			if v, err := strconv.ParseFloat(strings.TrimSpace(readString(in)), 64); err == nil && v/1000 > best {
				best = v / 1000
			}
		}
	}
	if best < 0 {
		zones, _ := filepath.Glob(filepath.Join(s.sys, "class/thermal/thermal_zone*/temp"))
		for _, z := range zones {
			if v, err := strconv.ParseFloat(strings.TrimSpace(readString(z)), 64); err == nil && v/1000 > best {
				best = v / 1000
			}
		}
	}
	if best <= 0 {
		return nil
	}
	return &best
}

func (s *sysInfo) battery() *Battery {
	bats, _ := filepath.Glob(filepath.Join(s.sys, "class/power_supply/BAT*"))
	if len(bats) == 0 {
		return nil
	}
	sort.Strings(bats)
	b := bats[0]
	pct, err := strconv.Atoi(strings.TrimSpace(readString(filepath.Join(b, "capacity"))))
	if err != nil {
		return nil
	}
	bat := &Battery{Percent: pct, Status: strings.TrimSpace(readString(filepath.Join(b, "status")))}
	if uw, err := strconv.ParseFloat(strings.TrimSpace(readString(filepath.Join(b, "power_now"))), 64); err == nil {
		bat.Watts = uw / 1e6
	}
	return bat
}

// processes are the top n by resident memory, from /proc/<pid>/stat
// (comm) and statm (resident pages).
func (s *sysInfo) processes(memTotal uint64, n int) []Process {
	entries, _ := os.ReadDir(s.proc)
	page := uint64(os.Getpagesize()) // #nosec G115 -- page size is positive
	var ps []Process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		statm := readFields(filepath.Join(s.proc, e.Name(), "statm"))
		if len(statm) < 2 {
			continue
		}
		pages, _ := strconv.ParseUint(statm[1], 10, 64)
		if pages == 0 {
			continue
		}
		comm := strings.TrimSpace(readString(filepath.Join(s.proc, e.Name(), "comm")))
		ps = append(ps, Process{PID: pid, Name: comm, RSS: pages * page})
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].RSS > ps[j].RSS })
	if len(ps) > n {
		ps = ps[:n]
	}
	for i := range ps {
		if memTotal > 0 {
			ps[i].Percent = 100 * float64(ps[i].RSS) / float64(memTotal)
		}
	}
	return ps
}

// fastfetch runs `fastfetch --format json` in the session (it reads the
// WM, theme and terminal from there) at most once a minute.
func (s *sysInfo) fastfetch(ctx context.Context) *Fastfetch {
	s.mu.Lock()
	if s.about != nil && time.Since(s.aboutAt) < time.Minute {
		defer s.mu.Unlock()
		return s.about
	}
	s.mu.Unlock()
	if s.session == nil {
		return nil
	}
	out, err := s.session.Run(ctx, 15*time.Second, "fastfetch", "--format", "json")
	if err != nil {
		return nil
	}
	ff := parseFastfetch(out)
	if ff == nil {
		return nil
	}
	s.mu.Lock()
	s.about, s.aboutAt = ff, time.Now()
	s.mu.Unlock()
	return ff
}

func parseFastfetch(b []byte) *Fastfetch {
	var mods []struct {
		Type   string          `json:"type"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(b, &mods) != nil {
		return nil
	}
	ff := &Fastfetch{GPU: []string{}}
	for _, m := range mods {
		if len(m.Result) == 0 {
			continue
		}
		var r map[string]any
		_ = json.Unmarshal(m.Result, &r)
		str := func(k string) string { v, _ := r[k].(string); return v }
		switch m.Type {
		case "Title":
			ff.User, ff.Host = str("userName"), str("hostName")
		case "OS":
			ff.OS = str("prettyName")
		case "Kernel":
			ff.Kernel = strings.TrimSpace(str("release") + " " + str("architecture"))
		case "Packages":
			var p map[string]float64
			_ = json.Unmarshal(m.Result, &p)
			parts := []string{}
			for _, k := range []string{"nixSystem", "nixUser", "flatpakSystem", "flatpakUser"} {
				if p[k] > 0 {
					label := map[string]string{"nixSystem": "nix-system", "nixUser": "nix-user", "flatpakSystem": "flatpak", "flatpakUser": "flatpak-user"}[k]
					parts = append(parts, strconv.Itoa(int(p[k]))+" ("+label+")")
				}
			}
			ff.Packages = strings.Join(parts, ", ")
		case "WM":
			ff.WM = strings.TrimSpace(str("prettyName") + " " + str("version") + " (" + str("protocolName") + ")")
		case "CPU":
			ff.CPU = str("cpu")
		case "GPU":
			var gpus []map[string]any
			_ = json.Unmarshal(m.Result, &gpus)
			for _, g := range gpus {
				name, _ := g["name"].(string)
				vendor, _ := g["vendor"].(string)
				if name != "" && !strings.HasPrefix(name, vendor) {
					name = strings.TrimSpace(vendor + " " + name)
				}
				if name != "" {
					ff.GPU = append(ff.GPU, name)
				}
			}
		case "Theme":
			ff.Theme = str("theme1")
		case "Icons":
			ff.Icons = strings.TrimSpace(str("icons1") + " " + str("icons2"))
		case "Font":
			ff.Font = str("display")
		case "Cursor":
			ff.Cursor = strings.TrimSpace(str("theme") + " " + str("size"))
		case "Locale":
			_ = json.Unmarshal(m.Result, &ff.Locale)
		}
	}
	if ff.Host == "" && ff.OS == "" {
		return nil
	}
	ff.Shell = loginShell("/etc/passwd", os.Getuid())
	return ff
}

// loginShell is the user's shell from passwd: fastfetch's own Shell
// module sees systemd, the unit's parent.
func loginShell(passwd string, uid int) string {
	for _, line := range strings.Split(readString(passwd), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 7 && f[2] == strconv.Itoa(uid) {
			return filepath.Base(f[6])
		}
	}
	return ""
}

func readString(path string) string {
	b, _ := os.ReadFile(path) // #nosec G304 -- /proc and /sys
	return string(b)
}

func readFields(path string) []string { return strings.Fields(readString(path)) }

// readKV reads "Key: value kB" lines (meminfo) into numbers.
func readKV(path string) map[string]uint64 {
	out := map[string]uint64{}
	for _, line := range strings.Split(readString(path), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 {
			v, _ := strconv.ParseUint(f[1], 10, 64)
			out[strings.TrimSuffix(f[0], ":")] = v
		}
	}
	return out
}

// ReadBattery is the first battery under sysDir (/sys), or nil.
func ReadBattery(sysDir string) *Battery { return (&sysInfo{sys: sysDir}).battery() }

// ReadTemperature is the hottest CPU sensor under sysDir (/sys), or nil.
func ReadTemperature(sysDir string) *float64 { return (&sysInfo{sys: sysDir}).temperature() }
