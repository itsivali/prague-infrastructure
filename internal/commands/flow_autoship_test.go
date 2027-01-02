package commands

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeShip is an autoship over a real temporary checkout, with GitLab, the
// checks and the deploy faked.
type fakeShip struct {
	*autoship
	ran       []string // commands run (not git)
	said      []string
	mrs       map[string]*fakeMR // by branch
	fail      map[string]string  // command name -> output of a failure
	autoMerge []string
}

type fakeMR struct{ iid, state, pipeline string }

func newFakeShip(t *testing.T) *fakeShip {
	t.Helper()
	repo := initTestRepo(t)
	now := time.Now()
	fs := &fakeShip{mrs: map[string]*fakeMR{}, fail: map[string]string{}}
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		return string(out), err
	}
	fs.autoship = &autoship{
		repo: repo, remote: "origin", host: "prague",
		stateDir: t.TempDir(), quiet: 2 * time.Minute,
		now: func() time.Time { return now },
		git: git,
		run: func(_ time.Duration, name string, args ...string) (string, error) {
			fs.ran = append(fs.ran, name+" "+strings.Join(args, " "))
			if out, ok := fs.fail[name]; ok {
				return out, fmt.Errorf("exit status 1")
			}
			return "", nil
		},
		commit: func(msg string) error {
			_, err := gitCommit(repo, msg)
			return err
		},
		mr: func(branch string) (string, string, string) {
			if m := fs.mrs[branch]; m != nil {
				return m.iid, m.state, m.pipeline
			}
			return "", "", ""
		},
		createMR: func(branch, title, _ string) (string, error) {
			fs.mrs[branch] = &fakeMR{iid: "42", state: "opened", pipeline: "running"}
			fs.ran = append(fs.ran, "create MR "+title)
			return "42", nil
		},
		autoMerge: func(iid string) error { fs.autoMerge = append(fs.autoMerge, iid); return nil },
		report: func() (string, bool, error) {
			return "**What this changes on prague**\n- Added (1): obsidian", false, nil
		},
		note: func(iid, body string) error { fs.ran = append(fs.ran, "note !"+iid+" "+body); return nil },
		say:  func(title, body string, bad bool) { fs.said = append(fs.said, title) },
	}
	return fs
}

