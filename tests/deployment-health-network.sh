#!/run/current-system/sw/bin/bash
# deployment-health-network.sh — unit test for check_network in
# scripts/deployment-health.sh (issue #153)
#
# Right after a switch the network can drop a packet or two: one lost ping
# failed the strict post-deploy gate and started a rollback (prague,
# 2026-12-28 15:05 UTC; the observer passed six seconds later). The ping and
# DNS checks now try NETWORK_ATTEMPTS times (default 3) before failing; a
# network that stays down still fails.
#
# Usage: bash deployment-health-network.sh <path-to-deployment-health.sh>
set -euo pipefail

health="${1:?usage: deployment-health-network.sh <deployment-health.sh>}"
fail=0
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

check() { # check <desc> <expected> <actual>
  if [[ "$2" == "$3" ]]; then echo "ok   - $1"; else
    echo "FAIL - $1 (expected '$2', got '$3')"
    fail=1
  fi
}

# Fake ping and dig: fail the first $<NAME>_FAILS calls, then answer.
mkdir -p "$tmp/bin"
for tool in ping dig; do
  cat >"$tmp/bin/$tool" <<FAKE
#!${BASH}
n=\$(( \$(cat "$tmp/$tool.calls" 2>/dev/null || echo 0) + 1 ))
echo "\$n" > "$tmp/$tool.calls"
var="${tool^^}_FAILS"
(( n > \${!var:-0} )) || exit 1
if [[ "$tool" == ping ]]; then echo "64 bytes from 1.1.1.1: icmp_seq=1 ttl=58 time=8.1 ms"; else echo 172.65.251.78; fi
FAKE
  chmod +x "$tmp/bin/$tool"
done

# net <PING_FAILS> <DIG_FAILS>: one strict check_network; prints ping/dns states
net() {
  rm -f "$tmp/ping.calls" "$tmp/dig.calls"
  env PATH="$tmp/bin:$PATH" PING_FAILS="$1" DIG_FAILS="$2" STRICT_HEALTH=true HOST_NAME=prague NETWORK_RETRY_DELAY=0 \
    bash -c 'source "$1"; check_network; printf "%s\n" "${CHECK_RESULTS[@]}"' _ "$health" >"$tmp/out"
  local p d
  p="$(sed -n 's/.*"name":"ping","status":"\([a-z]*\)".*/\1/p' "$tmp/out")"
  d="$(sed -n 's/.*"name":"dns","status":"\([a-z]*\)".*/\1/p' "$tmp/out")"
  echo "$p $d"
}

check "a healthy network passes at once" "pass pass" "$(net 0 0)"
check "one ping per check when it answers" 1 "$(cat "$tmp/ping.calls")"
check "one dropped ping does not fail the gate" "pass pass" "$(net 1 0)"
check "two dropped pings do not fail the gate" "pass pass" "$(net 2 0)"
check "one failed DNS lookup does not fail the gate" "pass pass" "$(net 0 1)"
check "a network that stays down fails" "fail pass" "$(net 99 0)"
check "it gives up after three tries" 3 "$(cat "$tmp/ping.calls")"
check "DNS that stays down fails" "pass fail" "$(net 0 99)"

exit "$fail"
