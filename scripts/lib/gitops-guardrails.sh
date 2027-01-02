#!/run/current-system/sw/bin/bash
# gitops-guardrails.sh — deploy guardrails, sourced by gitops-reconcile.sh
#
# - Risky changes: files matching GITOPS_RISKY_PATHS (SSH, the firewall,
#   users, sudo, Tailscale, boot, networking…). A risky deploy boots the
#   access canary before it switches, and after it switches it waits for
#   the operator to keep it (the phone's Keep button, the app, `ivali keep`)
#   within GITOPS_KEEP_WINDOW seconds, else it rolls back: a change that
#   locked the operator out undoes itself.
# - Battery: no deploy on battery below GITOPS_MIN_BATTERY percent; the
#   timer tries again once the laptop is plugged in.

# gitops_risky_files <changed-files> — the changed files (one per line) that
# match a GITOPS_RISKY_PATHS glob (space-separated; * matches across /).
gitops_risky_files() {
  local files="$1" f p
  local -a pats=()
  read -r -a pats <<<"${GITOPS_RISKY_PATHS:-}"
  [[ ${#pats[@]} -eq 0 ]] && return 0
  while IFS= read -r f; do
    [[ -z "$f" ]] && continue
    for p in "${pats[@]}"; do
      # shellcheck disable=SC2053 # a glob match, on purpose
      if [[ "$f" == $p ]]; then
        printf '%s\n' "$f"
        break
      fi
    done
  done <<<"$files"
}

# gitops_battery_low — 0 (true) when no charger is connected and the
# battery is below GITOPS_MIN_BATTERY percent. A machine without a battery
# is never low.
gitops_battery_low() {
  local min="${GITOPS_MIN_BATTERY:-30}" dir="${GITOPS_POWER_SUPPLY_DIR:-/sys/class/power_supply}"
  local s type capacity=""
  for s in "$dir"/*; do
    [[ -r "$s/type" ]] || continue
    type="$(<"$s/type")"
    case "$type" in
      Mains | USB | USB_C | USB_PD)
        [[ "$(cat "$s/online" 2>/dev/null)" == "1" ]] && return 1
        ;;
      Battery)
        [[ -z "$capacity" && -r "$s/capacity" ]] && capacity="$(<"$s/capacity")"
        ;;
    esac
  done
  [[ -n "$capacity" && "$capacity" -lt "$min" ]]
}

# gitops_battery_percent — the first battery's charge, or "".
gitops_battery_percent() {
  local dir="${GITOPS_POWER_SUPPLY_DIR:-/sys/class/power_supply}" s
  for s in "$dir"/*; do
    if [[ "$(cat "$s/type" 2>/dev/null)" == "Battery" && -r "$s/capacity" ]]; then
      cat "$s/capacity"
      return
    fi
  done
}

# gitops_keep_push <commit> <token> <minutes> <files> — the phone push with a
# Keep button (an ntfy http action to the control plane's token endpoint).
gitops_keep_push() {
  local commit="$1" token="$2" minutes="$3" files="$4"
  local conf="${NOTIFY_NTFY_FILE:-/etc/ivali/ntfy}" tokfile="${NOTIFY_NTFY_TOKEN_FILE:-/run/secrets/ntfy_publish_token}"
  local url topic app="${GITOPS_APP_URL:-}"
  [[ -r "$conf" && -r "$tokfile" ]] || return 0
  url="$(sed -n 's/^url=//p' "$conf" | head -n1)"
  topic="$(sed -n 's/^topic=//p' "$conf" | head -n1)"
  [[ -n "$url" && -n "$topic" ]] || return 0
  local headers
  headers="$(umask 077 && mktemp)" || return 0
  {
    printf 'Authorization: Bearer %s\n' "$(head -n1 "$tokfile")"
    printf 'Title: %s · Keep this deploy?\n' "$HOST"
    printf 'Priority: 5\n'
    printf 'Tags: warning,lock\n'
    if [[ -n "$app" ]]; then
      printf 'Actions: http, Keep, %sapi/v1/deployments/keep-token?token=%s, method=POST, clear=true; view, Open app, %s#keep\n' "$app" "$token" "$app"
      printf 'Click: %s#keep\n' "$app"
    fi
  } >"$headers"
  curl -sS --max-time 10 -H "@${headers}" \
    --data-binary "${commit:0:7} changed access settings and is now live. Keep it within ${minutes} min, or prague rolls back to the previous system by itself.
$(sed 's/^/• /' <<<"$files")" \
    "${url%/}/${topic}" >/dev/null 2>&1 || true
  rm -f "$headers"
}

# gitops_keep_window <commit> <risky-files> — ask the operator to keep a
# risky deploy. 0 when they do within GITOPS_KEEP_WINDOW seconds (the API or
# `ivali keep` writes the commit to <state>/keep), 1 when the time runs out.
gitops_keep_window() {
  local commit="$1" files="$2" window="${GITOPS_KEEP_WINDOW:-600}" poll="${GITOPS_KEEP_POLL:-5}"
  local dir="${DEPLOY_STATE_DIR:-/var/lib/deployment}" token deadline
  token="$(head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n')"
  deadline=$(($(date +%s) + window))
  rm -f "$dir/keep"
  jq -n --arg c "$commit" --arg t "$(printf '%s' "$token" | sha256sum | cut -d' ' -f1)" \
    --argjson d "$deadline" --arg f "$files" \
    '{commit: $c, token_sha256: $t, deadline: $d, files: ($f | split("\n") | map(select(. != "")))}' \
    >"$dir/pending-keep.json.tmp" && mv "$dir/pending-keep.json.tmp" "$dir/pending-keep.json"

  gitops_keep_push "$commit" "$token" "$((window / 60))" "$files"
  notify_desktop "Keep this deploy?" "Access settings changed. Run 'ivali keep' (or tap Keep on the phone) within $((window / 60)) min, or prague rolls back." critical dialog-warning

  while (($(date +%s) < deadline)); do
    if [[ -f "$dir/keep" && "$(head -n1 "$dir/keep")" == "$commit" ]]; then
      rm -f "$dir/pending-keep.json" "$dir/keep"
      return 0
    fi
    # Still working: keep the deploy lock from looking stale to the timer.
    touch "${LOCK_FILE:-/run/deploy.lock}" 2>/dev/null || true
    sleep "$poll"
  done
  rm -f "$dir/pending-keep.json"
  # The app shows how it ended (internal/api/v1_keep.go).
  jq -n --arg c "$commit" --arg at "$(date -Iseconds)" \
    '{commit: $c, outcome: "rolled_back", at: $at, by: "nobody kept it in time"}' \
    >"$dir/last-keep.json" 2>/dev/null || true
  return 1
}

# gitops_access_verified — 0 when prague is still reachable the ways the
# operator reaches it: Tailscale is up, sshd answers on the tailnet address,
# and the control plane answers on its tailnet URL. Prints what failed.
# GITOPS_KEEP_MODE=verify (the default) keeps a risky deploy by itself when
# this passes, and asks (gitops_keep_window) only when it does not.
gitops_access_verified() {
  local ok=0 state ip ssh_port="${GITOPS_SSH_PORT:-22}" app="${GITOPS_APP_URL:-}"
  state="$(tailscale status --json 2>/dev/null | jq -r '.BackendState // empty')"
  ip="$(tailscale status --json 2>/dev/null | jq -r '.Self.TailscaleIPs[0] // empty')"
  if [[ "$state" != "Running" || -z "$ip" ]]; then
    echo "Tailscale is not running (state ${state:-unknown})"
    ok=1
  fi
  if ! systemctl is-active -q sshd.service; then
    echo "sshd is not active"
    ok=1
  elif [[ -n "$ip" ]] && ! timeout 5 bash -c "exec 3<>/dev/tcp/${ip}/${ssh_port}; head -c 4 <&3" 2>/dev/null | grep -q '^SSH-'; then
    echo "sshd does not answer on ${ip}:${ssh_port}"
    ok=1
  fi
  if [[ -n "$app" ]] && [[ "$(curl -s -m 10 -o /dev/null -w '%{http_code}' "${app}api/v1/health")" != "200" ]]; then
    echo "the control plane does not answer on ${app}"
    ok=1
  fi
  return "$ok"
}
