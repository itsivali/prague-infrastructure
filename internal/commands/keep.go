package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/app"
)

// CmdKeep keeps a risky deploy (keep-or-revert, scripts/lib/
// gitops-guardrails.sh): after a deploy that changed access settings, the
// reconciler rolls back unless the operator keeps it in time. Running this
// at the laptop proves they can still get in.
func CmdKeep(_ *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "keep",
		Short: "Keep the deploy that is waiting (a risky change), so it does not roll back",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			dir := envOr("DEPLOY_STATE_DIR", "/var/lib/deployment")
			b, err := os.ReadFile(filepath.Join(dir, "pending-keep.json")) // #nosec G304 -- the reconciler's state file
			if err != nil {
				fmt.Println("No deploy is waiting to be kept.")
				return nil
			}
			var p struct {
				Commit   string   `json:"commit"`
				Deadline int64    `json:"deadline"`
				Files    []string `json:"files"`
			}
			if err := json.Unmarshal(b, &p); err != nil {
				return err
			}
			left := time.Until(time.Unix(p.Deadline, 0))
			if p.Commit == "" || left <= 0 {
				fmt.Println("No deploy is waiting to be kept (its time is up).")
				return nil
			}
			if err := os.WriteFile(filepath.Join(dir, "keep"), []byte(p.Commit+"\n"), 0o600); err != nil {
				return err
			}
			// The app shows how it ended (internal/api/v1_keep.go).
			if b, err := json.Marshal(map[string]any{"commit": p.Commit, "outcome": "kept", "at": time.Now(), "by": "the laptop (ivali keep)"}); err == nil {
				_ = os.WriteFile(filepath.Join(dir, "last-keep.json"), b, 0o600)
			}
			short := p.Commit
			if len(short) > 7 {
				short = short[:7]
			}
			fmt.Printf("Kept %s (%s left): it will not roll back.\n", short, left.Round(time.Second))
			return nil
		},
	}
}
