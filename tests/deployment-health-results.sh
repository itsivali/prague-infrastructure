#!/run/current-system/sw/bin/bash
# deployment-health-results.sh — unit test for write_results in
# scripts/deployment-health.sh (issue #141)
#
# deployment-health.service (root, UMask=0077) owns /var/lib/
# deployment-health. Its results must be readable by the operator's tools
# (ivali status, the Telegram bot): last-results.json and history/ are
# written 0644/0755 whatever the umask. They hold check names, states and
# messages, no secrets. A caller that cannot write the directory (the GitOps
# reconciler's post-deploy gate runs the same script as ivali) skips without
# noise instead of printing "Permission denied".
#
# Usage: bash deployment-health-results.sh <path-to-deployment-health.sh>
set -euo pipefail

health="${1:?usage: deployment-health-results.sh <deployment-health.sh>}"
fail=0
tmp="$(mktemp -d)"
trap 'chmod -R u+w "$tmp" 2>/dev/null; rm -rf "$tmp"' EXIT

check() { # check <desc> <expected> <actual>
  if [[ "$2" == "$3" ]]; then
    echo "ok   - $1"
  else
    echo "FAIL - $1 (expected '$2', got '$3')"
    fail=1
  fi
}

# write <results dir>: one passing run under the unit's umask; stderr to $tmp/err
write() {
  env DEPLOYMENT_HEALTH_RESULTS_DIR="$1" HOST_NAME=prague STRICT_HEALTH=false \
    bash -c 'umask 077; source "$1"
      CHECK_RESULTS=("{\"name\":\"systemd\",\"status\":\"pass\",\"message\":\"running\"}")
      PASS=1 WARN=0 FAIL=0 TOTAL=1 START_TIME=$SECONDS
      write_results' _ "$health" 2> "$tmp/err"
}

mode() { stat -c '%a' "$1" 2>/dev/null || echo missing; }

dir="$tmp/dh"
mkdir -p "$dir"
write "$dir"
check "last-results.json is readable by everyone" 644 "$(mode "$dir/last-results.json")"
check "history/ is listable by everyone" 755 "$(mode "$dir/history")"
hist="$(find "$dir/history" -name 'result-*.json' 2>/dev/null | head -1 || true)"
check "the history entry is readable by everyone" 644 "$(mode "${hist:-none}")"
check "the results are the run's JSON" 1 "$(grep -c '"passed": 1' "$dir/last-results.json" || true)"
check "a writable run prints nothing on stderr" "" "$(cat "$tmp/err")"

# The reconciler's gate: the directory exists but is not writable.
ro="$tmp/ro"
mkdir -p "$ro"
chmod 555 "$ro"
write "$ro"
check "an unwritable directory is skipped quietly" "" "$(cat "$tmp/err")"
check "nothing is written there" missing "$(mode "$ro/last-results.json")"

exit "$fail"
