package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/itsivali/prague-infrastructure/internal/app"
	"github.com/itsivali/prague-infrastructure/internal/operations"
	"github.com/itsivali/prague-infrastructure/internal/overview"
)

var errNoTerminal = errors.New("not a terminal")

// CmdOverview is the glance view the shell shows on cd into the repository
// (issue #143): deploy, health, services, workspace and system, read from
// local state only.
func CmdOverview(_ *app.App) *cobra.Command {
	var width int
	cmd := &cobra.Command{
		Use:   "overview",
		Short: "Glance at prague: deploy, health, services, workspace, system",
		Long: `Show the overview the shell prints when you cd into the repository.

It reads only local state the platform publishes: the deployment records
(/var/lib/deployment), the last health run (/var/lib/deployment-health),
systemd, git and /proc. No repository scan, no network.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := os.Getwd()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 3*time.Second)
			defer cancel()
			snap := overview.Collect(ctx, overview.Default(dir, operations.CriticalServices()))

			fd := int(os.Stdout.Fd()) // #nosec G115 -- a file descriptor fits in int
			tty := term.IsTerminal(fd)
			cols, _, terr := term.GetSize(fd)
			if !tty {
				terr = errNoTerminal
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(),
				overview.Render(snap, overviewWidth(width, cols, terr), overviewColour(tty, os.Getenv("NO_COLOR"))))
			return err
		},
	}
	cmd.Flags().IntVar(&width, "width", 0, "render for this many columns (default: the terminal's width)")
	return cmd
}

// overviewColour: colour on a terminal unless NO_COLOR is set (no-color.org).
func overviewColour(tty bool, noColor string) bool { return tty && noColor == "" }

// overviewWidth: --width, else the terminal's width, else 80.
func overviewWidth(flag, cols int, err error) int {
	switch {
	case flag > 0:
		return flag
	case err == nil && cols > 0:
		return cols
	}
	return 80
}
