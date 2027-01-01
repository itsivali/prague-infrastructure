#!/run/current-system/sw/bin/bash
# rollback-unprivileged.sh — end-to-end test of scripts/rollback.sh as the
# GitOps reconciler runs it (issue #152)
#
# A failed post-deploy health gate must always end in a rollback, with no
# manual step. The reconciler runs rollback.sh as ivali: it could not open
# its lock in /run (root only), so it died before rolling back (prague,
# 2026-12-28). Its cooldown could also skip the rollback and leave the
# failed generation running. Now:
#   - the lock and the cooldown record live in the activation directory,
#     shared by the reconciler (ivali) and rollback-on-failure (root); a lock
#     file the other user created (read-only to us) still locks;
#   - a rollback to the exact system that ran before the failed deploy
#     (ROLLBACK_TARGET, the reconciler's) always runs: it cannot loop;
#   - the cooldown still stops an implicit rollback (rollback-on-failure)
#     right after another one.
# The root gitops-activate service is played by a fake activator that
# answers request.json with result.json, as scripts/gitops-activate.sh does.
#
# Usage: bash rollback-unprivileged.sh <path-to-scripts-dir>
set -euo pipefail

scripts="${1:?usage: rollback-unprivileged.sh <scripts-dir>}"
fail=0
tmp="$(mktemp -d)"
activator=""
trap '[[ -n "$activator" ]] && kill "$activator" 2>/dev/null; rm -rf "$tmp"' EXIT

expect() { # expect <desc> <want> <got>
  if [[ "$3" == "$2" ]]; then echo "ok   - $1"; else
    echo "FAIL - $1 (want '$2', got '$3')"
    fail=1
  fi
}

# Generations 49 (good) and 50 (the failed deploy, running).
profiles="$tmp/profiles"
mkdir -p "$profiles"
for n in 49 50; do
  mkdir -p "$tmp/store/sys-$n/bin"
  ln -s "$tmp/store/sys-$n" "$profiles/system-$n-link"
done
ln -s system-50-link "$profiles/system"

# The worktree's notify.sh records alerts; its health check passes.
work="$tmp/worktree"
mkdir -p "$work/scripts"
printf '#!%s\nprintf "%%s\\n---\\n" "$1" >> %q\n' "$BASH" "$tmp/alerts" >"$work/scripts/notify.sh"
printf '#!%s\nexit 0\n' "$BASH" >"$work/scripts/deployment-health.sh"
chmod +x "$work/scripts/"*.sh

act="$tmp/activate"
mkdir -p "$act"

# The fake gitops-activate: answer each request with "ok" and log it.
(
  while :; do
    if [[ -f "$act/request.json" ]]; then
      req="$(cat "$act/request.json")"
      rm -f "$act/request.json"
      printf '%s\n' "$req" >>"$tmp/requests"
      jq -c '{commit, mode, status: "ok"}' <<<"$req" >"$act/result.json"
    fi
    sleep 0.2
  done
) &
activator=$!

commit="306b71679e97dbe0d87a9ec6f92e7d9401bc5e75"

rollback() { # rollback [env...]: one unprivileged rollback.sh run
  rm -f "$tmp/requests" "$tmp/alerts"
  env ROLLBACK_UID=1000 GITOPS_WORKTREE="$work" GITOPS_ACTIVATE_DIR="$act" GITOPS_ACTIVATE_TIMEOUT=20 \
    ROLLBACK_PROFILES="$profiles" ROLLBACK_RUNNING="$tmp/store/sys-50" ROLLBACK_SETTLE_SECONDS=0 \
    HOST_NAME=prague ROLLBACK_COMMIT="$commit" "$@" \
    bash "$scripts/rollback.sh" >"$tmp/out" 2>&1 && echo 0 || echo $?
}

requested() { jq -r '"\(.toplevel) \(.mode)"' "$tmp/requests" 2>/dev/null || true; }

# 1. The reconciler's rollback, as ivali.
code="$(rollback ROLLBACK_TARGET="$tmp/store/sys-49")"
expect "the reconciler's rollback succeeds" 0 "$code"
expect "it asks gitops-activate to roll back to the previous system" "$tmp/store/sys-49 rollback" "$(requested)"
expect "it says the rollback succeeded" yes "$(grep -q 'Rollback successful' "$tmp/alerts" 2>/dev/null && echo yes || echo no)"
expect "it never asks for manual recovery" no "$(grep -qi 'manual' "$tmp/alerts" "$tmp/out" 2>/dev/null && echo yes || echo no)"
expect "the cooldown is recorded where both callers can write" yes "$([[ -s "$act/last-remediation" ]] && echo yes || echo no)"

# 2. A second failed deploy within the cooldown is still rolled back.
code="$(rollback ROLLBACK_TARGET="$tmp/store/sys-49")"
expect "an explicit rollback within the cooldown still runs" "0 $tmp/store/sys-49 rollback" "$code $(requested)"

# 3. A lock file the other user created (read-only to us) still locks.
chmod 0444 "$act/rollback.lock"
code="$(rollback ROLLBACK_TARGET="$tmp/store/sys-49")"
expect "a read-only lock file from the other caller still works" "0 $tmp/store/sys-49 rollback" "$code $(requested)"

# 4. The cooldown still stops an implicit rollback right after another one.
code="$(rollback)"
expect "an implicit rollback within the cooldown is skipped" "0 " "$code $(requested)"
expect "the skip says why" yes "$(grep -q 'cooldown' "$tmp/out" && echo yes || echo no)"

# 5. Outside the cooldown an implicit rollback picks the generation below.
echo 0 >"$act/last-remediation"
code="$(rollback)"
expect "an implicit rollback outside the cooldown runs" "0 $tmp/store/sys-49 rollback" "$code $(requested)"

exit "$fail"
