package overview

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

// Mokka (theme/mokka/colors.nix): Catppuccin Mocha with a Mauve accent.
const (
	mauve    = "#cba6f7"
	text     = "#cdd6f4"
	subtext0 = "#a6adc8"
	overlay0 = "#6c7086"
	green    = "#a6e3a1"
	yellow   = "#f9e2af"
	red      = "#f38ba8"
)

// The widest the view grows, and where the cards go side by side.
const (
	maxWidth   = 112
	twoColumns = 100
	minWidth   = 40
)

type painter struct{ r *lipgloss.Renderer }

func (p painter) fg(c, s string) string {
	return p.r.NewStyle().Foreground(lipgloss.Color(c)).Render(s)
}
func (p painter) bold(c, s string) string {
	return p.r.NewStyle().Bold(true).Foreground(lipgloss.Color(c)).Render(s)
}
func (p painter) label(s string) string  { return p.fg(subtext0, s) }
func (p painter) dim(s string) string    { return p.fg(overlay0, s) }
func (p painter) value(s string) string  { return p.fg(text, s) }
func (p painter) border(s string) string { return p.fg(overlay0, s) }

// Render draws the overview for a terminal width columns wide, in colour or
// plain text (NO_COLOR, pipes, golden files).
func Render(s Snapshot, width int, colour bool) string {
	r := lipgloss.NewRenderer(io.Discard)
	if colour {
		r.SetColorProfile(termenv.TrueColor)
	} else {
		r.SetColorProfile(termenv.Ascii)
	}
	p := painter{r}

	w := min(max(width, minWidth), maxWidth)
	if width < minWidth {
		w = width
	}
	two := w >= twoColumns
	col := w
	if two {
		col = (w - 1) / 2
		w = 2*col + 1
	}

	var out []string
	out = append(out, p.box(s.Host, headerRight(s), headerLines(p, s, w-4), w)...)
	cards := [][]string{
		p.box("Deploy", "", deployLines(p, s, col-4), col),
		p.box("Services", "", serviceLines(p, s, col-4), col),
		p.box("Workspace", "", workspaceLines(p, s, col-4), col),
		p.box("System", "", systemLines(p, s), col),
	}
	if two {
		out = append(out, beside(cards[0], cards[1], col)...)
		out = append(out, beside(cards[2], cards[3], col)...)
	} else {
		for _, c := range cards {
			out = append(out, c...)
		}
	}
	out = append(out, p.box("Control plane", "phone · ivali dashboard", controlLines(p, s), w)...)
	hint := "  ivali flow start · ivali drift · ivali dashboard · ivali --help"
	out = append(out, p.dim(ansi.Truncate(hint, w, "…")))
	return strings.Join(out, "\n") + "\n"
}

// box draws a rounded card: the title (and an optional right-hand note) in
// the top border, each line padded or cut to fit.
func (p painter) box(title, right string, lines []string, width int) []string {
	inner := width - 4
	used := lipgloss.Width(title) + 5 // "╭─ " title " " … "╮"
	note := ""
	if right != "" && used+lipgloss.Width(right)+3 < width {
		note = p.label(right) + p.border(" ─")
		used += lipgloss.Width(right) + 3 // " " right " ─"
	}
	fill := strings.Repeat("─", max(width-used, 0))
	if note != "" {
		fill += " "
	}
	out := []string{p.border("╭─ ") + p.bold(mauve, title) + p.border(" "+fill) + note + p.border("╮")}
	for _, l := range lines {
		l = ansi.Truncate(l, inner, "…")
		pad := max(inner-lipgloss.Width(l), 0)
		out = append(out, p.border("│")+" "+l+strings.Repeat(" ", pad)+" "+p.border("│"))
	}
	return append(out, p.border("╰"+strings.Repeat("─", max(width-2, 0))+"╯"))
}

// beside places two cards side by side, the shorter padded with blank rows.
func beside(a, b []string, width int) []string {
	blank := "│" + strings.Repeat(" ", max(width-2, 0)) + "│"
	for len(a) < len(b) {
		a = append(a[:len(a)-1:len(a)-1], blank, a[len(a)-1])
	}
	for len(b) < len(a) {
		b = append(b[:len(b)-1:len(b)-1], blank, b[len(b)-1])
	}
	out := make([]string, len(a))
	for i := range a {
		out[i] = a[i] + " " + b[i]
	}
	return out
}

func headerRight(s Snapshot) string {
	var parts []string
	if s.OS != "" {
		parts = append(parts, s.OS)
	}
	if s.Generation > 0 {
		parts = append(parts, fmt.Sprintf("gen %d", s.Generation))
	}
	if s.System.Uptime > 0 {
		parts = append(parts, "up "+span(s.System.Uptime))
	}
	return strings.Join(parts, " · ")
}

