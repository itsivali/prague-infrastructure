package commands

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/app"
)

// Flow types, commit messages, the source of truth and `ivali flow sync`
// (issue #166).

// flowType is a change type: its branch prefix, its commit type and the
// label shown when choosing one.
type flowType struct {
	Name   string
	Commit string
	Label  string
}

var flowTypes = []flowType{
	{"feature", "feat", "New feature or enhancement"},
	{"bugfix", "fix", "Bug fix"},
	{"module", "module", "New NixOS/Home Manager module"},
	{"security", "security", "Security hardening"},
	{"architecture", "arch", "Architecture changes"},
	{"docs", "docs", "Documentation"},
	{"refactor", "refactor", "Refactor (no behaviour change)"},
	{"chore", "chore", "Maintenance"},
	{"test", "test", "Tests only"},
	{"ci", "ci", "CI and tooling"},
}

func lookupFlowType(name string) (flowType, bool) {
	for _, t := range flowTypes {
		if t.Name == name {
			return t, true
		}
	}
	return flowType{}, false
}

func flowTypeNames() string {
	names := make([]string, len(flowTypes))
	for i, t := range flowTypes {
		names[i] = t.Name
	}
	return strings.Join(names, ", ")
}

// commitTypeForBranch is the commit type for a branch's prefix (feat when
// the prefix is not a flow type).
func commitTypeForBranch(branch string) string {
	prefix, _, _ := strings.Cut(branch, "/")
	if t, ok := lookupFlowType(prefix); ok {
		return t.Commit
	}
	return "feat"
}

// conventionalPrefix matches a description that already starts with a
// commit type, optionally scoped: "docs: …", "feat(api): …".
var conventionalPrefix = regexp.MustCompile(`^([a-z]+)(\([^)]*\))?!?: `)

// commitMessage prefixes the description with the commit type unless it
// already starts with a known one (no "docs: docs: …").
func commitMessage(commitType, description string) string {
	description = strings.TrimSpace(description)
	if m := conventionalPrefix.FindStringSubmatch(description); m != nil {
		for _, t := range flowTypes {
			if m[1] == t.Commit {
				return description
			}
		}
	}
	return commitType + ": " + description
}

// sourceRemote is the remote holding the source of truth: "gitlab" when
// configured, else origin. (Here origin fetches from the GitHub mirror,
// which lags GitLab.)
func sourceRemote(repoDir string) string {
	out, err := gitRun(repoDir, "git", "remote")
	if err == nil {
		for _, r := range strings.Fields(out) {
			if r == "gitlab" {
				return r
			}
		}
	}
	return "origin"
}

// pullMain fast-forwards the checked-out main to the source of truth.
func pullMain(repoDir string) error {
	remote := sourceRemote(repoDir)
	if out, err := gitRun(repoDir, "git", "pull", "--ff-only", remote, "main"); err != nil {
		return fmt.Errorf("pull %s main: %s", remote, strings.TrimSpace(out))
	}
	return nil
}

// syncBranch rebases the current feature branch onto the source of truth's
// main and, when the branch was pushed, pushes it with a lease on the
// commit it had (never overwriting work it has not seen). A conflict aborts
// the rebase and names the files. It returns the new HEAD.
func syncBranch(repoDir string) (string, error) {
	branch, err := gitBranch(repoDir)
	if err != nil {
		return "", err
	}
	if branch == "main" || branch == "" {
		return "", fmt.Errorf("sync works on a feature branch, not main")
	}
	if out, err := gitRun(repoDir, "git", "status", "--porcelain"); err == nil && strings.TrimSpace(out) != "" {
		return "", fmt.Errorf("uncommitted changes: commit them first (ivali flow commit)")
	}
	remote := sourceRemote(repoDir)
	if out, err := gitRun(repoDir, "git", "fetch", remote); err != nil {
		return "", fmt.Errorf("fetch %s: %s", remote, strings.TrimSpace(out))
	}
	// The branch as last pushed, for the lease.
	pushed, _ := gitRun(repoDir, "git", "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch)
	pushed = strings.TrimSpace(pushed)

	if _, err := gitRun(repoDir, "git", "rebase", remote+"/main"); err != nil {
		conflicts, _ := gitRun(repoDir, "git", "diff", "--name-only", "--diff-filter=U")
		_, _ = gitRun(repoDir, "git", "rebase", "--abort")
		files := strings.Join(strings.Fields(conflicts), ", ")
		if files == "" {
			files = "unknown files"
		}
		return "", fmt.Errorf("conflict rebasing onto %s/main in %s: the branch is unchanged; resolve with `git rebase %s/main`, then `ivali flow sync` again", remote, files, remote)
	}
	head, _ := gitRun(repoDir, "git", "rev-parse", "HEAD")
	head = strings.TrimSpace(head)

	if pushed != "" && pushed != head {
		lease := fmt.Sprintf("--force-with-lease=%s:%s", branch, pushed)
		if out, err := gitRun(repoDir, "git", "push", lease, remote, branch); err != nil {
			return head, fmt.Errorf("push %s (lease on %s): %s", branch, pushed[:7], strings.TrimSpace(out))
		}
	}
	return head, nil
}

func flowSync(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "Rebase the feature branch onto main and update its MR",
		Long: `Rebase the current feature branch onto the source of truth's main
(the "gitlab" remote when configured, else origin) and, when the branch was
already pushed, push it again with --force-with-lease, so its merge request
follows. A conflict aborts the rebase, leaves the branch unchanged and
names the files. Never runs on main.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			f := newFlowCtx(a, false)
			f.header("Flow Sync")
			f.stepStart("Rebasing onto " + sourceRemote(f.repoDir) + "/main")
			head, err := syncBranch(f.repoDir)
			if err != nil {
				f.stepFail(err.Error())
				f.stepFailed()
				return err
			}
			f.stepOK("Branch on top of main: " + head[:min(7, len(head))])
			f.stepDone()
			f.nextHint("ivali flow pipeline --watch")
			if f.aiMode {
				data, _ := json.MarshalIndent(map[string]string{"action": "sync", "head": head}, "", "  ")
				fmt.Println(string(data))
			}
			return nil
		},
	}
}
