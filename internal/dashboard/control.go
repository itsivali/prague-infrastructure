package dashboard

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
	"github.com/itsivali/prague-infrastructure/internal/overview"
)

// The Control tab (issue #170): the dashboard joined to the control plane.
// It shows the cd overview (health, deploy, services, workspace, system,
// the API's latest jobs) and the live readings the phone app's System
// panel shows (CPU, memory, the busiest processes), refreshed with the
// rest of the dashboard (r, and every 30 s).

func (m *model) refreshControl() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.control = overview.Collect(ctx, overview.Default(m.repo.Root, operations.CriticalServices()))
	if m.sysinfo != nil {
		if info, err := m.sysinfo.Info(ctx); err == nil {
			m.controlLive = info
		}
	}
}

func (m *model) renderControl() string {
	if m.control.Now.IsZero() {
		return m.term.Dim("  Reading the control plane…") + "\n"
	}
	var b strings.Builder
	b.WriteString(overview.Render(m.control, max(m.width-2, 40), true))
	if l := m.controlLive; l != nil {
		live := l.Live
		b.WriteString("\n  " + m.term.Bold("Live") + m.term.Dim(fmt.Sprintf("  cpu %.0f%% of %d · mem %s / %s · load %.2f %.2f %.2f",
			live.CPUPercent, live.Cores, gibs(live.MemUsed), gibs(live.MemTotal), live.Load[0], live.Load[1], live.Load[2])) + "\n")
		for i, p := range live.Processes {
			if i == 5 {
				break
			}
			name := strings.TrimPrefix(p.Name, ".")
			if j := strings.Index(name, "-wrap"); j > 0 {
				name = name[:j]
			}
			b.WriteString(fmt.Sprintf("  %s %-20s %s\n", m.term.Dim(fmt.Sprintf("%7d", p.PID)), name, m.term.Dim(fmt.Sprintf("%s  %4.1f%%", gibs(p.RSS), p.Percent))))
		}
		if a := l.About; a != nil {
			b.WriteString("  " + m.term.Dim(strings.Join([]string{a.OS, a.Kernel, a.WM, a.CPU}, " · ")) + "\n")
		}
	}
	b.WriteString("\n  " + m.term.Dim("The phone app does all of this and more: apps, windows, media, shell, routines, fetch/pull and checks.") + "\n")
	return b.String()
}

func gibs(n uint64) string { return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30)) }
