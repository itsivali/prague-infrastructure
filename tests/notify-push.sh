#!/run/current-system/sw/bin/bash
# notify-push.sh — unit test for the ntfy push channel in scripts/notify.sh
# (issue #144)
#
# Every alert notify.sh emails also goes to the operator's phone through the
# self-hosted ntfy on prague (services/ntfy). Settings come from
# /etc/ivali/ntfy (url=, topic=; declared in Nix) and the publish token from
# SOPS. The token is sent in a 0600 header file, never on curl's argv. The
# priority follows the alert's severity. Push is best-effort: not
# configured, no token or a failing curl never stops the email.
#
# Usage: bash notify-push.sh <path-to-notify.sh>
set -euo pipefail

notify="${1:?usage: notify-push.sh <notify.sh>}"
fail=0
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

check() { # check <desc> <expected> <actual>
  if [[ "$2" == "$3" ]]; then
    echo "ok   - $1"
  else
    echo "FAIL - $1 (expected '$2', got '$3')"
    fail=1
  fi
}

# A fake curl records its argv and the header files it was given (-H @file).
mkdir -p "$tmp/bin"
cat > "$tmp/bin/curl" <<EOF
#!${BASH}
printf '%s\n' "\$*" >> "$tmp/curl.argv"
prev=""
for a in "\$@"; do
  if [[ "\$prev" == "-H" && "\$a" == @* ]]; then cat "\${a#@}" >> "$tmp/curl.headers"; fi
  prev="\$a"
done
[[ -z "\${CURL_FAIL:-}" ]] || exit 7
EOF
printf '#!/bin/sh\ncat > "%s/mail"\n' "$tmp" > "$tmp/bin/sendmail"
printf '#!/bin/sh\necho prague\n' > "$tmp/bin/hostname"
chmod +x "$tmp/bin"/*

printf 'url=http://127.0.0.1:2586\ntopic=prague\n' > "$tmp/ntfy"
token="tk_$(printf 'q%.0s' $(seq 29))"
printf '%s\n' "$token" > "$tmp/token"
printf 'itsivali@outlook.com\n' > "$tmp/notify-to"

send() { # send <message> [env...]: one notify.sh run
  local msg="$1"
  shift
  rm -f "$tmp/curl.argv" "$tmp/curl.headers" "$tmp/mail"
  env PATH="$tmp/bin:$PATH" XDG_RUNTIME_DIR="$(mktemp -d -p "$tmp")" NOTIFY_TO_FILE="$tmp/notify-to" \
    NOTIFY_NTFY_FILE="$tmp/ntfy" NOTIFY_NTFY_TOKEN_FILE="$tmp/token" NOTIFY_FASTFETCH=/nonexistent "$@" \
    bash "$notify" "$msg" > "$tmp/out.log" 2>&1 || echo "exit $?" >> "$tmp/out.log"
}

header() { sed -n "s/^$1: //p" "$tmp/curl.headers" 2>/dev/null | head -1; }

send "❌ Build failed on prague (50d2f9df) $RANDOM"
check "a configured channel publishes once" 1 "$(wc -l < "$tmp/curl.argv" 2>/dev/null || echo 0)"
check "to the declared topic" yes "$(grep -q 'http://127.0.0.1:2586/prague' "$tmp/curl.argv" 2>/dev/null && echo yes || echo no)"
check "the token is sent as a bearer header" "Bearer $token" "$(header Authorization)"
check "the token is never on curl's argv" no "$(grep -q "$token" "$tmp/curl.argv" 2>/dev/null && echo yes || echo no)"
check "the token is never printed" no "$(grep -q "$token" "$tmp/out.log" && echo yes || echo no)"
check "a failure is urgent" 5 "$(header Priority)"
check "the title names the host" "prague · CRITICAL" "$(header Title)"
check "the email is still sent" yes "$([[ -s "$tmp/mail" ]] && echo yes || echo no)"

send "✅ prague updated successfully $RANDOM"
check "a success is default priority" 3 "$(header Priority)"
# New-repo #12: a deploy is titled "deployed", not "RECOVERED".
send "✅ prague gen 72 → 73 · main 6679e16 — LocalSend: always running (!11) $RANDOM"
check "a deploy is titled deployed" "prague · deployed" "$(header Title)"
send "✅ prague updated successfully $RANDOM"
check "the older deploy wording is titled deployed too" "prague · deployed" "$(header Title)"
send "✅ Service restored on prague $RANDOM"
check "a real recovery is still titled RECOVERED" "prague · RECOVERED" "$(header Title)"
send "⚠️ GitOps skipped: dirty tree on prague $RANDOM"
check "a warning is high priority" 4 "$(header Priority)"

send "❌ not configured $RANDOM" NOTIFY_NTFY_FILE="$tmp/missing"
check "not configured: no push" 0 "$(wc -l < "$tmp/curl.argv" 2>/dev/null || echo 0)"
check "not configured: the email is still sent" yes "$([[ -s "$tmp/mail" ]] && echo yes || echo no)"

send "❌ no token $RANDOM" NOTIFY_NTFY_TOKEN_FILE="$tmp/missing"
check "no token: no push" 0 "$(wc -l < "$tmp/curl.argv" 2>/dev/null || echo 0)"
check "no token: said on stderr" yes "$(grep -q 'ntfy token' "$tmp/out.log" && echo yes || echo no)"

send "❌ curl fails $RANDOM" CURL_FAIL=1
check "a failing push does not fail notify" no "$(grep -q '^exit' "$tmp/out.log" && echo yes || echo no)"
check "a failing push still sends the email" yes "$([[ -s "$tmp/mail" ]] && echo yes || echo no)"

# Narrow unit PATHs without curl (deployment-health, the reconciler): the
# system's curl is used, as sendmail is (#108).
mkdir -p "$tmp/nobin" "$tmp/sys"
cp "$tmp/bin/hostname" "$tmp/nobin/"
cp "$tmp/bin/curl" "$tmp/sys/curl"
cp "$tmp/bin/sendmail" "$tmp/sys/sendmail"
narrow="$tmp/nobin:$(dirname "$(readlink -f "$(command -v date)")"):$(dirname "$(readlink -f "$(command -v sed)")")"
rm -f "$tmp/curl.argv" "$tmp/curl.headers"
env PATH="$narrow" XDG_RUNTIME_DIR="$(mktemp -d -p "$tmp")" NOTIFY_TO_FILE="$tmp/notify-to" \
  NOTIFY_NTFY_FILE="$tmp/ntfy" NOTIFY_NTFY_TOKEN_FILE="$tmp/token" NOTIFY_FASTFETCH=/nonexistent \
  NOTIFY_SYSTEM_SENDMAIL="$tmp/sys/sendmail" NOTIFY_SYSTEM_CURL="$tmp/sys/curl" \
  "$BASH" "$notify" "❌ narrow $RANDOM" > "$tmp/narrow.log" 2>&1 || true
check "curl off PATH: the system curl publishes" 1 "$(wc -l < "$tmp/curl.argv" 2>/dev/null || echo 0)"

exit "$fail"
