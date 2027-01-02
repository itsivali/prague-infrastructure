package operations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression test for the host's sudo rules.
//
// The GitOps reconciler used to activate with `sudo nixos-rebuild switch`,
// which needed a NOPASSWD rule for the operator (and a careful ordering of
// it after the catch-all: sudo is last-match-wins). Activation now goes
// through the root-owned gitops-activate service (polkit,
// scripts/lib/gitops-activation.sh), and a passwordless nixos-rebuild made
// any code running as the operator root without a password (--flake takes
// a configuration from anywhere). The security review of 2027-01-02
// removed every NOPASSWD rule; this test keeps them from coming back.

func readPragueProfile(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "hosts", "prague", "profile.nix"))
	if err != nil {
		t.Fatalf("read hosts/prague/profile.nix: %v", err)
	}
	return string(data)
}

// No passwordless sudo in the host profile.
func TestSudoHasNoNopasswdRules(t *testing.T) {
	for i, line := range strings.Split(readPragueProfile(t), "\n") {
		code, _, _ := strings.Cut(line, "#")
		if strings.Contains(code, "NOPASSWD") {
			t.Errorf("hosts/prague/profile.nix:%d: passwordless sudo rule %q — deploys use gitops-activate (polkit), not sudo", i+1, strings.TrimSpace(line))
		}
	}
}

// In particular not for nixos-rebuild, the rule that used to be there.
func TestSudoHasNoNixosRebuildRule(t *testing.T) {
	for i, line := range strings.Split(readPragueProfile(t), "\n") {
		code, _, _ := strings.Cut(line, "#")
		if strings.Contains(code, `command = "/run/current-system/sw/bin/nixos-rebuild"`) {
			t.Errorf("hosts/prague/profile.nix:%d: a sudo rule for nixos-rebuild — deploys use gitops-activate (polkit), not sudo", i+1)
		}
	}
}
