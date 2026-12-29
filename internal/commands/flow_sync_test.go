package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Issue #166: ivali flow enhancements found while merging #164/#165.
//   - A branch rebased after main moved could not be pushed (flow push has
//     no force), so a new MR replaced each conflicting one: `ivali flow sync`
//     rebases onto the source of truth's main and pushes with a lease.
//   - origin fetches from the GitHub mirror, which lags GitLab: merge pulled
//     a stale main. Pulls now come from the remote whose URL is GitLab
//     (the "gitlab" remote when present), fast-forward only.
//   - chore/refactor/test/ci were "invalid type".
//   - A description already starting with its type gave "docs: docs: ...".

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// twoRemotes: a clone whose origin is a lagging mirror and whose "gitlab"
// remote is the source of truth, plus a second clone of gitlab ("other") to
// move main forward.
func twoRemotes(t *testing.T) (local, other, gitlab, mirror string) {
	t.Helper()
	tmp := t.TempDir()
	gitlab, mirror = filepath.Join(tmp, "gitlab.git"), filepath.Join(tmp, "mirror.git")
	for _, b := range []string{gitlab, mirror} {
		if out, err := exec.Command("git", "init", "--bare", "-b", "main", b).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	other = filepath.Join(tmp, "other")
	if out, err := exec.Command("git", "clone", gitlab, other).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	git(t, other, "config", "user.email", "t@t")
	git(t, other, "config", "user.name", "T")
	git(t, other, "checkout", "-B", "main")
	write(t, filepath.Join(other, "a.txt"), "one\n")
	git(t, other, "add", ".")
	git(t, other, "commit", "-m", "initial")
	git(t, other, "push", "origin", "main")
	git(t, other, "push", mirror, "main")

	local = filepath.Join(tmp, "local")
	if out, err := exec.Command("git", "clone", mirror, local).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	git(t, local, "config", "user.email", "t@t")
	git(t, local, "config", "user.name", "T")
	git(t, local, "remote", "add", "gitlab", gitlab)
	git(t, local, "fetch", "gitlab")
	return local, other, gitlab, mirror
}

// advanceMain commits on gitlab's main only (the mirror lags).
func advanceMain(t *testing.T, other, file, content string) string {
	t.Helper()
	write(t, filepath.Join(other, file), content)
	git(t, other, "add", ".")
	git(t, other, "commit", "-m", "main moves: "+file)
	git(t, other, "push", "origin", "main")
	return git(t, other, "rev-parse", "HEAD")
}

func TestFlowTypes(t *testing.T) {
	for _, n := range []string{"feature", "bugfix", "module", "security", "architecture", "docs", "chore", "refactor", "test", "ci"} {
		if _, ok := lookupFlowType(n); !ok {
			t.Errorf("type %q is not accepted", n)
		}
	}
	if _, ok := lookupFlowType("nonsense"); ok {
		t.Error("an unknown type is accepted")
	}
	for branch, want := range map[string]string{
		"feature/x": "feat", "bugfix/x": "fix", "docs/x": "docs", "architecture/x": "arch",
		"chore/x": "chore", "refactor/x": "refactor", "test/x": "test", "ci/x": "ci",
	} {
		if got := commitTypeForBranch(branch); got != want {
			t.Errorf("commitTypeForBranch(%q) = %q, want %q", branch, got, want)
		}
	}
}

func TestCommitMessage_NoDoubledPrefix(t *testing.T) {
	for _, c := range []struct{ typ, desc, want string }{
		{"docs", "docs: remove X", "docs: remove X"},
		{"feat", "feat(api): add Y", "feat(api): add Y"},
		{"fix", "flow: drop Z", "fix: flow: drop Z"},
		{"fix", "fix: flow: drop Z", "fix: flow: drop Z"},
		{"chore", "tidy", "chore: tidy"},
	} {
		if got := commitMessage(c.typ, c.desc); got != c.want {
			t.Errorf("commitMessage(%q, %q) = %q, want %q", c.typ, c.desc, got, c.want)
		}
	}
}

func TestSourceRemote_PrefersGitLab(t *testing.T) {
	local, _, _, _ := twoRemotes(t)
	if got := sourceRemote(local); got != "gitlab" {
		t.Errorf("sourceRemote = %q, want gitlab", got)
	}
	git(t, local, "remote", "remove", "gitlab")
	if got := sourceRemote(local); got != "origin" {
		t.Errorf("without a gitlab remote, sourceRemote = %q, want origin", got)
	}
}

func TestPullMain_FromTheSourceOfTruth(t *testing.T) {
	local, other, _, _ := twoRemotes(t)
	want := advanceMain(t, other, "b.txt", "two\n")
	if err := pullMain(local); err != nil {
		t.Fatal(err)
	}
	if got := git(t, local, "rev-parse", "HEAD"); got != want {
		t.Errorf("main is %s after pull, want gitlab's %s (pulled the lagging mirror?)", got[:7], want[:7])
	}
}

func TestSyncBranch_RebasesAndPushesWithLease(t *testing.T) {
	local, other, gitlab, _ := twoRemotes(t)
	git(t, local, "checkout", "-b", "feature/x", "gitlab/main")
	write(t, filepath.Join(local, "c.txt"), "feature\n")
	git(t, local, "add", ".")
	git(t, local, "commit", "-m", "feature work")
	git(t, local, "push", "gitlab", "feature/x")
	mainSHA := advanceMain(t, other, "b.txt", "two\n")

	if _, err := syncBranch(local); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.Command("git", "-C", local, "merge-base", "--is-ancestor", mainSHA, "HEAD").CombinedOutput(); err != nil {
		t.Error("the branch is not on top of the new main")
	}
	remote := strings.Fields(git(t, gitlab, "rev-parse", "refs/heads/feature/x"))[0]
	if remote != git(t, local, "rev-parse", "HEAD") {
		t.Error("the rebased branch was not pushed")
	}
}

func TestSyncBranch_ConflictAbortsAndExplains(t *testing.T) {
	local, other, _, _ := twoRemotes(t)
	git(t, local, "checkout", "-b", "feature/x", "gitlab/main")
	write(t, filepath.Join(local, "a.txt"), "feature\n")
	git(t, local, "add", ".")
	git(t, local, "commit", "-m", "feature edits a")
	before := git(t, local, "rev-parse", "HEAD")
	advanceMain(t, other, "a.txt", "main\n")

	_, err := syncBranch(local)
	if err == nil || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("err = %v, want a conflict naming a.txt", err)
	}
	if got := git(t, local, "rev-parse", "HEAD"); got != before {
		t.Error("the branch changed after an aborted sync")
	}
	if _, err := os.Stat(filepath.Join(local, ".git", "rebase-merge")); err == nil {
		t.Error("a rebase was left in progress")
	}
}

func TestSyncBranch_RefusesMain(t *testing.T) {
	local, _, _, _ := twoRemotes(t)
	if _, err := syncBranch(local); err == nil || !strings.Contains(err.Error(), "main") {
		t.Errorf("err = %v, want a refusal on main", err)
	}
}
