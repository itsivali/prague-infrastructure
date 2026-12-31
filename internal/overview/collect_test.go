package overview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Issue #143: the overview reads only local state the platform publishes —
// the deploy records, the health results, systemd, git and /proc — with no
// repository scan and no network, so it is fast enough to run on every cd.

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCollectDeploy(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "last-deploy.json", `{"state":"complete","commit_sha":"50d2f9df0000000000000000000000000000beef","timestamp":"2026-12-26T21:20:59+03:00"}`)
	write(t, dir, "desired.json", `{"branch":"main","commit_sha":"60e3aa110000000000000000000000000000cafe","fetched_at":"2026-12-27T10:00:24+03:00"}`)
	d := collectDeploy(dir)
	if d.DeployedSHA != "50d2f9df0000000000000000000000000000beef" || d.State != "complete" || d.MainSHA != "60e3aa110000000000000000000000000000cafe" {
		t.Errorf("deploy = %+v", d)
	}
	if d.DeployedAt.IsZero() || d.FetchedAt.IsZero() {
		t.Errorf("timestamps not parsed: %+v", d)
	}
}

func TestCollectDeploy_FailedAttemptKeepsLastGoodCommit(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "last-deploy.json", `{"state":"failed","commit_sha":"cccc","timestamp":"2026-12-26T16:21:15+03:00"}`)
	write(t, dir, "history/20261226-155303-prague.json", `{"state":"complete","commit_sha":"aaaa","timestamp":"2026-12-26T15:53:03+03:00"}`)
	d := collectDeploy(dir)
	if d.State != "failed" || d.DeployedSHA != "aaaa" || d.AttemptSHA != "cccc" {
		t.Errorf("deploy = %+v, want failed attempt cccc, deployed aaaa", d)
	}
}

func TestCollectHealth(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "last-results.json", `{"timestamp":"2026-12-27T19:40:01+03:00","passed":23,"warned":0,"failed":1,"total":24,
	  "checks":[{"name":"ping","status":"fail","message":"no internet connectivity"},{"name":"dns","status":"pass","message":"ok"}]}`)
	h := collectHealth(dir)
	if !h.Known || h.Passed != 23 || h.Failed != 1 || h.Total != 24 || h.At.IsZero() {
		t.Errorf("health = %+v", h)
	}
	if !slices.Equal(h.Failing, []string{"ping"}) {
		t.Errorf("failing = %v, want [ping]", h.Failing)
	}
	if h := collectHealth(t.TempDir()); h.Known {
		t.Errorf("no results file must be unknown, got %+v", h)
	}
}

func TestCollectGeneration(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "system-40-link")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	if err := os.Chtimes(target, when, when); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("system-40-link", filepath.Join(dir, "system")); err != nil {
		t.Fatal(err)
	}
	g, at := collectGeneration(filepath.Join(dir, "system"))
	if g != 40 || !at.Equal(when) {
		t.Errorf("generation = %d at %v, want 40 at %v", g, at, when)
	}
}

func TestParseOSRelease(t *testing.T) {
	got := parseOSRelease("NAME=NixOS\nVERSION_ID=\"26.11\"\nPRETTY_NAME=\"NixOS 26.11 (Zebra)\"\n")
	if got != "NixOS 26.11" {
		t.Errorf("os = %q, want NixOS 26.11", got)
	}
}

func TestParseUnits(t *testing.T) {
	out := "Id=sshd.service\nLoadState=loaded\nActiveState=active\n\n" +
		"Id=grafana-server.service\nLoadState=not-found\nActiveState=inactive\n\n" +
		"Id=nginx.service\nLoadState=loaded\nActiveState=failed\n"
	got := parseUnits(out)
	want := []Unit{{Name: "sshd.service", State: "active"}, {Name: "nginx.service", State: "failed"}}
	if !slices.Equal(got, want) {
		t.Errorf("units = %+v, want %+v (units the host does not define are left out)", got, want)
	}
}

func TestCollectUnits_OneSystemctlCall(t *testing.T) {
	var calls []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return []byte("Id=sshd.service\nLoadState=loaded\nActiveState=active\n"), nil
	}
	units := collectUnits(context.Background(), run, []string{"sshd.service", "nginx.service"})
	if len(calls) != 1 || !strings.Contains(calls[0], "show") || !strings.Contains(calls[0], "sshd.service nginx.service") {
		t.Errorf("systemctl calls = %q, want one show for all units", calls)
	}
	if len(units) != 1 {
		t.Errorf("units = %+v", units)
	}
	failing := func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("no systemd") }
	if u := collectUnits(context.Background(), failing, []string{"sshd.service"}); u != nil {
		t.Errorf("systemctl failure must give no units, got %+v", u)
	}
}

