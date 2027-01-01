package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/app"
)

// impact is what a change does to the installed system: packages added,
// removed and upgraded (the system's and the user's), and whether the
// kernel or systemd change, which needs a reboot to take full effect. It
// compares the running system with the checkout's configuration by
// evaluation only, so it needs no build.
type impact struct {
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Upgraded []string `json:"upgraded"`          // "name 1.0 → 1.1"
	Kernel   string   `json:"kernel,omitempty"`  // "7.2.10 → 7.2.11"
	Systemd  string   `json:"systemd,omitempty"` // "258.2 → 258.3"
}

func (i impact) reboot() bool { return i.Kernel != "" || i.Systemd != "" }

func (i impact) empty() bool {
	return len(i.Added)+len(i.Removed)+len(i.Upgraded) == 0 && !i.reboot()
}

// markdown is the report for an MR note.
func (i impact) markdown() string {
	if i.empty() {
		return "**What this changes on prague:** no installed package changes; settings only."
	}
	var b strings.Builder
	b.WriteString("**What this changes on prague**\n\n")
	list := func(title string, xs []string) {
		if len(xs) == 0 {
			return
		}
		fmt.Fprintf(&b, "- %s (%d): %s\n", title, len(xs), strings.Join(xs, ", "))
	}
	list("Added", i.Added)
	list("Removed", i.Removed)
	list("Upgraded", i.Upgraded)
	if i.Kernel != "" {
		fmt.Fprintf(&b, "- Kernel: %s\n", i.Kernel)
	}
	if i.Systemd != "" {
		fmt.Fprintf(&b, "- systemd: %s\n", i.Systemd)
	}
	if i.reboot() {
		b.WriteString("\n⚠️ **Reboot needed** for the kernel/systemd change to take full effect.\n")
	}
	return b.String()
}

// versionStart is where a Nix name's version begins: the first "-"
// followed by a digit (builtins.parseDrvName).
var versionStart = regexp.MustCompile(`-[0-9]`)

// outputSuffix is a store path's output name after the version.
var outputSuffix = regexp.MustCompile(`-(bin|man|dev|lib|out|doc|info|debug)$`)

// pythonPrefix is how a Python package's store name differs from the
// application's name ("python3.14-black" / "black").
var pythonPrefix = regexp.MustCompile(`^python3\.[0-9]+-`)

// variantSuffix is an output or variant after a version ("9.2.1001-xxd",
// "4.3.2-nc").
var variantSuffix = regexp.MustCompile(`-[a-z]+$`)

// splitName splits "firefox-128.0.3" into "firefox", "128.0.3".
func splitName(n string) (string, string) {
	n = pythonPrefix.ReplaceAllString(outputSuffix.ReplaceAllString(n, ""), "")
	if loc := versionStart.FindStringIndex(n); loc != nil {
		return n[:loc[0]], variantSuffix.ReplaceAllString(n[loc[0]+1:], "")
	}
	return n, ""
}

// storeName is a store path's name without its hash.
func storeName(p string) string {
	b := filepath.Base(p)
	if i := strings.IndexByte(b, '-'); i == 32 {
		return b[i+1:]
	}
	return b
}

// internalName is Home Manager's own plumbing in a package list, not an
// app anyone installed.
var internalName = regexp.MustCompile(`^(home-manager-path|hm-session-vars\.sh|home-configuration-reference-manpage|dummy-.*|getconf-glibc|user-environment)$`)

