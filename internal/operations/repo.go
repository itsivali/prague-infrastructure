package operations

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The repository from the phone (issue #170): its state (branch, ahead and
// behind its upstream, changed files, recent commits, last fetch), fetch,
// a fast-forward pull, and the flake's checks. Reading is git in the API
// process (read-only, --no-optional-locks); fetch, pull and checks write
// (the working tree, the Nix eval cache, SSH keys the API cannot read), so
// they run in the user session.

const (
	FetchTimeout = 5 * time.Minute
	PullTimeout  = 5 * time.Minute
	CheckTimeout = 2 * time.Hour
)

// RepoStatus is GET /api/v1/repo.
type RepoStatus struct {
	Path      string       `json:"path"`
	Branch    string       `json:"branch"`
	Upstream  string       `json:"upstream,omitempty"`
	Ahead     int          `json:"ahead"`
	Behind    int          `json:"behind"`
	Head      string       `json:"head"`
	Changes   []FileChange `json:"changes"` // at most 50
	Changed   int          `json:"changed"` // all of them
	Commits   []Commit     `json:"commits"`
	FetchedAt *time.Time   `json:"fetched_at,omitempty"`
}

// FileChange is one `git status` entry: XY as porcelain v1 prints it.
type FileChange struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

// Commit is one of the recent commits on HEAD.
type Commit struct {
	SHA     string    `json:"sha"`
	Subject string    `json:"subject"`
	Author  string    `json:"author"`
	Date    time.Time `json:"date"`
}

// ErrDirty means the working tree has changes a pull would not keep safe.
var ErrDirty = errors.New("the working tree has uncommitted changes; commit or stash them at the laptop first")

var checkName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)

type repo struct {
	dir     string
	session sessionRunner
	git     func(ctx context.Context, args ...string) ([]byte, error)
}

// NewRepo returns the controller for the checkout at dir.
func NewRepo(dir string) *repo {
	return &repo{
		dir:     dir,
		session: NewSession(),
		git: func(ctx context.Context, args ...string) ([]byte, error) {
			// #nosec G204 -- git with fixed arguments and the configured repository.
			cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-C", dir}, args...)...)
			return cmd.Output()
		},
	}
}

func (r *repo) Status(ctx context.Context) (*RepoStatus, error) {
	st := &RepoStatus{Path: r.dir, Changes: []FileChange{}, Commits: []Commit{}}
	out, err := r.git(ctx, "status", "--porcelain=v2", "--branch", "-z")
	if err != nil {
		return nil, err
	}
	parseStatusZ(string(out), st)
	if out, err := r.git(ctx, "log", "-n", "10", "--format=%H%x1f%s%x1f%an%x1f%cI%x1e"); err == nil {
		st.Commits = parseLog(string(out))
	}
	if fi, err := os.Stat(filepath.Join(r.dir, ".git", "FETCH_HEAD")); err == nil {
		t := fi.ModTime().UTC()
		st.FetchedAt = &t
	}
	return st, nil
}

// parseStatusZ reads `git status --porcelain=v2 --branch -z`.
func parseStatusZ(s string, st *RepoStatus) {
	recs := strings.Split(s, "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		switch {
		case strings.HasPrefix(rec, "# branch.oid "):
			st.Head = strings.TrimPrefix(rec, "# branch.oid ")
		case strings.HasPrefix(rec, "# branch.head "):
			st.Branch = strings.TrimPrefix(rec, "# branch.head ")
		case strings.HasPrefix(rec, "# branch.upstream "):
			st.Upstream = strings.TrimPrefix(rec, "# branch.upstream ")
		case strings.HasPrefix(rec, "# branch.ab "):
			f := strings.Fields(strings.TrimPrefix(rec, "# branch.ab "))
			if len(f) == 2 {
				st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[0], "+"))
				st.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[1], "-"))
			}
		case strings.HasPrefix(rec, "1 "), strings.HasPrefix(rec, "u "):
			f := strings.SplitN(rec, " ", map[bool]int{true: 9, false: 11}[rec[0] == '1'])
			st.add(f[1], f[len(f)-1])
		case strings.HasPrefix(rec, "2 "):
			f := strings.SplitN(rec, " ", 10)
			st.add(f[1], f[len(f)-1])
			i++ // the rename's original path follows
		case strings.HasPrefix(rec, "? "):
			st.add("??", strings.TrimPrefix(rec, "? "))
		}
	}
}

func (st *RepoStatus) add(xy, path string) {
	st.Changed++
	if len(st.Changes) < 50 {
		st.Changes = append(st.Changes, FileChange{Status: xy, Path: path})
	}
}

func parseLog(s string) []Commit {
	out := []Commit{}
	for _, rec := range strings.Split(s, "\x1e") {
		f := strings.Split(strings.TrimSpace(rec), "\x1f")
		if len(f) != 4 {
			continue
		}
		t, _ := time.Parse(time.RFC3339, f[3])
		out = append(out, Commit{SHA: f[0], Subject: f[1], Author: f[2], Date: t})
	}
	return out
}

// Fetch fetches every remote.
func (r *repo) Fetch(ctx context.Context, line func(string)) (*CommandResult, error) {
	return r.session.Stream(ctx, "fetch", FetchTimeout, r.dir, line, "git", "-C", r.dir, "fetch", "--all", "--prune", "--progress")
}

// Pull fast-forwards the current branch to its upstream; refused with
// tracked changes (untracked files are left alone and git refuses to
// overwrite them).
func (r *repo) Pull(ctx context.Context, line func(string)) (*CommandResult, error) {
	out, err := r.git(ctx, "status", "--porcelain=v1", "--untracked-files=no")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(out)) != "" {
		return nil, ErrDirty
	}
	return r.session.Stream(ctx, "pull", PullTimeout, r.dir, line, "git", "-C", r.dir, "pull", "--ff-only", "--progress")
}

// Checks lists the flake's checks for this system.
func (r *repo) Checks(ctx context.Context) ([]string, error) {
	out, err := r.session.Run(ctx, 2*time.Minute, "nix", "eval", "--json", r.dir+"#checks.x86_64-linux", "--apply", "builtins.attrNames")
	if err != nil {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal(out, &names); err != nil {
		return nil, err
	}
	return names, nil
}

// RunCheck builds one check, or with name "" runs the whole flake check.
func (r *repo) RunCheck(ctx context.Context, name string, line func(string)) (*CommandResult, error) {
	if name == "" {
		return r.session.Stream(ctx, "check", CheckTimeout, r.dir, line, "nix", "flake", "check", "-L", "--keep-going", r.dir)
	}
	if !checkName.MatchString(name) {
		return nil, invalid("check name must be lowercase letters, digits, dots, dashes or underscores")
	}
	names, err := r.Checks(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(names, name) {
		return nil, invalid("no check %q", name)
	}
	return r.session.Stream(ctx, "check", CheckTimeout, r.dir, line, "nix", "build", "-L", "--no-link", r.dir+"#checks.x86_64-linux."+name)
}