func headerLines(p painter, s Snapshot, inner int) []string {
	h, d := healthPill(p, s), syncPill(p, s)
	if lipgloss.Width(h)+4+lipgloss.Width(d) <= inner {
		return []string{h + strings.Repeat(" ", inner-lipgloss.Width(h)-lipgloss.Width(d)) + d}
	}
	return []string{h, d}
}

func healthPill(p painter, s Snapshot) string {
	h := s.Health
	if !h.Known {
		return p.dim("● Health unknown")
	}
	when := ago(s.Now, h.At)
	if s.Now.Sub(h.At) > 30*time.Minute {
		when = p.fg(yellow, when)
	} else {
		when = p.dim(when)
	}
	sep := p.dim(" · ")
	if h.Failed > 0 {
		return p.bold(red, fmt.Sprintf("● %d failing", h.Failed)) + sep + p.value(strings.Join(h.Failing, ", ")) + sep + when
	}
	out := p.bold(green, "● Healthy") + sep + p.label(fmt.Sprintf("%d/%d checks", h.Passed, h.Total))
	if h.Warned > 0 {
		out += sep + p.fg(yellow, plural(h.Warned, "warning"))
	}
	return out + sep + when
}

func syncPill(p painter, s Snapshot) string {
	d := s.Deploy
	switch {
	case d.State == "failed":
		return p.bold(red, "● Last deploy failed") + " " + p.value(short(d.AttemptSHA))
	case d.DeployedSHA == "":
		return p.dim("● Deploy state unknown")
	case d.MainSHA != "" && d.MainSHA != d.DeployedSHA:
		return p.bold(yellow, "● Behind main "+short(d.MainSHA))
	case d.State == "staged":
		return p.bold(yellow, "● Staged "+short(d.DeployedSHA)) + p.dim(" · reboot to apply")
	}
	return p.bold(green, "● In sync "+short(d.DeployedSHA))
}

func deployLines(p painter, s Snapshot, _ int) []string {
	d := s.Deploy
	row := func(k, v string) string { return p.label(fmt.Sprintf("%-9s", k)) + " " + v }
	var out []string
	if d.DeployedSHA != "" {
		out = append(out, row("deployed", p.value(short(d.DeployedSHA))+p.dim(" · "+ago(s.Now, d.DeployedAt))))
	} else {
		out = append(out, row("deployed", p.dim("no record")))
	}
	if d.MainSHA != "" {
		out = append(out, row("main", p.value(short(d.MainSHA))+p.dim(" · fetched "+ago(s.Now, d.FetchedAt))))
	} else {
		out = append(out, row("main", p.dim("not fetched yet")))
	}
	if d.State != "" {
		out = append(out, row("last run", stateColour(p, d.State)))
	}
	return out
}

func stateColour(p painter, state string) string {
	switch state {
	case "complete":
		return p.fg(green, state)
	case "failed":
		return p.fg(red, state)
	}
	return p.fg(yellow, state)
}

// Friendly names for the units the overview shows.
var unitLabels = map[string]string{
	"operations-web-ui": "api",
	"tailscaled":        "tailscale",
}

func serviceLines(p painter, s Snapshot, inner int) []string {
	if len(s.Units) == 0 {
		return []string{p.dim("no data from systemd")}
	}
	cell := inner / 2
	var out []string
	for i := 0; i < len(s.Units); i += 2 {
		line := ""
		for j := i; j < min(i+2, len(s.Units)); j++ {
			u := s.Units[j]
			name := strings.TrimSuffix(u.Name, ".service")
			if l, ok := unitLabels[name]; ok {
				name = l
			}
			var c string
			switch u.State {
			case "active":
				c = p.fg(green, "●") + " " + p.value(name)
			case "activating", "reloading":
				c = p.fg(yellow, "●") + " " + p.value(name+" "+u.State)
			default:
				c = p.fg(red, "●") + " " + p.fg(red, name+" "+u.State)
			}
			if j == i {
				c += strings.Repeat(" ", max(cell-lipgloss.Width(c), 1))
			}
			line += c
		}
		out = append(out, line)
	}
	return out
}

