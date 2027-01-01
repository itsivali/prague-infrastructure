#!/run/current-system/sw/bin/bash
# gitops-switch-failed.sh — a failed switch rolls back (new-repo issue #2)
#
# On 2026-12-29 switch-to-configuration exited 4 (a unit failed to start)
# after it had switched the running system to the new generation; the
# reconciler recorded "switch activation failed" and exited, leaving the
# failed generation running. A failure must always end in a rollback:
#   - the running system changed → rollback.sh to the exact previous system;
#   - it did not change (the switch never started) → nothing to undo, no
#     rollback, but still a failure.
#
# Usage: bash gitops-switch-failed.sh <path-to-gitops-reconcile.sh>
set -euo pipefail

lib="${1:?usage: gitops-switch-failed.sh <gitops-reconcile.sh>}"
export HOST_NAME="gitops-switch-failed"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# shellcheck source=/dev/null
source "$lib"

fail=0
expect() { # expect <desc> <want> <got>
  if [[ "$3" == "$2" ]]; then echo "ok   - $1"; else
    echo "FAIL - $1 (want '$2', got '$3')"
    fail=1
  fi
}

# Stand-ins for the side effects.
notify() { printf '%s\n' "$*" >>"$tmp/notes"; }
notify_desktop() { :; }
write_deploy_state() { printf '%s %s\n' "$1" "${3:-}" >>"$tmp/state"; }
printf '#!%s\nprintf "%%s %%s\\n" "$ROLLBACK_TARGET" "$ROLLBACK_COMMIT" >> %q\n' "$BASH" "$tmp/rolled" >"$tmp/rollback.sh"
chmod +x "$tmp/rollback.sh"
export GITOPS_ROLLBACK_SCRIPT="$tmp/rollback.sh"

prev=/nix/store/aaa-nixos-system-prague
new=/nix/store/bbb-nixos-system-prague
commit=306b71679e97dbe0d87a9ec6f92e7d9401bc5e75

# 1. The switch changed the running system, then failed: roll back.
rm -f "$tmp/rolled" "$tmp/state" "$tmp/notes"
gitops_switch_failed "$prev" "$new" "$commit"
expect "a partly applied switch rolls back to the previous system" "$prev $commit" "$(cat "$tmp/rolled" 2>/dev/null)"
expect "the deploy is recorded as failed" "failed switch activation failed" "$(head -1 "$tmp/state")"
expect "the alert says it rolled back" yes "$(grep -qi 'rolling back' "$tmp/notes" && echo yes || echo no)"

# 2. The switch never changed the running system: nothing to undo.
rm -f "$tmp/rolled" "$tmp/state" "$tmp/notes"
gitops_switch_failed "$prev" "$prev" "$commit"
expect "an unchanged system is not rolled back" "" "$(cat "$tmp/rolled" 2>/dev/null)"
expect "it is still a failure" "failed switch activation failed" "$(head -1 "$tmp/state")"

# 3. A rollback that fails says so.
printf '#!%s\nexit 1\n' "$BASH" >"$tmp/rollback.sh"
rm -f "$tmp/notes"
gitops_switch_failed "$prev" "$new" "$commit" || true
expect "a failed rollback is reported" yes "$(grep -qi 'rollback failed' "$tmp/notes" && echo yes || echo no)"

exit "$fail"
