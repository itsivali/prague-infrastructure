package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/itsivali/prague-infrastructure/internal/repository"
	"github.com/itsivali/prague-infrastructure/internal/scanner"
	"github.com/itsivali/prague-infrastructure/internal/terminal"
)

// Issue #164: the module catalog lives in docs/handbook/ (formerly
// opencode/, renamed with the AI tool configuration removed).
func TestWriteHandbookModules(t *testing.T) {
	root := t.TempDir()
	r := &repository.Repository{Root: root, Result: &scanner.ScanResult{
		AllModules: []scanner.Module{{RelPath: "networking/time.nix"}},
	}}
	if err := writeHandbookModules(terminal.New(), r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "handbook", "modules.md")); err != nil {
		t.Errorf("catalog not written to docs/handbook/modules.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "opencode")); err == nil {
		t.Error("an opencode/ directory was created")
	}
}