func TestParsePorcelain(t *testing.T) {
	out := "# branch.oid 4c04792\n# branch.head feature/tui\n# branch.upstream gitlab/feature/tui\n# branch.ab +2 -1\n" +
		"1 .M N... 100644 100644 100644 a b internal/x.go\n" +
		"1 M. N... 100644 100644 100644 a b internal/y.go\n" +
		"1 MM N... 100644 100644 100644 a b internal/z.go\n" +
		"? new.txt\n? other.txt\n"
	w := parsePorcelain(out)
	want := Workspace{IsRepo: true, Branch: "feature/tui", Ahead: 2, Behind: 1, Modified: 2, Staged: 2, Untracked: 2}
	if w != want {
		t.Errorf("workspace = %+v, want %+v", w, want)
	}
	if w := parsePorcelain("# branch.oid (initial)\n# branch.head (detached)\n"); w.Branch != "detached" {
		t.Errorf("detached head = %q", w.Branch)
	}
}

func TestCollectSystem(t *testing.T) {
	proc := t.TempDir()
	write(t, proc, "meminfo", "MemTotal:        8000000 kB\nMemFree:          500000 kB\nMemAvailable:    3700000 kB\n")
	write(t, proc, "loadavg", "0.42 0.30 0.25 1/600 1234\n")
	write(t, proc, "uptime", "187200.55 300000.00\n")
	s := collectSystem(proc, "/")
	if s.MemTotal != 8000000*1024 || s.MemUsed != (8000000-3700000)*1024 || s.Load1 != 0.42 || s.Uptime != 52*time.Hour {
		t.Errorf("system = %+v", s)
	}
	if s.DiskUsedPct <= 0 || s.DiskUsedPct > 100 {
		t.Errorf("disk used = %v%%, want a percentage of /", s.DiskUsedPct)
	}
}

// Issue #170: the overview shows the control plane's newest jobs, read
// only from the API's job records.
func TestCollectJobs_NewestFirst(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"20261230T100000Z-aaaaaaaa.json": `{"id":"20261230T100000Z-aaaaaaaa","kind":"deploy","state":"succeeded","created":"2026-12-30T10:00:00Z"}`,
		"20261230T110000Z-bbbbbbbb.json": `{"id":"20261230T110000Z-bbbbbbbb","kind":"shell","state":"failed","params":{"command":"make"},"created":"2026-12-30T11:00:00Z","finished":"2026-12-30T11:01:00Z"}`,
		"20261230T120000Z-cccccccc.json": `{"id":"20261230T120000Z-cccccccc","kind":"restart","state":"running","params":{"unit":"nginx.service"},"created":"2026-12-30T12:00:00Z"}`,
		"broken.json":                    `{`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := collectJobs(dir, 2)
	if !c.Known || len(c.Jobs) != 2 || c.Jobs[0].Kind != "restart" || c.Jobs[0].Detail != "nginx.service" ||
		c.Jobs[1].Detail != "make" || c.Jobs[1].At.Minute() != 1 {
		t.Errorf("jobs = %+v", c)
	}
	if c := collectJobs(filepath.Join(dir, "missing"), 3); c.Known {
		t.Errorf("a missing directory is known: %+v", c)
	}
}

func TestCollectFocus_LabelAndExpiry(t *testing.T) {
	dir := t.TempDir()
	state, modes := filepath.Join(dir, "focus.json"), filepath.Join(dir, "modes.json")
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	if err := os.WriteFile(state, []byte(`{"mode":"sleep","until":"2027-01-01T07:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modes, []byte(`[{"name":"sleep","label":"Sleep"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if label, until := collectFocus(state, modes, now); label != "Sleep" || until == nil || until.Hour() != 7 {
		t.Errorf("active: %q %v", label, until)
	}
	if label, _ := collectFocus(state, modes, now.Add(12*time.Hour)); label != "" {
		t.Errorf("after its end: %q", label)
	}
	if label, _ := collectFocus(filepath.Join(dir, "none.json"), modes, now); label != "" {
		t.Errorf("no state: %q", label)
	}
}
