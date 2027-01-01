package commands

import (
	"strings"
	"testing"
)

func TestDiffPackages(t *testing.T) {
	before := []string{"firefox-128.0", "vim-9.2.1001-xxd", "fuse-2.9.9", "fuse-3.18.2", "python3.14-black-24.1", "zoom-6.0", "home-manager-path", "dummy-fc-dir1"}
	after := []string{"firefox-129.0", "vim-9.2.1001", "fuse-2.9.9", "fuse-3.18.2", "black-24.1", "obsidian-1.6", "hm-session-vars.sh"}
	added, removed, upgraded := diffPackages(before, after)
	if strings.Join(added, ",") != "obsidian" || strings.Join(removed, ",") != "zoom" || strings.Join(upgraded, ",") != "firefox 128.0 → 129.0" {
		t.Errorf("added %v removed %v upgraded %v", added, removed, upgraded)
	}
}

func TestImpactMarkdown(t *testing.T) {
	im := impact{Added: []string{"obsidian"}, Kernel: "7.2.10 → 7.2.11"}
	md := im.markdown()
	if !strings.Contains(md, "Added (1): obsidian") || !strings.Contains(md, "Reboot needed") || !im.reboot() {
		t.Errorf("markdown = %q", md)
	}
	if !strings.Contains((impact{}).markdown(), "settings only") {
		t.Errorf("empty report")
	}
}
