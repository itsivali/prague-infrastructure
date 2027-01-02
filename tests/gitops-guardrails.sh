#!/run/current-system/sw/bin/bash
# gitops-guardrails.sh — the deploy guardrails (scripts/lib/gitops-guardrails.sh)
#
# Usage: bash gitops-guardrails.sh <path-to-scripts/lib/gitops-guardrails.sh>
set -euo pipefail

lib="${1:?usage: gitops-guardrails.sh <gitops-guardrails.sh>}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export HOST="test"
notify_desktop() { :; }
# shellcheck source=/dev/null
source "$lib"

fail=0
expect() { # expect <desc> <want> <got>
  if [[ "$3" == "$2" ]]; then echo "ok   - $1"; else
    echo "FAIL - $1 (want '$2', got '$3')"
    fail=1
  fi
}

# Risky files.
export GITOPS_RISKY_PATHS="ssh/* security/* system/users.nix hosts/*/profile.nix"
got="$(gitops_risky_files $'packages/gui/media.nix\nssh/daemon.nix\nsecurity/lib/x.nix\nsystem/users.nix\nhosts/prague/profile.nix\nREADME.md' | tr '\n' ' ')"
expect "risky files match (nested too), others do not" "ssh/daemon.nix security/lib/x.nix system/users.nix hosts/prague/profile.nix " "$got"
expect "a package change is not risky" "" "$(gitops_risky_files 'packages/gui/media.nix')"
expect "no risky paths configured: nothing is risky" "" "$(GITOPS_RISKY_PATHS="" gitops_risky_files 'ssh/daemon.nix')"

# Battery.
ps="$tmp/ps"
mkdir -p "$ps/BAT0" "$ps/ADP0"
echo Battery >"$ps/BAT0/type"
echo Mains >"$ps/ADP0/type"
export GITOPS_POWER_SUPPLY_DIR="$ps" GITOPS_MIN_BATTERY=30
battery() {
  echo "$1" >"$ps/BAT0/capacity"
  echo "$2" >"$ps/ADP0/online"
  if gitops_battery_low; then echo low; else echo ok; fi
}
expect "22%, unplugged: low" low "$(battery 22 0)"
expect "22%, plugged in: fine" ok "$(battery 22 1)"
expect "80%, unplugged: fine" ok "$(battery 80 0)"
expect "percent is read" 80 "$(gitops_battery_percent)"
GITOPS_POWER_SUPPLY_DIR="$tmp/none" expect "no battery: never low" ok "$(if gitops_battery_low; then echo low; else echo ok; fi)"

# Keep window.
export DEPLOY_STATE_DIR="$tmp/state" LOCK_FILE="$tmp/lock" GITOPS_KEEP_POLL=0.1 NOTIFY_NTFY_FILE="$tmp/no-ntfy"
mkdir -p "$DEPLOY_STATE_DIR"
(
  for _ in $(seq 1 50); do
    [[ -f "$DEPLOY_STATE_DIR/pending-keep.json" ]] && break
    sleep 0.1
  done
  expect "pending-keep names the commit" abc123 "$(jq -r .commit "$DEPLOY_STATE_DIR/pending-keep.json")"
  expect "pending-keep lists the risky files" ssh/daemon.nix "$(jq -r '.files[0]' "$DEPLOY_STATE_DIR/pending-keep.json")"
  [[ "$(jq -r .token_sha256 "$DEPLOY_STATE_DIR/pending-keep.json")" =~ ^[0-9a-f]{64}$ ]] || {
    echo "FAIL - token is stored hashed"
    exit 1
  }
  echo abc123 >"$DEPLOY_STATE_DIR/keep"
) &
if GITOPS_KEEP_WINDOW=10 gitops_keep_window abc123 "ssh/daemon.nix"; then kept=yes; else kept=no; fi
wait $! || fail=1
expect "kept in time" yes "$kept"
expect "pending cleared after keeping" no "$([[ -f "$DEPLOY_STATE_DIR/pending-keep.json" ]] && echo yes || echo no)"

echo other >"$DEPLOY_STATE_DIR/keep"
if GITOPS_KEEP_WINDOW=1 gitops_keep_window def456 "ssh/daemon.nix"; then kept=yes; else kept=no; fi
expect "a keep for another commit does not count; time runs out" no "$kept"
expect "pending cleared after the window" no "$([[ -f "$DEPLOY_STATE_DIR/pending-keep.json" ]] && echo yes || echo no)"
expect "the rollback is recorded for the app" "def456 rolled_back" "$(jq -r '.commit + " " + .outcome' "$DEPLOY_STATE_DIR/last-keep.json")"

exit "$fail"
