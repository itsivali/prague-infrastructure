package commands

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// What a change does, file by file, for autoship's MR title and
// description: the settings it changes (old → new), adds and removes, the
// packages it adds and removes, or the lines it adds and removes.

type fileChange struct {
	Path    string
	Status  string // modified, added, deleted
	Changes []string
	Added   int
	Removed int
}

var (
	// key = value; (Nix) and key: value (YAML), comment-free.
	nixAssign  = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_'"-]*(?:\.[A-Za-z0-9_'"-]+)*)\s*=\s*(.+?);?$`)
	yamlAssign = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.-]*):\s+(.+)$`)
)

func shortValue(v string) string {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), ";"))
	if r := []rune(v); len(r) > 40 {
		return string(r[:39]) + "…"
	}
	return v
}

// describeChanges reads a unified diff (git diff --cached) file by file.
func describeChanges(diff string) []fileChange {
	var out []fileChange
	var cur *fileChange
	var minus, plus map[string]string
	var plusOrder, minusOrder []string
	var body []string // this file's +/- lines, for packageChanges

	flush := func() {
		if cur == nil {
			return
		}
		if added, removed := packageChanges(strings.Join(append([]string{"+++ b/" + cur.Path}, body...), "\n")); len(added)+len(removed) > 0 {
			if len(added) > 0 {
				cur.Changes = append(cur.Changes, "adds "+strings.Join(added, ", "))
			}
			if len(removed) > 0 {
				cur.Changes = append(cur.Changes, "removes "+strings.Join(removed, ", "))
			}
		} else {
			for _, k := range plusOrder {
				switch old, ok := minus[k]; {
				case !ok:
					cur.Changes = append(cur.Changes, k+" = "+plus[k])
				case old != plus[k]:
					cur.Changes = append(cur.Changes, k+": "+old+" → "+plus[k])
				}
			}
			for _, k := range minusOrder {
				if _, ok := plus[k]; !ok {
					cur.Changes = append(cur.Changes, "removed "+k)
				}
			}
		}
		out = append(out, *cur)
		cur = nil
	}

	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			flush()
			parts := strings.Fields(l)
			cur = &fileChange{Path: strings.TrimPrefix(parts[len(parts)-1], "b/"), Status: "modified"}
			minus, plus = map[string]string{}, map[string]string{}
			plusOrder, minusOrder, body = nil, nil, nil
		case cur == nil:
		case strings.HasPrefix(l, "new file mode"):
			cur.Status = "added"
		case strings.HasPrefix(l, "deleted file mode"):
			cur.Status = "deleted"
		case strings.HasPrefix(l, "+++ ") || strings.HasPrefix(l, "--- ") || strings.HasPrefix(l, "@@"):
		case strings.HasPrefix(l, "+") || strings.HasPrefix(l, "-"):
			body = append(body, l)
			text := strings.TrimSpace(l[1:])
			if i := strings.Index(text, " #"); i >= 0 {
				text = strings.TrimSpace(text[:i])
			}
			if text == "" || strings.HasPrefix(text, "#") || strings.HasPrefix(text, "//") {
				continue
			}
			if l[0] == '+' {
				cur.Added++
			} else {
				cur.Removed++
			}
			m := nixAssign.FindStringSubmatch(text)
			if m == nil && (strings.HasSuffix(cur.Path, ".yaml") || strings.HasSuffix(cur.Path, ".yml")) {
				m = yamlAssign.FindStringSubmatch(text)
			}
			if m == nil || strings.HasSuffix(m[2], "{") || strings.HasSuffix(m[2], "[") {
				continue // not a one-line setting
			}
			if l[0] == '+' {
				if _, ok := plus[m[1]]; !ok {
					plusOrder = append(plusOrder, m[1])
				}
				plus[m[1]] = shortValue(m[2])
			} else {
				if _, ok := minus[m[1]]; !ok {
					minusOrder = append(minusOrder, m[1])
				}
				minus[m[1]] = shortValue(m[2])
			}
		}
	}
	flush()
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// summary is one file's change in a few words.
func (c fileChange) summary(max int) string {
	switch {
	case c.Status == "added" && len(c.Changes) == 0:
		return fmt.Sprintf("new file (%d lines)", c.Added)
	case c.Status == "deleted":
		return "deleted"
	case len(c.Changes) == 0:
		return fmt.Sprintf("+%d −%d lines", c.Added, c.Removed)
	}
	shown := c.Changes
	if len(shown) > max {
		return strings.Join(shown[:max], ", ") + fmt.Sprintf(" and %d more", len(shown)-max)
	}
	return strings.Join(shown, ", ")
}

// changeTitle is what a change does, for the title after "kind: ".
func changeTitle(changes []fileChange) string {
	switch len(changes) {
	case 0:
		return "update"
	case 1:
		return filepath.Base(changes[0].Path) + " — " + changes[0].summary(2)
	}
	var names []string
	for _, c := range changes {
		names = append(names, filepath.Base(c.Path))
	}
	if len(names) > 3 {
		names = append(names[:3], fmt.Sprintf("%d more", len(changes)-3))
	}
	return strings.Join(names, ", ") + " — " + changes[0].summary(1)
}

// changeMarkdown is the MR description's "What changed".
func changeMarkdown(changes []fileChange) string {
	var b strings.Builder
	b.WriteString("## What changed\n\n")
	for _, c := range changes {
		fmt.Fprintf(&b, "- **`%s`** (%s)", c.Path, c.Status)
		if len(c.Changes) == 0 {
			fmt.Fprintf(&b, ": %s\n", c.summary(0))
			continue
		}
		b.WriteString("\n")
		for i, ch := range c.Changes {
			if i == 12 {
				fmt.Fprintf(&b, "  - … and %d more\n", len(c.Changes)-12)
				break
			}
			fmt.Fprintf(&b, "  - `%s`\n", ch)
		}
	}
	return b.String()
}
