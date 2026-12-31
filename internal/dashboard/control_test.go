package dashboard

import (
	"strings"
	"testing"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
	"github.com/itsivali/prague-infrastructure/internal/overview"
	"github.com/itsivali/prague-infrastructure/internal/terminal"
)

// Issue #170: the dashboard opens on the Control tab, which shows the cd
// overview with the control plane's jobs and the live system readings.
func TestControlTab(t *testing.T) {
	m := New(nil, terminal.New()).(*model)
	if m.tabs[m.activeTab] != "Control" {
		t.Fatalf("opens on %q, want Control", m.tabs[m.activeTab])
	}
	m.width = 100
	if got := m.renderControl(); !strings.Contains(got, "Reading the control plane") {
		t.Errorf("before the first refresh: %q", got)
	}
	m.control = overview.Snapshot{Now: time.Now(), Host: "prague", Control: overview.Control{Known: true, Jobs: []overview.JobLine{{Kind: "shell", Detail: "uptime", State: "succeeded", At: time.Now()}}}}
	m.controlLive = &operations.SystemInfo{Live: operations.LiveStats{CPUPercent: 12, Cores: 2, MemTotal: 16 << 30, MemUsed: 4 << 30,
		Processes: []operations.Process{{PID: 42, Name: ".firefox-wrapped", RSS: 1 << 30, Percent: 6.2}}}}
	got := m.renderControl()
	for _, want := range []string{"Control plane", "uptime", "cpu 12% of 2", "firefox"} {
		if !strings.Contains(got, want) {
			t.Errorf("control tab lacks %q:\n%s", want, got)
		}
	}
}
