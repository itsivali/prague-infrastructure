package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/app"
)

// Autoship: save a change in the checkout and it ships. After the files
// have been quiet for a while it formats them, checks them (no leaked
// secrets, the host still evaluates), commits them to an auto/ branch,
// opens an MR that merges itself when CI passes, and when GitLab has merged
// it, returns to main and starts the GitOps reconciler. It only acts on
// main and on its own auto/ branches: work on any other branch is left
// alone, so a branch is how to keep unfinished work from shipping.

const (
	autoshipPrefix   = "auto/"
	autoshipInterval = 20 * time.Second
	// autoshipQuiet is how long the changed files must be untouched first,
	// so a change is shipped when it is finished, not mid-edit.
	autoshipQuiet = 2 * time.Minute
	// autoshipDeployGap is the least time between two deploys autoship
	// starts; merges in between go out together with the next one.
	autoshipDeployGap = 10 * time.Minute
)

// heldPaths are files whose change autoship holds for approval: secrets,
// the pinned inputs, CI and the guardrails themselves.
var heldPaths = []string{"secrets/", ".sops.yaml", "flake.lock", ".gitlab-ci.yml", ".github/", "security/invariants.nix", "tests/security-invariants.nix", "lib/formatter.nix"}

// autoship is one checkout's shipper. Its commands are fields so tests can
// replace them.
type autoship struct {
	repo, remote, host string
	stateDir           string
	quiet              time.Duration
	now                func() time.Time

	// git runs git in the checkout; run runs any other command there.
	git func(args ...string) (string, error)
	run func(timeout time.Duration, name string, args ...string) (string, error)
	// commit makes the commit with the operator's authorship.
	commit func(msg string) error
	// mr is the open or merged MR from branch: its IID, state (opened,
	// merged, closed) and pipeline status; iid "" when there is none.
	mr func(branch string) (iid, state, pipeline string)
	// createMR opens an MR and returns its IID; updateMR rewrites an open
	// one's title and description (a later change joined it).
	createMR func(branch, title, description string) (string, error)
	updateMR func(iid, title, description string) error
	// autoMerge sets merge-when-CI-passes on an MR.
	autoMerge func(iid string) error
	// report is what the change does to the system (markdown) and whether
	// it needs a reboot; note comments on an MR.
	report func() (string, bool, error)
	note   func(iid, body string) error
	// say tells the operator: a toast on the laptop; bad ones also go to
	// the phone.
	say func(title, body string, bad bool)
}

type autoshipState struct {
	// Failed is the change (its diff's hash) the local checks refused, so
	// the same refusal is reported once, not every tick.
	Failed string `json:"failed,omitempty"`
	// Reported is branch@pipeline-status already reported (a CI failure).
	Reported string `json:"reported,omitempty"`
	// Held is the change held for approval; Approved the one approved
	// (`ivali flow autoship approve`).
	Held     string `json:"held,omitempty"`
	Approved string `json:"approved,omitempty"`
	// LastDeploy is when autoship last started a deploy; PendingDeploy a
	// merge waiting for the gap after it.
	LastDeploy    time.Time `json:"last_deploy,omitzero"`
	PendingDeploy string    `json:"pending_deploy,omitempty"`
}

func (s *autoship) statePath() string { return filepath.Join(s.stateDir, "state.json") }
func (s *autoship) offPath() string   { return filepath.Join(s.stateDir, "off") }

func (s *autoship) load() autoshipState {
	var st autoshipState
	if b, err := os.ReadFile(s.statePath()); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (s *autoship) save(st autoshipState) {
	if err := os.MkdirAll(s.stateDir, 0o700); err != nil {
		return
	}
	b, _ := json.Marshal(st)
	_ = os.WriteFile(s.statePath(), b, 0o600)
}

// paused reports whether `ivali flow autoship off` is in effect.
func (s *autoship) paused() bool { return fileExists(s.offPath()) }

// busy reports a git operation in progress: a merge, rebase, cherry-pick or
// another command holding the index.
func (s *autoship) busy() bool {
	gitDir, err := s.git("rev-parse", "--absolute-git-dir")
	if err != nil {
		return true
	}
	for _, p := range []string{"index.lock", "MERGE_HEAD", "REBASE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		if fileExists(filepath.Join(gitDir, p)) {
			return true
		}
	}
	return false
}