func workspaceLines(p painter, s Snapshot, inner int) []string {
	w := s.Workspace
	if !w.IsRepo {
		return []string{p.dim("not a git checkout")}
	}
	// The ahead/behind counts always show; a long branch name is cut.
	counts := ""
	if w.Ahead > 0 {
		counts += "  " + p.value(fmt.Sprintf("↑%d", w.Ahead))
	}
	if w.Behind > 0 {
		counts += "  " + p.fg(yellow, fmt.Sprintf("↓%d", w.Behind))
	}
	branch := ansi.Truncate(w.Branch, max(inner-lipgloss.Width(counts), 8), "…")
	first := p.bold(mauve, branch) + counts
	var parts []string
	if w.Modified > 0 {
		parts = append(parts, fmt.Sprintf("%d modified", w.Modified))
	}
	if w.Staged > 0 {
		parts = append(parts, fmt.Sprintf("%d staged", w.Staged))
	}
	if w.Untracked > 0 {
		parts = append(parts, fmt.Sprintf("%d new", w.Untracked))
	}
	second := p.fg(green, "clean")
	if len(parts) > 0 {
		second = p.value(strings.Join(parts, " · "))
	}
	return []string{first, second}
}

func systemLines(p painter, s Snapshot) []string {
	sys := s.System
	pct := sys.DiskUsedPct
	c := green
	if pct >= 90 {
		c = red
	} else if pct >= 75 {
		c = yellow
	}
	filled := min(int(pct/10+0.5), 10)
	bar := p.fg(c, strings.Repeat("▓", filled)) + p.dim(strings.Repeat("░", 10-filled))
	disk := p.label("disk  ") + bar + " " + p.value(fmt.Sprintf("%.0f%%", pct))
	mem := p.label("mem   ") + p.value(fmt.Sprintf("%.1f / %.1f GiB", gib(sys.MemUsed), gib(sys.MemTotal))) +
		p.dim(" · ") + p.label("load ") + p.value(fmt.Sprintf("%.2f", sys.Load1))
	lines := []string{disk, mem}
	var extra []string
	if sys.SwapTotal > 0 {
		extra = append(extra, p.label("swap ")+p.value(fmt.Sprintf("%.1f GiB", gib(sys.SwapUsed))))
	}
	if sys.TempC > 0 {
		t := p.value(fmt.Sprintf("%.0f°C", sys.TempC))
		if sys.TempC >= 85 {
			t = p.fg(red, fmt.Sprintf("%.0f°C", sys.TempC))
		}
		extra = append(extra, p.label("cpu ")+t)
	}
	if sys.BatteryStatus != "" {
		b := p.value(fmt.Sprintf("%d%%", sys.BatteryPct))
		if sys.BatteryPct <= 15 && sys.BatteryStatus == "Discharging" {
			b = p.fg(red, fmt.Sprintf("%d%%", sys.BatteryPct))
		}
		if sys.BatteryStatus == "Charging" {
			b += p.dim(" ↑")
		}
		extra = append(extra, p.label("bat ")+b)
	}
	if len(extra) > 0 {
		lines = append(lines, strings.Join(extra, p.dim(" · ")))
	}
	return lines
}

// controlLines are the API's state and its latest jobs (issue #170).
func controlLines(p painter, s Snapshot) []string {
	api := p.dim("● api not on this host")
	for _, u := range s.Units {
		if u.Name == "operations-web-ui.service" {
			if u.State == "active" {
				api = p.fg(green, "●") + " " + p.value("api active") + p.dim(" · desktop, shell, repo and system from the phone")
			} else {
				api = p.fg(red, "● api "+u.State)
			}
		}
	}
	out := []string{api}
	if s.Control.Focus != "" {
		until := "until turned off"
		if u := s.Control.FocusUntil; u != nil {
			until = "until " + u.Local().Format("15:04")
		}
		out = append(out, p.fg(mauve, "◐")+" "+p.value(s.Control.Focus+" Focus")+p.dim(" · "+until))
	}
	if !s.Control.Known {
		return out
	}
	if len(s.Control.Jobs) == 0 {
		return append(out, p.dim("no jobs yet"))
	}
	for _, j := range s.Control.Jobs {
		var st string
		switch j.State {
		case "succeeded":
			st = p.fg(green, "✓")
		case "failed", "interrupted":
			st = p.fg(red, "✗")
		default:
			st = p.fg(yellow, "◌")
		}
		line := st + " " + p.label(fmt.Sprintf("%-8s", j.Kind))
		if j.Detail != "" {
			line += " " + p.value(j.Detail)
		}
		out = append(out, line+p.dim(" · "+j.State+" · "+ago(s.Now, j.At)))
	}
	return out
}

func gib(b uint64) float64 { return float64(b) / (1 << 30) }

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// ago is a short relative time: "just now", "4 min ago", "3h ago", "2d ago".
func ago(now, t time.Time) string {
	if t.IsZero() {
		return "unknown time"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// span is a short duration: "2d 4h", "5h 3m", "12m".
func span(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}
