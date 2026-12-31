package operations

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSystemInfo_LiveReadings(t *testing.T) {
	proc, sys := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(proc, "meminfo"), "MemTotal: 1000 kB\nMemAvailable: 400 kB\nCached: 100 kB\nBuffers: 20 kB\nSwapTotal: 500 kB\nSwapFree: 450 kB\n")
	writeFile(t, filepath.Join(proc, "loadavg"), "0.50 0.40 0.30 1/200 999\n")
	writeFile(t, filepath.Join(proc, "uptime"), "3725.12 100.00\n")
	writeFile(t, filepath.Join(proc, "stat"), "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 50 0 50 350 50 0 0 0 0 0\ncpu1 50 0 50 350 50 0 0 0 0 0\n")
	writeFile(t, filepath.Join(proc, "42/statm"), "5000 300 0 0 0 0 0\n")
	writeFile(t, filepath.Join(proc, "42/comm"), "firefox\n")
	writeFile(t, filepath.Join(proc, "7/statm"), "100 10 0 0 0 0 0\n")
	writeFile(t, filepath.Join(proc, "7/comm"), "zsh\n")
	writeFile(t, filepath.Join(sys, "class/hwmon/hwmon0/name"), "k10temp\n")
	writeFile(t, filepath.Join(sys, "class/hwmon/hwmon0/temp1_input"), "54250\n")
	writeFile(t, filepath.Join(sys, "class/hwmon/hwmon1/name"), "nvme\n")
	writeFile(t, filepath.Join(sys, "class/hwmon/hwmon1/temp1_input"), "70000\n")
	writeFile(t, filepath.Join(sys, "class/power_supply/BAT0/capacity"), "97\n")
	writeFile(t, filepath.Join(sys, "class/power_supply/BAT0/status"), "Charging\n")
	writeFile(t, filepath.Join(sys, "class/power_supply/BAT0/power_now"), "12500000\n")

	s := &sysInfo{proc: proc, sys: sys, mounts: []string{"/"}, lastCPU: [2]uint64{100, 600}}
	l := s.live()
	if l.MemTotal != 1000*1024 || l.MemUsed != 600*1024 || l.MemCached != 120*1024 || l.SwapUsed != 50*1024 {
		t.Errorf("memory = %+v", l)
	}
	if l.Load != [3]float64{0.5, 0.4, 0.3} || l.UptimeSeconds != 3725 || l.Cores != 2 {
		t.Errorf("load %v uptime %d cores %d", l.Load, l.UptimeSeconds, l.Cores)
	}
	// Since the previous reading: busy 100→200 of total 600→1000 = 25 %.
	if l.CPUPercent != 25 {
		t.Errorf("cpu = %v", l.CPUPercent)
	}
	// The CPU sensor, not the hotter NVMe drive.
	if l.TempCelsius == nil || *l.TempCelsius != 54.25 {
		t.Errorf("temp = %v", l.TempCelsius)
	}
	if l.Battery == nil || *l.Battery != (Battery{Percent: 97, Status: "Charging", Watts: 12.5}) {
		t.Errorf("battery = %+v", l.Battery)
	}
	if len(l.Processes) != 2 || l.Processes[0].Name != "firefox" || l.Processes[0].PID != 42 {
		t.Errorf("processes = %+v", l.Processes)
	}
	if len(l.Disks) != 1 || l.Disks[0].Total == 0 {
		t.Errorf("disks = %+v", l.Disks)
	}
}

func TestSystemInfo_Fastfetch(t *testing.T) {
	f := &fakeSession{out: map[string]string{"fastfetch": `[
		{"type":"Title","result":{"userName":"ivali","hostName":"prague"}},
		{"type":"Separator","error":"Unsupported for JSON format"},
		{"type":"OS","result":{"prettyName":"NixOS 26.11 (Zokor)"}},
		{"type":"Kernel","result":{"release":"7.2.10-zen1","architecture":"x86_64"}},
		{"type":"Packages","result":{"all":1840,"nixSystem":1293,"nixUser":547}},
		{"type":"WM","result":{"prettyName":"Hyprland","protocolName":"Wayland","version":"0.56.2"}},
		{"type":"CPU","result":{"cpu":"AMD A6-9225 RADEON R4"}},
		{"type":"GPU","result":[{"vendor":"AMD","name":"Radeon R4"}]},
		{"type":"Locale","result":"en_US.UTF-8"}]`}}
	s := &sysInfo{session: f}
	ff := s.fastfetch(context.Background())
	if ff == nil {
		t.Fatal("no fastfetch summary")
	}
	want := Fastfetch{User: "ivali", Host: "prague", OS: "NixOS 26.11 (Zokor)", Kernel: "7.2.10-zen1 x86_64",
		Packages: "1293 (nix-system), 547 (nix-user)", WM: "Hyprland 0.56.2 (Wayland)", CPU: "AMD A6-9225 RADEON R4", Locale: "en_US.UTF-8"}
	if ff.User != want.User || ff.Host != want.Host || ff.OS != want.OS || ff.Kernel != want.Kernel ||
		ff.Packages != want.Packages || ff.WM != want.WM || ff.CPU != want.CPU || ff.Locale != want.Locale ||
		len(ff.GPU) != 1 || ff.GPU[0] != "AMD Radeon R4" {
		t.Errorf("fastfetch = %+v", ff)
	}
	// Cached: a second call within the minute does not run it again.
	s.fastfetch(context.Background())
	if n := len(f.commands()); n != 1 {
		t.Errorf("fastfetch ran %d times", n)
	}
}
