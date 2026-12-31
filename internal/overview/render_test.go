package overview

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var now = time.Date(2026, 12, 27, 21, 0, 0, 0, time.FixedZone("EAT", 3*3600))

func fixture() Snapshot {
	return Snapshot{
		Now:        now,
		Host:       "prague",
		OS:         "NixOS 26.11",
		Generation: 40,
		Health:     Health{Known: true, Passed: 23, Total: 24, Warned: 1, At: now.Add(-4 * time.Minute)},
		Deploy: Deploy{
			State: "complete", DeployedSHA: "50d2f9df0000", AttemptSHA: "50d2f9df0000",
			DeployedAt: now.Add(-2 * time.Hour), MainSHA: "50d2f9df0000", FetchedAt: now.Add(-3 * time.Minute),
		},
		Units: []Unit{
			{Name: "sshd.service", State: "active"},
			{Name: "NetworkManager.service", State: "active"},
			{Name: "tailscaled.service", State: "active"},
			{Name: "nginx.service", State: "active"},
			{Name: "operations-web-ui.service", State: "active"},
		},
		Workspace: Workspace{IsRepo: true, Branch: "feature/a-pretty-overview", Ahead: 2, Modified: 3, Untracked: 1},
		System: System{DiskUsedPct: 22, MemUsed: 4400 << 20, MemTotal: 7800 << 20, Load1: 0.42, Uptime: 52 * time.Hour,
			SwapUsed: 150 << 20, SwapTotal: 8 << 30, TempC: 54, BatteryPct: 97, BatteryStatus: "Charging"},
		Control: Control{Known: true, Jobs: []JobLine{
			{Kind: "shell", Detail: "uptime", State: "succeeded", At: now.Add(-4 * time.Minute)},
			{Kind: "launch", Detail: "", State: "running", At: now.Add(-1 * time.Minute)},
			{Kind: "deploy", State: "failed", At: now.Add(-3 * time.Hour)},
		}},
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/overview -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestRender_Golden(t *testing.T) {
	for _, w := range []int{80, 120} {
		golden(t, "overview-"+strconv.Itoa(w)+".txt", Render(fixture(), w, false))
	}
}

// Every line fits the terminal; no line is wider than asked.
func TestRender_FitsWidth(t *testing.T) {
	for _, w := range []int{60, 80, 99, 100, 120, 200} {
		for i, line := range strings.Split(Render(fixture(), w, true), "\n") {
			if lw := lipgloss.Width(line); lw > w {
				t.Errorf("width %d: line %d is %d columns: %q", w, i, lw, line)
			}
		}
	}
}

// Two columns from 100 columns up, one below.
func TestRender_ColumnsFollowWidth(t *testing.T) {
	two := Render(fixture(), 120, false)
	one := Render(fixture(), 80, false)
	if !strings.Contains(two, "╮ ╭") {
		t.Errorf("120 columns should place cards side by side:\n%s", two)
	}
	if strings.Contains(one, "╮ ╭") {
		t.Errorf("80 columns should stack the cards:\n%s", one)
	}
}

func TestRender_States(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*Snapshot)
		want []string
	}{
		{"healthy and in sync", func(*Snapshot) {}, []string{"Healthy", "In sync 50d2f9d"}},
		{"failing checks are named", func(s *Snapshot) {
			s.Health = Health{Known: true, Passed: 22, Failed: 2, Total: 24, At: now, Failing: []string{"ping", "dns"}}
		}, []string{"2 failing", "ping, dns"}},
		{"behind main", func(s *Snapshot) { s.Deploy.MainSHA = "60e3aa110000" }, []string{"Behind main 60e3aa1"}},
		{"failed deploy", func(s *Snapshot) { s.Deploy.State = "failed"; s.Deploy.AttemptSHA = "cccccccc" }, []string{"Last deploy failed", "cccccccc"}},
		{"unknown health", func(s *Snapshot) { s.Health = Health{} }, []string{"Health unknown"}},
		{"stale health", func(s *Snapshot) { s.Health.At = now.Add(-3 * time.Hour) }, []string{"3h ago"}},
		{"stopped unit", func(s *Snapshot) { s.Units[0].State = "failed" }, []string{"sshd failed"}},
		{"a long branch keeps its counts", func(s *Snapshot) {
			s.Workspace.Branch = strings.Repeat("feature-", 12)
			s.Workspace.Behind = 3
		}, []string{"↑2  ↓3"}},
		{"clean tree", func(s *Snapshot) { s.Workspace = Workspace{IsRepo: true, Branch: "main"} }, []string{"clean"}},
		{"outside a repo", func(s *Snapshot) { s.Workspace = Workspace{} }, []string{"not a git checkout"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := fixture()
			c.mod(&s)
			out := Render(s, 120, false)
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}
		})
	}
}

// Without colour there are no escape sequences (NO_COLOR, pipes, golden files).
func TestRender_NoColour(t *testing.T) {
	if out := Render(fixture(), 120, false); strings.Contains(out, "\x1b[") {
		t.Errorf("colour codes in a no-colour render")
	}
	if out := Render(fixture(), 120, true); !strings.Contains(out, "\x1b[") {
		t.Errorf("no colour codes in a colour render")
	}
}
