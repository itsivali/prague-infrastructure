package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/app"
)

// ivali flow is called non-interactively by AI agents and CI. It must never
// spawn opencode on their behalf
// unless --implement was given explicitly: on 2026-12-22 `ivali flow start`
// from a non-TTY started opencode, which tried to edit the working tree and
// asked the operator for a device code.
func TestImplementWanted(t *testing.T) {
	cases := []struct {
		name                         string
		changed, value, ai, fallback bool
		want                         bool
	}{
		{"start, interactive, flag absent", false, false, false, false, false},
		{"start, non-TTY, flag absent", false, false, true, false, false},
		{"start, non-TTY, --implement", true, true, true, false, true},
		{"start, interactive, --implement", true, true, false, false, true},
		{"run, interactive, flag absent keeps its default", false, true, false, true, true},
		{"run, non-TTY, flag absent", false, true, true, true, false},
		{"run, non-TTY, --implement=false", true, false, true, true, false},
		{"run, non-TTY, --implement", true, true, true, true, true},
		{"run, interactive, --implement=false", true, false, false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := implementWanted(c.changed, c.value, c.ai); got != c.want {
				t.Errorf("implementWanted(changed=%v, value=%v, ai=%v) = %v, want %v", c.changed, c.value, c.ai, got, c.want)
			}
		})
	}
}

// The start and run commands must route their flag through implementWanted:
// with no --implement on the command line and no TTY, neither asks for AI.
func TestFlowCommandsDoNotImplementByDefaultWithoutTTY(t *testing.T) {
	for _, name := range []string{"start", "run"} {
		cmd := flowSubcommand(t, name)
		if err := cmd.ParseFlags([]string{}); err != nil {
			t.Fatal(err)
		}
		value, _ := cmd.Flags().GetBool("implement")
		if implementWanted(cmd.Flags().Changed("implement"), value, true) {
			t.Errorf("flow %s: AI implementation requested without --implement in non-TTY mode", name)
		}
	}
}

func flowSubcommand(t *testing.T, name string) *cobra.Command {
	t.Helper()
	for _, c := range CmdFlow(&app.App{}).Commands() {
		if c.Name() == name {
			return c
		}
	}
	t.Fatalf("flow %s not found", name)
	return nil
}

// GNOME Remote Desktop was retired with GNOME (2026-12-22): `ivali remote`
// drove an ivali-remote-desktop helper that no longer exists, so the
// command is gone rather than left to fail at runtime.
func TestRootHasNoRemoteDesktopCommand(t *testing.T) {
	for _, c := range Root(&app.App{}).Commands() {
		if c.Name() == "remote" {
			t.Fatal("ivali remote (GNOME Remote Desktop) is still registered")
		}
	}
}

// Issue #165: the former fallback tools were uninstalled in #146;
// --implement must not run a leftover binary of either.
func TestRunAITool_NoKiloOrAgyFallback(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")
	for _, name := range []string{"kilo", "agy"} {
		script := "#!/bin/sh\necho " + name + " >> " + marker + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	if _, err := runAITool(t.TempDir(), "prompt"); err == nil {
		t.Error("succeeded without opencode")
	}
	if b, _ := os.ReadFile(marker); len(b) > 0 {
		t.Errorf("ran a removed tool: %s", b)
	}
	if got := routeTask("fix a typo"); got != "opencode" {
		t.Errorf("routeTask() = %q with only kilo/agy on PATH, want opencode", got)
	}
}