// edit writes a file and dates it age ago.
func (fs *fakeShip) edit(t *testing.T, path, content string, age time.Duration) {
	t.Helper()
	full := filepath.Join(fs.repo, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	at := fs.now().Add(-age)
	if err := os.Chtimes(full, at, at); err != nil {
		t.Fatal(err)
	}
}

func (fs *fakeShip) branch(t *testing.T) string {
	t.Helper()
	out, _ := fs.git("rev-parse", "--abbrev-ref", "HEAD")
	return strings.TrimSpace(out)
}

func TestAutoship_AddingAPackageShipsIt(t *testing.T) {
	fs := newFakeShip(t)
	fs.edit(t, "packages/gui/notes.nix", "{ pkgs, ... }:\n{\n  ivali.apps.gui = [ pkgs.obsidian ];\n}\n", time.Minute)

	// Saved a minute ago: still being edited.
	if msg, err := fs.tick(); err != nil || msg != "" || fs.branch(t) != "main" {
		t.Fatalf("shipped mid-edit: %q %v", msg, err)
	}

	// Quiet for three minutes: formatted, checked, committed, pushed, MR
	// opened with auto-merge.
	fs.edit(t, "packages/gui/notes.nix", "{ pkgs, ... }:\n{\n  ivali.apps.gui = [ pkgs.obsidian ];\n}\n", 3*time.Minute)
	msg, err := fs.tick()
	if err != nil {
		t.Fatal(err)
	}
	if msg != "!42: feat(packages): add obsidian" {
		t.Errorf("msg = %q", msg)
	}
	b := fs.branch(t)
	if !strings.HasPrefix(b, "auto/") || !strings.Contains(b, "add-obsidian") {
		t.Errorf("branch = %q", b)
	}
	ran := strings.Join(fs.ran, "\n")
	for _, want := range []string{"ivali-fmt packages/gui/notes.nix", "gitleaks git --pre-commit --staged", "nix eval --raw .#nixosConfigurations.prague", "create MR feat(packages): add obsidian", "note !42 **What this changes on prague**"} {
		if !strings.Contains(ran, want) {
			t.Errorf("did not run %q:\n%s", want, ran)
		}
	}
	if len(fs.autoMerge) != 1 || fs.autoMerge[0] != "42" {
		t.Errorf("auto-merge = %v", fs.autoMerge)
	}
	if out, _ := fs.git("ls-remote", "origin", b); !strings.Contains(out, b) {
		t.Errorf("branch not pushed: %q", out)
	}
	if out, _ := fs.git("log", "-1", "--format=%an <%ae>%n%s"); !strings.Contains(out, "Willis Ivali <itsivali@outlook.com>\nfeat(packages): add obsidian") {
		t.Errorf("commit = %q", out)
	}

	// A second change while the MR is open joins it.
	fs.edit(t, "packages/gui/notes.nix", "{ pkgs, ... }:\n{\n  ivali.apps.gui = [ pkgs.obsidian pkgs.anki ];\n}\n", 3*time.Minute)
	if msg, err := fs.tick(); err != nil || msg != "!42: feat(packages): add anki" || fs.branch(t) != b {
		t.Errorf("follow-up: %q %v on %s", msg, err, fs.branch(t))
	}
	if n := strings.Count(strings.Join(fs.ran, "\n"), "create MR"); n != 1 {
		t.Errorf("%d MRs opened, want 1", n)
	}

	// GitLab merged it: back to main, branch gone, deploy started.
	if _, err := fs.git("push", "-q", "origin", b+":main"); err != nil {
		t.Fatal(err)
	}
	fs.mrs[b].state, fs.mrs[b].pipeline = "merged", "success"
	if msg, err := fs.tick(); err != nil || msg != "!42 merged; deploying" {
		t.Fatalf("merged: %q %v", msg, err)
	}
	if fs.branch(t) != "main" {
		t.Errorf("branch after merge = %q", fs.branch(t))
	}
	if out, _ := fs.git("branch", "--list", b); strings.TrimSpace(out) != "" {
		t.Errorf("auto branch not deleted")
	}
	if !strings.Contains(strings.Join(fs.ran, "\n"), "systemctl start --no-block gitops-reconciler.service") {
		t.Errorf("deploy not started:\n%s", strings.Join(fs.ran, "\n"))
	}
	if data, _ := os.ReadFile(filepath.Join(fs.repo, "packages/gui/notes.nix")); !strings.Contains(string(data), "pkgs.anki") {
		t.Errorf("main lacks the shipped change")
	}
}

func TestAutoship_LeavesWorkingBranchesAndPausesAlone(t *testing.T) {
	fs := newFakeShip(t)
	fs.edit(t, "security/hardening.nix", "{ }\n", 10*time.Minute)

	if err := os.WriteFile(fs.offPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, _ := fs.tick(); msg != "" || len(fs.ran) != 0 {
		t.Errorf("shipped while paused: %q %v", msg, fs.ran)
	}
	_ = os.Remove(fs.offPath())

	if _, err := fs.git("switch", "-q", "-c", "feature/wip"); err != nil {
		t.Fatal(err)
	}
	if msg, _ := fs.tick(); msg != "" || len(fs.ran) != 0 {
		t.Errorf("shipped a working branch: %q %v", msg, fs.ran)
	}
}

func TestAutoship_RefusesASecretOnce(t *testing.T) {
	fs := newFakeShip(t)
	fs.fail["gitleaks"] = "Finding: token=ghp_REDACTED\nRuleID: github-pat"
	fs.edit(t, "hosts/prague/profile.nix", "{ token = \"x\"; }\n", 5*time.Minute)

	for range 2 {
		if msg, err := fs.tick(); err != nil || msg != "refused: gitleaks" {
			t.Fatalf("tick: %q %v", msg, err)
		}
	}
	if len(fs.said) != 1 || fs.said[0] != "Not shipped: possible secret" {
		t.Errorf("said = %v, want one warning", fs.said)
	}
	if fs.branch(t) != "main" {
		t.Errorf("branched for a refused change")
	}
	if out, _ := fs.git("diff", "--cached", "--name-only"); strings.TrimSpace(out) != "" {
		t.Errorf("refused change left staged: %q", out)
	}
	if out, _ := fs.git("status", "--porcelain", "--untracked-files=all"); !strings.Contains(out, "hosts/prague/profile.nix") {
		t.Errorf("refused change lost: %q", out)
	}
}

func TestAutoship_ReportsAFailedPipelineOnce(t *testing.T) {
	fs := newFakeShip(t)
	fs.edit(t, "packages/cli/tools.nix", "{ pkgs, ... }: { ivali.apps.cli = [ pkgs.jq ]; }\n", 5*time.Minute)
	if _, err := fs.tick(); err != nil {
		t.Fatal(err)
	}
	b := fs.branch(t)
	fs.mrs[b].pipeline = "failed"
	fs.said = nil
	for range 3 {
		if _, err := fs.tick(); err != nil {
			t.Fatal(err)
		}
	}
	if len(fs.said) != 1 || fs.said[0] != "CI failed" {
		t.Errorf("said = %v", fs.said)
	}
}

func TestAutoshipSubject(t *testing.T) {
	diff := `diff --git a/packages/gui/media.nix b/packages/gui/media.nix
--- a/packages/gui/media.nix
+++ b/packages/gui/media.nix
@@ -1,3 +1,3 @@
-  ivali.apps.gui = [ pkgs.vlc pkgs.zoom-us ];
+  ivali.apps.gui = [ pkgs.vlc pkgs.mpv ]; # pkgs.notthis in a comment
-  ivali.apps.homeManaged = [ "zed-editor" ];
`
	for _, c := range []struct {
		files []string
		diff  string
		want  string
	}{
		{[]string{"packages/gui/media.nix"}, diff, "feat(packages): add mpv; remove zed-editor, zoom-us"},
		{[]string{"security/hardening.nix", "packages/gui/media.nix"}, "", "security: update packages/gui/media.nix, security/hardening.nix"},
		{[]string{"hosts/prague/profile.nix"}, "", "feat(hosts): update hosts/prague/profile.nix"},
		{[]string{"docs/a.md", "README.md"}, "", "docs: update README.md, docs/a.md"},
		{[]string{"a.go", "b.go", "c.go", "d.go", "e.go"}, "", "chore: update a.go, b.go, c.go and 2 more"},
	} {
		if got := autoshipSubject(c.files, c.diff); got != c.want {
			t.Errorf("%v: %q, want %q", c.files, got, c.want)
		}
	}
}

func TestChangedFiles(t *testing.T) {
	got := changedFiles(" M a.nix\x00?? new dir/b.sh\x00R  new.nix\x00old.nix\x00 D gone.go\x00")
	if strings.Join(got, "|") != "a.nix|new dir/b.sh|new.nix|gone.go" {
		t.Errorf("changedFiles = %q", got)
	}
}

func TestMRTitleCap(t *testing.T) {
	long := strings.Repeat("é", 300)
	if got := mrTitle(long); len([]rune(got)) != maxMRTitle || !strings.HasSuffix(got, "…") {
		t.Errorf("mrTitle: %d runes", len([]rune(got)))
	}
	if mrTitle(" short ") != "short" {
		t.Errorf("short title changed")
	}
}

// Auto-merge is set only once the MR has a pipeline: on an MR with none yet
// it could merge at once, before CI ran. A failed pipeline is refused.
func TestFlowAutoMerge_WaitsForThePipeline(t *testing.T) {
	autoMergePoll = 10 * time.Millisecond
	defer func() { autoMergePoll = 5 * time.Second }()
	log := filepath.Join(t.TempDir(), "glab.log")
	for _, c := range []struct {
		pipeline string // what the pipeline endpoints answer
		wantErr  string
		merged   bool
	}{
		{`{"status":"running"}`, "", true},
		{`[]`, "no pipeline", false},
		{`{"status":"failed"}`, "pipeline failed", false},
	} {
		_ = os.Remove(log)
		writeFakeGlab(t, fmt.Sprintf(`echo "$*" >> %s
case "$*" in
  *"/pipeline") echo '%s'; if [ '%s' = '[]' ]; then exit 1; fi ;;
  *"/pipelines") echo '[]' ;;
  *) echo merged ;;
esac
`, log, c.pipeline, c.pipeline))
		err := flowAutoMerge(&flowCtx{repoDir: t.TempDir()}, "7", 50*time.Millisecond)
		if (c.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s: err = %v, want %q", c.pipeline, err, c.wantErr)
		}
		calls, _ := os.ReadFile(log)
		if got := strings.Contains(string(calls), "api -X PUT projects/:id/merge_requests/7/merge -f merge_when_pipeline_succeeds=true -f should_remove_source_branch=true"); got != c.merged {
			t.Errorf("%s: merge called = %v:\n%s", c.pipeline, got, calls)
		}
	}
}

func TestAutoship_HoldsSuspiciousChangesUntilApproved(t *testing.T) {
	fs := newFakeShip(t)
	fs.edit(t, "flake.lock", "{}\n", 5*time.Minute)
	if msg, err := fs.tick(); err != nil || !strings.HasPrefix(msg, "held: changes flake.lock") {
		t.Fatalf("tick: %q %v", msg, err)
	}
	if msg, _ := fs.tick(); !strings.HasPrefix(msg, "held") || len(fs.said) != 1 || fs.said[0] != "Held for approval" {
		t.Errorf("second tick: %q, said %v", msg, fs.said)
	}
	if fs.branch(t) != "main" {
		t.Fatalf("a held change was branched")
	}

	// `ivali flow autoship approve`: the same change now ships.
	key, err := fs.stagedKey()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fs.git("reset", "-q")
	st := fs.load()
	if st.Held != key {
		t.Fatalf("held %q, approving %q", st.Held, key)
	}
	st.Approved = key
	fs.save(st)
	if msg, err := fs.tick(); err != nil || !strings.HasPrefix(msg, "!42: ") {
		t.Errorf("approved change: %q %v", msg, err)
	}
}

func TestAutoship_HoldsMassDeletionAndEmptiedFiles(t *testing.T) {
	fs := newFakeShip(t)
	big := strings.Repeat("line\n", 50)
	for i := range 6 {
		fs.edit(t, fmt.Sprintf("docs/f%d.md", i), big, time.Hour)
	}
	if _, err := fs.git("add", "-A"); err != nil {
		t.Fatal(err)
	}
	if err := fs.commit("docs"); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		_ = os.Remove(filepath.Join(fs.repo, fmt.Sprintf("docs/f%d.md", i)))
	}
	fs.edit(t, "docs/f5.md", "line\n", 5*time.Minute)
	msg, err := fs.tick()
	if err != nil || !strings.Contains(msg, "deletes 5 files") || !strings.Contains(msg, "removes 49 of 50 lines from docs/f5.md") {
		t.Errorf("tick: %q %v", msg, err)
	}
}

func TestAutoship_OneDeployPerGap(t *testing.T) {
	fs := newFakeShip(t)
	now := fs.now()
	clock := now
	fs.now = func() time.Time { return clock }
	ship := func(name string) string {
		t.Helper()
		fs.edit(t, "packages/cli/"+name+".nix", "{ pkgs, ... }: { ivali.apps.cli = [ pkgs."+name+" ]; }\n", 5*time.Minute)
		if _, err := fs.tick(); err != nil {
			t.Fatal(err)
		}
		b := fs.branch(t)
		if _, err := fs.git("push", "-q", "origin", b+":main"); err != nil {
			t.Fatal(err)
		}
		fs.mrs[b].state = "merged"
		msg, err := fs.tick()
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	if msg := ship("jq"); msg != "!42 merged; deploying" {
		t.Fatalf("first: %q", msg)
	}
	clock = clock.Add(3 * time.Minute)
	if msg := ship("fd"); !strings.HasPrefix(msg, "!42 merged; deploy in 7m") {
		t.Fatalf("second, 3 minutes later: %q", msg)
	}
	if n := strings.Count(strings.Join(fs.ran, "\n"), "gitops-reconciler"); n != 1 {
		t.Errorf("%d deploys started, want 1 so far", n)
	}
	clock = clock.Add(8 * time.Minute)
	if msg, _ := fs.tick(); msg != "!42 merged; deploying" {
		t.Errorf("after the gap: %q", msg)
	}
	if n := strings.Count(strings.Join(fs.ran, "\n"), "gitops-reconciler"); n != 2 {
		t.Errorf("%d deploys started, want 2", n)
	}
}

// GitLab answers 405 while it is still checking a new MR: retried.
func TestFlowAutoMerge_RetriesWhileGitLabChecks(t *testing.T) {
	autoMergePoll = 10 * time.Millisecond
	defer func() { autoMergePoll = 5 * time.Second }()
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	writeFakeGlab(t, fmt.Sprintf(`case "$*" in
  *"/pipeline") echo '{"status":"pending"}' ;;
  *"/merge "*)
    n=$(cat %[1]s 2>/dev/null || echo 0); n=$((n+1)); echo $n > %[1]s
    if [ $n -lt 3 ]; then echo '{"message":"405 Method Not Allowed"}'; exit 1; fi
    echo '{"merge_when_pipeline_succeeds":true}' ;;
esac
`, count))
	if err := flowAutoMerge(&flowCtx{repoDir: dir}, "9", 2*time.Second); err != nil {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(count); strings.TrimSpace(string(b)) != "3" {
		t.Errorf("merge attempts = %s, want 3", b)
	}
}

func TestDescribeChanges(t *testing.T) {
	diff := `diff --git a/hosts/prague.nix b/hosts/prague.nix
index 1..2 100644
--- a/hosts/prague.nix
+++ b/hosts/prague.nix
@@ -1,4 +1,5 @@
-            rescanIntervalS = 3600;
+            # Changes show up at once.
+            rescanIntervalS = 5;
+            fsWatcherDelayS = 1;
-          natEnabled = false;
diff --git a/packages/gui/notes.nix b/packages/gui/notes.nix
new file mode 100644
--- /dev/null
+++ b/packages/gui/notes.nix
@@ -0,0 +1,3 @@
+{ pkgs, ... }:
+{
+  ivali.apps.gui = [ pkgs.obsidian ];
diff --git a/README.md b/README.md
--- a/README.md
+++ b/README.md
@@ -1 +1,2 @@
-old line
+new line
+another line
`
	got := describeChanges(diff)
	if len(got) != 3 {
		t.Fatalf("%d files: %+v", len(got), got)
	}
	byPath := map[string]fileChange{}
	for _, c := range got {
		byPath[c.Path] = c
	}
	if s := byPath["hosts/prague.nix"].summary(5); s != "rescanIntervalS: 3600 → 5, fsWatcherDelayS = 1, removed natEnabled" {
		t.Errorf("prague.nix: %q", s)
	}
	if c := byPath["packages/gui/notes.nix"]; c.Status != "added" || c.summary(5) != "adds obsidian" {
		t.Errorf("notes.nix: %+v %q", c, c.summary(5))
	}
	if s := byPath["README.md"].summary(5); s != "+2 −1 lines" {
		t.Errorf("README.md: %q", s)
	}
	one := describeChanges(diff[:strings.Index(diff, "diff --git a/packages")])
	if title := changeTitle(one); title != "prague.nix — rescanIntervalS: 3600 → 5, fsWatcherDelayS = 1 and 1 more" {
		t.Errorf("title = %q", title)
	}
	md := changeMarkdown(got)
	for _, want := range []string{"## What changed", "**`hosts/prague.nix`** (modified)", "  - `rescanIntervalS: 3600 → 5`", "**`README.md`** (modified): +2 −1 lines"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if s := autoshipSubject([]string{"hosts/prague.nix"}, diff[:strings.Index(diff, "diff --git a/packages")]); s != "feat(hosts): prague.nix — rescanIntervalS: 3600 → 5, fsWatcherDelayS = 1 and 1 more" {
		t.Errorf("subject = %q", s)
	}
}