// changedFiles lists the paths that differ from HEAD or are new (deleted
// ones too), from `git status --porcelain=v1 -z`.
func changedFiles(porcelain string) []string {
	var out []string
	entries := strings.Split(porcelain, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		out = append(out, e[3:])
		if e[0] == 'R' || e[0] == 'C' {
			i++ // the rename's old path
		}
	}
	return out
}

// quietSince is the newest modification among paths (missing ones, being
// deletions, count as untouched).
func quietSince(repo string, paths []string) time.Time {
	var newest time.Time
	for _, p := range paths {
		if fi, err := os.Lstat(filepath.Join(repo, p)); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest
}

// tick does at most one step and says what it did ("" for nothing).
func (s *autoship) tick() (string, error) {
	if s.paused() || s.busy() {
		return "", nil
	}
	branch, err := s.git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	branch = strings.TrimSpace(branch)
	if branch != "main" && !strings.HasPrefix(branch, autoshipPrefix) {
		return "", nil // someone's working branch
	}
	st := s.load()
	if st.PendingDeploy != "" && s.now().Sub(st.LastDeploy) >= autoshipDeployGap {
		msg := s.deploy(st.PendingDeploy, &st)
		s.save(st)
		return msg, nil
	}

	if strings.HasPrefix(branch, autoshipPrefix) {
		done, msg, err := s.followMR(branch, &st)
		s.save(st)
		if done || err != nil {
			return msg, err
		}
	}

	porcelain, err := s.git("status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	files := changedFiles(porcelain)
	if len(files) == 0 {
		return "", nil
	}
	if age := s.now().Sub(quietSince(s.repo, files)); age < s.quiet {
		return "", nil // still being edited
	}
	msg, err := s.ship(branch, files, &st)
	s.save(st)
	return msg, err
}

// followMR handles the auto/ branch's MR. done means the tick is over.
func (s *autoship) followMR(branch string, st *autoshipState) (done bool, msg string, err error) {
	iid, state, pipeline := s.mr(branch)
	switch {
	case iid == "":
		return false, "", nil // pushed but no MR yet: ship makes one
	case state == "merged":
		if _, err := s.git("switch", "main"); err != nil {
			return true, "", fmt.Errorf("switch to main after !%s merged: %w", iid, err)
		}
		if _, err := s.git("pull", "--ff-only", s.remote, "main"); err != nil {
			return true, "", fmt.Errorf("pull main after !%s merged: %w", iid, err)
		}
		_, _ = s.git("branch", "-D", branch)
		st.Reported = ""
		if wait := autoshipDeployGap - s.now().Sub(st.LastDeploy); wait > 0 {
			st.PendingDeploy = iid
			s.say("Merged", fmt.Sprintf("!%s merged; it deploys in %s (one deploy per %s)", iid, wait.Round(time.Minute), autoshipDeployGap), false)
			return true, fmt.Sprintf("!%s merged; deploy in %s", iid, wait.Round(time.Second)), nil
		}
		return true, s.deploy(iid, st), nil
	case state == "closed":
		if key := branch + "@closed"; st.Reported != key {
			st.Reported = key
			s.say("Change not shipped", fmt.Sprintf("!%s was closed without merging. Switch to main to ship new changes.", iid), true)
		}
		return true, "", nil
	case pipeline == "failed":
		if key := branch + "@" + pipeline; st.Reported != key {
			st.Reported = key
			s.say("CI failed", fmt.Sprintf("!%s did not pass CI, so it was not merged. Fix it and save: the fix joins the same MR.", iid), true)
		}
	}
	return false, "", nil
}

// deploy starts the GitOps reconciler for merged MR iid. No sudo: polkit
// lets the operator start it. --no-block: the deploy reports itself
// (notify.sh), and the reconciler holds it back on a low battery.
func (s *autoship) deploy(iid string, st *autoshipState) string {
	st.PendingDeploy, st.LastDeploy = "", s.now()
	if _, err := s.run(30*time.Second, "systemctl", "start", "--no-block", "gitops-reconciler.service"); err != nil {
		s.say("Merged, not deploying", fmt.Sprintf("!%s merged, but the reconciler did not start: %v. It deploys on its next timer run.", iid, err), true)
		return fmt.Sprintf("!%s merged; reconciler did not start", iid)
	}
	s.say("Deploying", fmt.Sprintf("!%s merged; deploying it now", iid), false)
	return fmt.Sprintf("!%s merged; deploying", iid)
}

// suspicious lists why a staged change should wait for approval: many
// files deleted, a file mostly emptied, or a held path touched.
func (s *autoship) suspicious() []string {
	var why []string
	names, _ := s.git("diff", "--cached", "--name-status", "--no-renames")
	deleted := 0
	for _, l := range strings.Split(strings.TrimSpace(names), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		if f[0] == "D" {
			deleted++
		}
		for _, h := range heldPaths {
			if f[1] == h || (strings.HasSuffix(h, "/") && strings.HasPrefix(f[1], h)) {
				why = append(why, "changes "+f[1])
			}
		}
	}
	if deleted >= 5 {
		why = append(why, fmt.Sprintf("deletes %d files", deleted))
	}
	numstat, _ := s.git("diff", "--cached", "--numstat", "--no-renames")
	for _, l := range strings.Split(strings.TrimSpace(numstat), "\n") {
		var add, del int
		var path string
		if n, _ := fmt.Sscanf(l, "%d\t%d\t%s", &add, &del, &path); n != 3 || del < 20 {
			continue
		}
		old, err := s.git("show", "HEAD:"+path)
		if err != nil {
			continue
		}
		if lines := strings.Count(old, "\n"); lines > 0 && float64(del-add) > 0.6*float64(lines) {
			why = append(why, fmt.Sprintf("removes %d of %d lines from %s", del-add, lines, path))
		}
	}
	return why
}

// stagedKey stages everything and returns the change's hash (the same
// one ship computes), leaving it staged.
func (s *autoship) stagedKey() (string, error) {
	if _, err := s.git("add", "-A"); err != nil {
		return "", err
	}
	diff, _ := s.git("diff", "--cached")
	return hashString(diff), nil
}

// ship formats, checks, commits, pushes and opens or updates the MR.
func (s *autoship) ship(branch string, files []string, st *autoshipState) (string, error) {
	var existing []string
	for _, f := range files {
		if fileExists(filepath.Join(s.repo, f)) {
			existing = append(existing, f)
		}
	}
	if len(existing) > 0 {
		if out, err := s.run(5*time.Minute, "ivali-fmt", existing...); err != nil {
			return "", fmt.Errorf("format: %v: %s", err, tail(out, 5))
		}
	}
	if _, err := s.git("add", "-A"); err != nil {
		return "", err
	}
	diff, _ := s.git("diff", "--cached")
	if strings.TrimSpace(diff) == "" {
		return "", nil // formatting was the only difference
	}
	key := hashString(diff)
	unstage := func() { _, _ = s.git("reset", "-q") }

	if why := s.suspicious(); len(why) > 0 && st.Approved != key {
		unstage()
		if st.Held != key {
			st.Held = key
			s.say("Held for approval", "This change "+strings.Join(why, "; ")+". Ship it anyway with: ivali flow autoship approve", true)
		}
		return "held: " + strings.Join(why, "; "), nil
	}

	if out, err := s.run(2*time.Minute, "gitleaks", "git", "--pre-commit", "--staged", "--redact", "--no-banner", "."); err != nil {
		unstage()
		if st.Failed != key {
			st.Failed = key
			s.say("Not shipped: possible secret", "gitleaks found something that looks like a secret in the change:\n"+tail(out, 6), true)
		}
		return "refused: gitleaks", nil
	}
	if out, err := s.run(10*time.Minute, "nix", "eval", "--raw", ".#nixosConfigurations."+s.host+".config.system.build.toplevel.drvPath"); err != nil {
		unstage()
		if st.Failed != key {
			st.Failed = key
			s.say("Not shipped: configuration error", fmt.Sprintf("%s no longer evaluates:\n%s", s.host, tail(out, 8)), true)
		}
		return "refused: eval", nil
	}
	st.Failed, st.Held, st.Approved = "", "", ""

	subject := autoshipSubject(files, diff)
	if branch == "main" {
		_, _ = s.git("fetch", "-q", s.remote, "main")
		branch = autoshipPrefix + s.now().Format("20060102-1504") + "-" + cleanBranchName(strings.SplitN(subject, ": ", 2)[len(strings.SplitN(subject, ": ", 2))-1])
		if len(branch) > 80 {
			branch = strings.TrimRight(branch[:80], "-")
		}
		if _, err := s.git("switch", "-c", branch); err != nil {
			unstage()
			return "", fmt.Errorf("branch %s: %w", branch, err)
		}
	}
	stat, _ := s.git("diff", "--cached", "--stat")
	if err := s.commit(subject + "\n\nShipped by autoship (ivali flow autoship) once the change had been quiet for " + s.quiet.String() + ".\n\n" + strings.TrimSpace(stat)); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	if _, err := s.git("push", "-q", "-u", s.remote, branch); err != nil {
		return "", fmt.Errorf("push %s: %w", branch, err)
	}

	// The MR describes all it would merge: the branch against main.
	mrTitleText, desc := subject, ""
	if whole, err := s.git("diff", "--no-color", s.remote+"/main...HEAD"); err == nil && strings.TrimSpace(whole) != "" {
		changes := describeChanges(whole)
		var paths []string
		for _, c := range changes {
			paths = append(paths, c.Path)
		}
		mrTitleText = autoshipSubject(paths, whole)
		wholeStat, _ := s.git("diff", "--stat", s.remote+"/main...HEAD")
		desc = "**" + mrTitleText + "**\n\n" + changeMarkdown(changes) +
			"\nOpened by autoship (`ivali flow autoship`): it merges itself when CI passes, and the laptop deploys it right after.\n\n```\n" + strings.TrimSpace(wholeStat) + "\n```\n"
	} else {
		desc = "**" + subject + "**\n\n" + changeMarkdown(describeChanges(diff)) +
			"\nOpened by autoship (`ivali flow autoship`): it merges itself when CI passes, and the laptop deploys it right after.\n\n```\n" + strings.TrimSpace(stat) + "\n```\n"
	}
	iid, state, _ := s.mr(branch)
	if iid == "" || state != "opened" {
		var err error
		if iid, err = s.createMR(branch, mrTitle(mrTitleText), desc); err != nil {
			return "", fmt.Errorf("open the MR: %w", err)
		}
	} else if s.updateMR != nil {
		_ = s.updateMR(iid, mrTitle(mrTitleText), desc)
	}
	reboot := false
	if s.report != nil && s.note != nil {
		if md, rb, err := s.report(); err == nil {
			reboot = rb
			_ = s.note(iid, md)
		}
	}
	if err := s.autoMerge(iid); err != nil {
		s.say("Shipped, not set to merge", fmt.Sprintf("!%s is open but auto-merge was not set: %v", iid, err), true)
		return fmt.Sprintf("!%s: %s (auto-merge not set)", iid, subject), nil
	}
	also := ""
	if reboot {
		also = " (needs a reboot afterwards)"
	}
	s.say("Shipping", fmt.Sprintf("%s\n!%s merges when CI passes, then deploys%s", subject, iid, also), false)
	return fmt.Sprintf("!%s: %s", iid, subject), nil
}

var (
	pkgRef    = regexp.MustCompile(`pkgs\.([A-Za-z0-9_][A-Za-z0-9_.-]*)`)
	quotedPkg = regexp.MustCompile(`"([a-z0-9][a-z0-9-]*)"`)
)

// packageChanges is what a diff of packages/ adds and removes: pkgs.<name>
// references and quoted names (ivali.apps.homeManaged), per +/- line.
func packageChanges(diff string) (added, removed []string) {
	plus, minus := map[string]bool{}, map[string]bool{}
	file := ""
	for _, l := range strings.Split(diff, "\n") {
		if strings.HasPrefix(l, "+++ b/") {
			file = strings.TrimPrefix(l, "+++ b/")
			continue
		}
		if !strings.HasPrefix(file, "packages/") || len(l) == 0 || strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---") {
			continue
		}
		body := l[1:]
		if i := strings.Index(body, "#"); i >= 0 {
			body = body[:i] // comments name apps too
		}
		var names []string
		for _, m := range pkgRef.FindAllStringSubmatch(body, -1) {
			names = append(names, m[1])
		}
		if strings.Contains(body, "homeManaged") || (len(names) == 0 && strings.Contains(body, `"`)) {
			for _, m := range quotedPkg.FindAllStringSubmatch(body, -1) {
				names = append(names, m[1])
			}
		}
		for _, n := range names {
			switch l[0] {
			case '+':
				plus[n] = true
			case '-':
				minus[n] = true
			}
		}
	}
	for n := range plus {
		if !minus[n] {
			added = append(added, n)
		}
	}
	for n := range minus {
		if !plus[n] {
			removed = append(removed, n)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}

// autoshipSubject is a conventional commit subject for the change:
// "feat(packages): add obsidian, remove zoom-us", "security: update
// security/hardening.nix", …
func autoshipSubject(files []string, diff string) string {
	kind := "chore"
	allDocs := true
	for _, f := range files {
		if !strings.HasSuffix(f, ".md") && !strings.HasPrefix(f, "docs/") {
			allDocs = false
		}
	}
	for _, f := range files {
		switch {
		case strings.HasPrefix(f, "security/") || strings.Contains(f, "firewall") || strings.Contains(f, "hardening") || strings.HasPrefix(f, "secrets/"):
			kind = "security"
		case kind == "chore" && strings.HasPrefix(f, "packages/"):
			kind = "feat(packages)"
		case kind == "chore" && strings.HasPrefix(f, "hosts/"):
			kind = "feat(hosts)"
		}
	}
	if allDocs {
		kind = "docs"
	}

	if added, removed := packageChanges(diff); len(added)+len(removed) > 0 {
		var parts []string
		if len(added) > 0 {
			parts = append(parts, "add "+strings.Join(added, ", "))
		}
		if len(removed) > 0 {
			parts = append(parts, "remove "+strings.Join(removed, ", "))
		}
		return kind + ": " + strings.Join(parts, "; ")
	}
	if changes := describeChanges(diff); len(changes) > 0 {
		return kind + ": " + changeTitle(changes)
	}
	names := append([]string(nil), files...)
	sort.Strings(names)
	what := strings.Join(names, ", ")
	if len(names) > 3 {
		what = fmt.Sprintf("%s and %d more", strings.Join(names[:3], ", "), len(names)-3)
	}
	return kind + ": update " + what
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func hashString(s string) string {
	// FNV-1a: only to tell one refused change from the next.
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return fmt.Sprintf("%016x", h)
}

// newAutoship wires the shipper to the real git, glab, toasts and ntfy.
func newAutoship(repo string) *autoship {
	stateDir := filepath.Join(envOr("XDG_STATE_HOME", filepath.Join(os.Getenv("HOME"), ".local/state")), "ivali", "autoship")
	f := &flowCtx{repoDir: repo}
	runIn := func(timeout time.Duration, name string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- fixed tools; arguments built here
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	remote := "origin"
	if out, err := gitRun(repo, "git", "remote"); err == nil && strings.Contains("\n"+out+"\n", "\ngitlab\n") {
		remote = "gitlab"
	}
	return &autoship{
		repo:     repo,
		remote:   remote,
		host:     detectDefaultHost(repo),
		stateDir: stateDir,
		quiet:    autoshipQuiet,
		now:      time.Now,
		git:      func(args ...string) (string, error) { return runIn(2*time.Minute, "git", args...) },
		run:      runIn,
		commit: func(msg string) error {
			out, err := gitCommit(repo, msg)
			if err != nil {
				return fmt.Errorf("%v: %s", err, out)
			}
			return nil
		},
		mr: func(branch string) (string, string, string) {
			out, err := gitRun(repo, "glab", "mr", "list", "--source-branch", branch, "--all", "--output", "json")
			if err != nil {
				return "", "", ""
			}
			var mrs []struct {
				IID   int    `json:"iid"`
				State string `json:"state"`
			}
			if json.Unmarshal([]byte(out), &mrs) != nil || len(mrs) == 0 {
				return "", "", ""
			}
			iid := fmt.Sprint(mrs[0].IID)
			status, _, _ := flowMRPipelineStatus(f, iid)
			return iid, mrs[0].State, status
		},
		createMR: func(branch, title, description string) (string, error) {
			out, err := gitRun(repo, "glab", "mr", "create", "--source-branch", branch, "--target-branch", "main",
				"--title", title, "--description", description, "--remove-source-branch", "--yes")
			if err != nil {
				return "", errors.New(tail(out, 3))
			}
			if iid := flowMRIID(repo, branch); iid != "" {
				return iid, nil
			}
			return "", errors.New("the MR was created but could not be found")
		},
		updateMR: func(iid, title, description string) error {
			_, err := gitRun(repo, "glab", "api", "-X", "PUT", "projects/:id/merge_requests/"+iid, "-f", "title="+title, "-f", "description="+description)
			return err
		},
		autoMerge: func(iid string) error { return flowAutoMerge(f, iid, 3*time.Minute) },
		report: func() (string, bool, error) {
			im, err := computeImpact(repo, detectDefaultHost(repo))
			return im.markdown(), im.reboot(), err
		},
		note: func(iid, body string) error {
			_, err := gitRun(repo, "glab", "api", "-X", "POST", "projects/:id/merge_requests/"+iid+"/notes", "-f", "body="+body)
			return err
		},
		say: func(title, body string, bad bool) {
			kind := map[bool]string{true: "error", false: "info"}[bad]
			_, _ = runIn(10*time.Second, "caelestia", "shell", "toaster", kind, "Autoship · "+title, strings.ReplaceAll(body, "\n", " "), "rocket_launch")
			if bad {
				pushPhone("prague · "+title, body, 4)
			}
		},
	}
}

// pushPhone sends a push through the tailnet ntfy, as notify.sh does.
// Best effort: without ntfy configured it does nothing.
func pushPhone(title, body string, priority int) {
	conf := map[string]string{}
	b, err := os.ReadFile("/etc/ivali/ntfy")
	if err != nil {
		return
	}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			conf[k] = v
		}
	}
	token, err := os.ReadFile("/run/secrets/ntfy_publish_token")
	if err != nil || conf["url"] == "" || conf["topic"] == "" {
		return
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimSuffix(conf["url"], "/")+"/"+conf["topic"], bytes.NewBufferString(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Title", title)
	req.Header.Set("Priority", fmt.Sprint(priority))
	req.Header.Set("Tags", "rocket")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req) // #nosec G704 -- URL from Nix-declared /etc/ivali/ntfy
	if err == nil {
		_ = resp.Body.Close()
	}
}

func flowAutoship(a *app.App) *cobra.Command {
	repoOf := func() string {
		if a.Repo != nil && a.Repo.Root != "" {
			return a.Repo.Root
		}
		return envOr("IVALI_REPO", filepath.Join(os.Getenv("HOME"), "prague-infrastructure"))
	}
	cmd := &cobra.Command{
		Use:   "autoship [run|on|off|status|approve]",
		Short: "Ship saved changes automatically: MR → CI → auto-merge → deploy",
		Long: `Autoship ships what you save in the checkout, with nothing to run.

Once changed files have been untouched for 2 minutes it formats them,
checks them (gitleaks finds no secret; the host still evaluates), commits
them to an auto/ branch with a message like "feat(packages): add obsidian",
pushes, and opens an MR that merges itself when CI passes. When GitLab has
merged it, autoship switches back to main and starts the deploy. More saves
while the MR is open join it.

It acts only on main and its own auto/ branches: on any other branch
(feature/…, bugfix/…) it leaves your work alone.

  ivali flow autoship status   what it would do now
  ivali flow autoship approve  ship a held change (deletions, secrets, CI, guardrails)
  ivali flow autoship off      pause (until on)
  ivali flow autoship on
  ivali flow autoship run      the loop (the autoship user service runs it)`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"run", "on", "off", "status", "approve"},
		RunE: func(_ *cobra.Command, args []string) error {
			s := newAutoship(repoOf())
			what := "status"
			if len(args) == 1 {
				what = args[0]
			}
			switch what {
			case "off":
				if err := os.MkdirAll(s.stateDir, 0o700); err != nil {
					return err
				}
				if err := os.WriteFile(s.offPath(), nil, 0o600); err != nil {
					return err
				}
				fmt.Println("autoship paused: saved changes stay local until `ivali flow autoship on`")
			case "approve":
				key, err := s.stagedKey()
				_, _ = s.git("reset", "-q")
				if err != nil {
					return err
				}
				st := s.load()
				if st.Held != key {
					fmt.Println("nothing held matches the current change; autoship ships it by itself if nothing is suspicious")
					return nil
				}
				st.Approved = key
				s.save(st)
				fmt.Println("approved: the held change ships on autoship's next check")
			case "on":
				if err := os.Remove(s.offPath()); err != nil && !os.IsNotExist(err) {
					return err
				}
				fmt.Println("autoship on: saved changes on main ship once they are quiet for", s.quiet)
			case "status":
				branch, _ := s.git("rev-parse", "--abbrev-ref", "HEAD")
				branch = strings.TrimSpace(branch)
				porcelain, _ := s.git("status", "--porcelain=v1", "-z", "--untracked-files=all")
				files := changedFiles(porcelain)
				state := "on"
				switch {
				case s.paused():
					state = "paused (ivali flow autoship on)"
				case branch != "main" && !strings.HasPrefix(branch, autoshipPrefix):
					state = "idle: on " + branch + ", a working branch it leaves alone"
				}
				fmt.Printf("autoship  %s\nbranch    %s\nchanges   %d file(s)\n", state, branch, len(files))
				if len(files) > 0 {
					left := s.quiet - s.now().Sub(quietSince(s.repo, files))
					if left > 0 {
						fmt.Printf("ships in  %s (once nothing changes)\n", left.Round(time.Second))
					}
					fmt.Println("as       ", autoshipSubject(files, ""))
				}
			case "run":
				fmt.Printf("autoship: watching %s (quiet %s)\n", s.repo, s.quiet)
				for {
					if msg, err := s.tick(); err != nil {
						fmt.Fprintln(os.Stderr, "autoship:", err)
					} else if msg != "" {
						fmt.Println("autoship:", msg)
					}
					time.Sleep(autoshipInterval)
				}
			default:
				return fmt.Errorf("autoship: run, on, off or status")
			}
			return nil
		},
	}
	return cmd
}