// diffPackages compares two lists of Nix names (name-version). A name
// installed in several versions (fuse 2 and 3) counts as upgraded only
// when it has one version on each side.
func diffPackages(before, after []string) (added, removed, upgraded []string) {
	index := func(names []string) map[string]map[string]bool {
		m := map[string]map[string]bool{}
		for _, n := range names {
			if n == "" {
				continue
			}
			name, ver := splitName(n)
			if m[name] == nil {
				m[name] = map[string]bool{}
			}
			m[name][ver] = true
		}
		return m
	}
	one := func(vs map[string]bool) string {
		for v := range vs {
			return v
		}
		return ""
	}
	b, a := index(before), index(after)
	for _, m := range []map[string]map[string]bool{b, a} {
		for name := range m {
			if internalName.MatchString(name) {
				delete(m, name)
			}
		}
	}
	for name, vers := range a {
		old, ok := b[name]
		switch {
		case !ok:
			added = append(added, name)
		case len(old) == 1 && len(vers) == 1 && one(old) != one(vers) && one(old) != "" && one(vers) != "":
			upgraded = append(upgraded, fmt.Sprintf("%s %s → %s", name, one(old), one(vers)))
		}
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			removed = append(removed, name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(upgraded)
	return
}

// computeImpact compares the running system with host's configuration in
// repo.
func computeImpact(repo, host string) (impact, error) {
	var im impact
	cmd := exec.Command("nix", "eval", "--json", ".#nixosConfigurations."+host+".config", "--apply", // #nosec G204 -- fixed nix invocation
		`c: { sys = map (p: p.name or "") c.environment.systemPackages;
		      home = builtins.concatMap (u: map (p: p.name or "") u.home.packages) (builtins.attrValues (c.home-manager.users or { }));
		      kernel = c.boot.kernelPackages.kernel.version;
		      systemd = c.systemd.package.version; }`)
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		return im, fmt.Errorf("evaluate %s: %w", host, err)
	}
	var next struct {
		Sys, Home       []string
		Kernel, Systemd string
	}
	if err := json.Unmarshal(out, &next); err != nil {
		return im, err
	}

	refs := func(link string) []string {
		p, err := filepath.EvalSymlinks(link)
		if err != nil {
			return nil
		}
		out, err := exec.Command("nix-store", "-q", "--references", p).Output() // #nosec G204 G702 -- a store path the running system links to
		if err != nil {
			return nil
		}
		var names []string
		for _, l := range strings.Fields(string(out)) {
			n := storeName(l)
			// A profile is a buildEnv of buildEnvs: look inside the inner
			// package sets, not at their names.
			if n == "home-manager-path" || n == "user-environment" || strings.HasSuffix(n, "-packages") {
				if inner, err := exec.Command("nix-store", "-q", "--references", l).Output(); err == nil { // #nosec G204 G702 -- a store path the running system links to
					for _, m := range strings.Fields(string(inner)) {
						names = append(names, storeName(m))
					}
					continue
				}
			}
			names = append(names, n)
		}
		return names
	}
	before := refs("/run/current-system/sw")
	if u := os.Getenv("USER"); u != "" {
		before = append(before, refs("/etc/profiles/per-user/"+u)...)
	}
	if len(before) == 0 {
		return im, fmt.Errorf("cannot read the running system's packages")
	}
	im.Added, im.Removed, im.Upgraded = diffPackages(before, append(next.Sys, next.Home...))

	version := func(link string) string {
		p, err := filepath.EvalSymlinks(link)
		if err != nil {
			return ""
		}
		for _, part := range strings.Split(p, "/") {
			if len(part) > 33 && part[32] == '-' {
				_, v := splitName(part[33:])
				return v
			}
		}
		return ""
	}
	if k := version("/run/current-system/kernel"); k != "" && next.Kernel != "" && !strings.HasPrefix(k, next.Kernel) {
		im.Kernel = k + " → " + next.Kernel
	}
	if sd := version("/run/current-system/systemd"); sd != "" && next.Systemd != "" && sd != next.Systemd {
		im.Systemd = sd + " → " + next.Systemd
	}
	return im, nil
}

func flowImpact(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "impact",
		Short: "What the checkout's configuration changes on the running system",
		Long: `Compare the running system with the checkout's configuration:
packages added, removed and upgraded (system and user), and whether the
kernel or systemd change (a reboot is needed). Evaluation only, no build.
Autoship posts this report on every MR it opens.`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			repo := "."
			if a.Repo != nil && a.Repo.Root != "" {
				repo = a.Repo.Root
			}
			im, err := computeImpact(repo, detectDefaultHost(repo))
			if err != nil {
				return err
			}
			if a.JSONOutput {
				b, _ := json.MarshalIndent(im, "", "  ")
				fmt.Println(string(b))
				return nil
			}
			fmt.Println(im.markdown())
			return nil
		},
	}
}
