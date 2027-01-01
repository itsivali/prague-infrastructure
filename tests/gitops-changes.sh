#!/run/current-system/sw/bin/bash
# gitops-changes.sh — deploy alerts name the merge request (new-repo #9)
#
# The success alert quoted merge-commit subjects ("Merge branch
# 'bugfix/bw-tui-…' into 'main'"), which read as if a branch had been
# deployed. GitOps deploys main only; the alert now lists each change by its
# merge request title and number (from GitLab's merge commit body, "See merge
# request …!N"), direct commits by their subject, and puts the newest change
# in the first line, the one a phone notification shows.
#
# Usage: bash gitops-changes.sh <path-to-gitops-reconcile.sh>
set -euo pipefail

lib="${1:?usage: gitops-changes.sh <gitops-reconcile.sh>}"
export HOST_NAME="gitops-changes"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# shellcheck source=/dev/null
source "$lib"

fail=0
expect() { # expect <desc> <want> <got>
  if [[ "$3" == "$2" ]]; then echo "ok   - $1"; else
    printf 'FAIL - %s\n  want: %s\n  got:  %s\n' "$1" "$2" "$3"
    fail=1
  fi
}

repo="$tmp/repo"
git init -q -b main "$repo"
g() { git -C "$repo" -c user.name=T -c user.email=t@t "$@"; }
g commit -q --allow-empty -m "initial"
old="$(g rev-parse HEAD)"

# A GitLab merge of MR !6, a direct commit, then a merge of MR !7.
g checkout -q -b bugfix/bw-tui-thing
g commit -q --allow-empty -m "fix: bw-tui: the change itself (#6)"
g checkout -q main
g merge -q --no-ff bugfix/bw-tui-thing -m "Merge branch 'bugfix/bw-tui-thing' into 'main'

bw-tui: explain a stale vault after a password change (#6)

See merge request willisivali/prague-infrastructure!6"
g commit -q --allow-empty -m "docs: a direct commit on main"
g checkout -q -b bugfix/ntfy
g commit -q --allow-empty -m "fix: ntfy: any topic (#7)"
g checkout -q main
g merge -q --no-ff bugfix/ntfy -m "Merge branch 'bugfix/ntfy' into 'main'

ntfy: any topic for ivali (#7)

See merge request willisivali/prague-infrastructure!7"
new="$(g rev-parse HEAD)"

got="$(cd "$repo" && gitops_changes "$old" "$new")"
want="• ntfy: any topic for ivali (#7) (!7)
• docs: a direct commit on main
• bw-tui: explain a stale vault after a password change (#6) (!6)"
expect "changes are listed by MR title and number, newest first" "$want" "$got"
expect "no merge-commit branch names" no "$(grep -q "Merge branch" <<<"$got" && echo yes || echo no)"
expect "the branch commits inside an MR are not listed separately" no "$(grep -q "the change itself" <<<"$got" && echo yes || echo no)"

head="$(gitops_success_headline prague 69 70 "$(cd "$repo" && git rev-parse --short "$new")" "$got")"
expect "the first line names the newest change" \
  "✅ prague gen 69 → 70 · main $(cd "$repo" && git rev-parse --short "$new") — ntfy: any topic for ivali (#7) (!7)" "$head"

one="$(gitops_success_headline prague 69 70 abc1234 "")"
expect "without changes the first line still says what deployed" "✅ prague gen 69 → 70 · main abc1234" "$one"

exit "$fail"
