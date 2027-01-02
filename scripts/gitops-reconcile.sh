#!/run/current-system/sw/bin/bash
# gitops-reconcile.sh — pull → build → switch → health → rollback on failure
#
# Run by systemd gitops-reconciler.service every 15 minutes.
# Uses a lock file so concurrent timer fires cannot race.
# Includes stale lock detection, retry with backoff, step timing, and
# optional integration with the ivali CLI doctor.

set -Eeuo pipefail

###########################################################################
# Config
###########################################################################

# Production GitOps checkout — NOT the developer's home directory.
# This is the single source of truth for the local git worktree.
# CI and recovery are read-only consumers through documented interfaces.
REPO_DIR="/var/lib/gitops"
SCRIPTS_DIR="${REPO_DIR}/scripts"
NOTIFY="${SCRIPTS_DIR}/notify.sh"
HEALTH="${SCRIPTS_DIR}/deployment-health.sh"
IVALI="$(command -v ivali 2>/dev/null || echo "${REPO_DIR}/result/bin/ivali")"

HOST="${HOST_NAME:-$(hostname)}"
BRANCH="${GITOPS_BRANCH:-main}"
GIT_REMOTE="${GITOPS_REPO:-git@gitlab.com:willisivali/prague-infrastructure.git}"
LOCK_FILE="/run/deploy.lock"
LOCK_MAX_AGE=1800 # 30 min — if lock is older, assume crash and remove

# Retry config (overridable via env)
MAX_RETRIES="${GITOPS_MAX_RETRIES:-3}"
RETRY_DELAY="${GITOPS_RETRY_DELAY:-5}" # initial delay in seconds
USE_IVALI="${GITOPS_USE_IVALI_DOCTOR:-true}"

###########################################################################
# Helpers
###########################################################################

log() { echo "[$(date -Iseconds)] $*"; }
GLOBAL_START="$SECONDS"
step_start=""
step_name=""

step() {
  step_name="$1"
  step_start="$SECONDS"
  log "▶ $*"
}

step_ok() {
  local elapsed=$((SECONDS - step_start))
  log "✓ ${step_name} (${elapsed}s)"
}

step_fail() {
  local elapsed=$((SECONDS - step_start))
  log "✗ ${step_name} (${elapsed}s)"
}

notify() {
  if [[ -x "$NOTIFY" ]]; then
    "$NOTIFY" "$1" || true
  fi
}

# Desktop notification (GNOME banner) — the reconciler runs as the
# desktop user, so it can surface deploy events on the live session.
notify_desktop() {
  local title="${1:-GitOps}"
  local body="${2:-}"
  local urgency="${3:-normal}"
  local icon="${4:-system-update}"
  if command -v notify-send >/dev/null 2>&1; then
    DBUS_SESSION_BUS_ADDRESS="${DBUS_SESSION_BUS_ADDRESS:-unix:path=/run/user/$(id -u)/bus}" \
      notify-send -u "${urgency}" -i "${icon}" "${title}" "${body}" || true
  fi
}

# Retry a command with exponential backoff
retry() {
  local attempt=1
  local delay="$RETRY_DELAY"
  local cmd_desc="$1"
  shift

  while true; do
    if "$@" 2>&1; then
      return 0
    fi
    if [[ "$attempt" -ge "$MAX_RETRIES" ]]; then
      log "Retry exhausted for: ${cmd_desc} (${attempt}/${MAX_RETRIES})"
      return 1
    fi
    log "Retry ${attempt}/${MAX_RETRIES} for: ${cmd_desc} — waiting ${delay}s..."
    sleep "$delay"
    attempt=$((attempt + 1))
    delay=$((delay * 2)) # exponential backoff
  done
}

# Write structured deployment state to /var/lib/deployment/last-deploy.json
# so the Go ivali CLI (ivali status, ivali deploy status) can read it.
# This bridges the shell script deployment path to the Go state model.
# Arguments: state commit_sha [error_message]
write_deploy_state() {
  local state="$1"
  local commit_sha="${2:-}"
  local error_msg="${3:-}"
  local deploy_id
  deploy_id="$(date +%Y%m%d-%H%M%S)-${HOST}"
  local gen
  gen="$(readlink /nix/var/nix/profiles/system 2>/dev/null | sed -E 's/.*system-([0-9]+)-link.*/\1/' || echo 0)"
  local duration=$((SECONDS - GLOBAL_START))

  local state_dir="${DEPLOY_STATE_DIR:-/var/lib/deployment}"
  mkdir -p "$state_dir/history" 2>/dev/null || return 0

  # Build JSON with jq if available, else use printf
  if command -v jq >/dev/null 2>&1; then
    jq -n \
      --arg id "$deploy_id" \
      --arg sha "$commit_sha" \
      --arg state "$state" \
      --arg error "$error_msg" \
      --arg gen "$gen" \
      --arg actor "gitops-reconciler" \
      --arg source "gitops" \
      --arg ts "$(date -Iseconds)" \
      --arg branch "$BRANCH" \
      --argjson duration "$duration" \
      '{
        id: $id,
        commit_sha: $sha,
        state: $state,
        error: $error,
        generation: ($gen | tonumber),
        actor: $actor,
        source: $source,
        timestamp: $ts,
        branch: $branch,
        duration: ($duration | tostring) + "s"
      }' >"$state_dir/last-deploy.json" 2>/dev/null || true
    cp "$state_dir/last-deploy.json" "$state_dir/history/${deploy_id}.json" 2>/dev/null || true
    # Keep only last 50 history entries
    ls -t "$state_dir"/history/*.json 2>/dev/null | tail -n +51 | xargs rm -f 2>/dev/null || true
  fi
}

# Print the commit SHA of the last *successful* deployment, or nothing.
# Publish the GitOps branch head this run fetched, so the API can report
# drift without touching a repository (finding 13, issue #135):
# <state_dir>/desired.json = {branch, commit_sha, fetched_at}, written
# atomically and world-readable (it holds no secrets).
# Args: <state_dir> <branch> <sha>
gitops_write_desired() {
  local dir="$1" branch="$2" sha="$3" tmp
  mkdir -p "$dir" 2>/dev/null || return 0
  tmp="$(mktemp "$dir/.desired.XXXXXX")" || return 0
  if jq -n --arg branch "$branch" --arg sha "$sha" --arg ts "$(date -Iseconds)" \
    '{branch: $branch, commit_sha: $sha, fetched_at: $ts}' >"$tmp"; then
    chmod 0644 "$tmp"
    mv -f "$tmp" "$dir/desired.json"
  else
    rm -f "$tmp"
  fi
}

# Reads the structured state written by write_deploy_state() above. A
# "staged" deploy (installed with `nixos-rebuild boot`, active after the
# next reboot) counts: re-staging it every cycle would only re-notify.
gitops_deployed_sha() {
  local state_file="${1:-${DEPLOY_STATE_DIR:-/var/lib/deployment}/last-deploy.json}"
  [[ -f "$state_file" ]] || return 0
  command -v jq >/dev/null 2>&1 || return 0
  jq -r 'select(.state == "complete" or .state == "staged") | .commit_sha // empty' "$state_file" 2>/dev/null || true
}

# Print "boot" when activating <new_toplevel> over <current_system> would
# change the login stack under a live graphical session, else "switch".
# Args: <current_system> <new_toplevel>
#
# Compared: the resolved display-manager.service unit (which display
# manager runs and with what configuration) and the installed wayland
# session entries. `switch` with a different display manager stops the old
# one, which ends the user's graphical session mid-work (GNOME -> Hyprland
# migration, 2026-12-22); `boot` installs the generation as the default and
# it activates on the next reboot, with the previous generation still in
# the boot menu.
gitops_activation_mode() {
  local current="${1:-}" new="${2:-}"
  local unit="etc/systemd/system/display-manager.service"
  local sessions="sw/share/wayland-sessions"
  [[ -d "$current" ]] || {
    echo boot
    return 0
  }

  local cur_dm new_dm
  cur_dm="$(readlink -f "$current/$unit" 2>/dev/null || true)"
  new_dm="$(readlink -f "$new/$unit" 2>/dev/null || true)"
  [[ -e "$current/$unit" ]] || cur_dm=""
  [[ -e "$new/$unit" ]] || new_dm=""
  if [[ "$cur_dm" != "$new_dm" ]]; then
    echo boot
    return 0
  fi

  if ! diff -rq "$current/$sessions" "$new/$sessions" >/dev/null 2>&1; then
    if [[ -e "$current/$sessions" || -e "$new/$sessions" ]]; then
      echo boot
      return 0
    fi
  fi

  echo switch
}

# Return 0 when a deploy must run, 1 when the running system is already at the
# remote revision. Args: <local_sha> <remote_sha> <deployed_sha>
#
# The reconcile loop must NOT treat "checkout HEAD == origin" as proof of
# deployment: `git pull` advances HEAD before the build, so an interrupted or
# failed build leaves the pull applied but the running system un-updated. A
# HEAD-only check would then log "Already up-to-date" every cycle and never
# retry, permanently wedging the host (observed 2026-10-17: a 30-minute
# TimeoutStartSec SIGTERM'd a cold build, after which the loop no-op'd forever).
# The decision is therefore based on the last successfully deployed revision.
gitops_deploy_needed() {
  local local_sha="${1:-}"
  local remote="${2:-}"
  local deployed="${3:-}"
  [[ -z "$remote" ]] && return 0
  [[ "$local_sha" != "$remote" ]] && return 0
  [[ "$deployed" != "$remote" ]] && return 0
  return 1
}

# Activation requests to the root gitops-activate service.
# shellcheck source=lib/gitops-activation.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/gitops-activation.sh"
# shellcheck source=lib/gitops-guardrails.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/gitops-guardrails.sh"

###########################################################################
# Remote: origin is always GITOPS_REPO (issue #120)
###########################################################################
# An old gitlab-runner-reconcile clone left origin as
# https://oauth2:<token>@gitlab.com/… — a token in plain text in
# .git/config. This checkout is ours: point origin at GITOPS_REPO (SSH, the
# deploy key) whenever it differs. The old URL is never logged.
gitops_ensure_remote() { # gitops_ensure_remote <repo-dir> <url>
  local dir="$1" url="$2" current
  current="$(git -C "$dir" remote get-url origin 2>/dev/null || true)"
  [[ "$current" == "$url" ]] && return 0
  if [[ -z "$current" ]]; then
    git -C "$dir" remote add origin "$url"
  else
    git -C "$dir" remote set-url origin "$url"
  fi
  log "origin set to ${url} (was a different URL)"
}

# gitops_switch_failed <previous-toplevel> <running-toplevel> <commit>
# A failed switch always ends in a rollback (new-repo issue #2):
# switch-to-configuration can switch the running system and then fail (a
# unit did not start, exit 4). When the running system changed, return to
# the exact previous one through rollback.sh, the single rollback authority;
# when it did not, there is nothing to undo. Either way the deploy failed.
gitops_switch_failed() {
  local previous="$1" running="$2" commit="$3" short="${3:0:7}"
  write_deploy_state "failed" "$commit" "switch activation failed"
  if [[ "$running" == "$previous" ]]; then
    notify "❌ Activation failed on ${HOST} (${short}); the running system is unchanged"
    return 0
  fi
  notify "🚨 Activation failed on ${HOST} (${short}) after switching — rolling back"
  notify_desktop "GitOps deploy failed" "${HOST} → ${short}: activation failed, rolling back" critical dialog-error
  if ! ROLLBACK_TARGET="$previous" ROLLBACK_COMMIT="$commit" \
    "${GITOPS_ROLLBACK_SCRIPT:-$(dirname "${BASH_SOURCE[0]}")/rollback.sh}"; then
    notify "🚨 Rollback FAILED on ${HOST} after a failed activation — manual recovery needed (docs/DESKTOP.md Recovery)"
    return 1
  fi
}

# gitops_changes <old-sha> <new-sha> — what a deploy brings, one line per
# change on main, newest first (new-repo #9): a GitLab merge commit is named
# by its merge request's title and number (its body: the title, then "See
# merge request <project>!N"), any other commit by its subject. Run inside
# the checkout.
gitops_changes() {
  local old="$1" new="$2" sha subject body title mr
  while IFS= read -r sha; do
    subject="$(git log -1 --format=%s "$sha")"
    body="$(git log -1 --format=%b "$sha")"
    mr="$(grep -oE 'See merge request [^ ]*![0-9]+' <<<"$body" | grep -oE '![0-9]+$' || true)"
    if [[ -n "$mr" ]]; then
      title="$(grep -vE '^\s*$|^See merge request ' <<<"$body" | head -n 1)"
      printf '• %s (%s)\n' "${title:-$subject}" "$mr"
    else
      printf '• %s\n' "$subject"
    fi
  done < <(git log --first-parent --format=%H "${old}..${new}")
}

# gitops_success_headline <host> <from-gen> <to-gen> <short-sha> <changes>
# The alert's first line, the one a phone shows: what deployed, from main,
# and the newest change.
gitops_success_headline() {
  local first="${5%%$'\n'*}"
  first="${first#• }"
  printf '✅ %s gen %s → %s · main %s%s' "$1" "$2" "$3" "$4" "${first:+ — $first}"
}

###########################################################################
# Sourcing guard — when this file is sourced (by the gitops-deploy-decision
# test) the helper functions above are defined but the reconciler body below
# must not run.
###########################################################################

if [[ "${BASH_SOURCE[0]}" != "$0" ]]; then
  return 0 2>/dev/null || exit 0
fi

###########################################################################
# Lock — stale detection + mutual exclusion
###########################################################################

exec 9>"$LOCK_FILE"

if ! flock -n 9; then
  lock_age=0
  if [[ -f "$LOCK_FILE" ]]; then
    now="$(date +%s)"
    mtime="$(stat -c %Y "$LOCK_FILE" 2>/dev/null || echo 0)"
    lock_age=$((now - mtime))
  fi

  if [[ "$lock_age" -gt "$LOCK_MAX_AGE" ]]; then
    log "Stale lock detected (${lock_age}s old > ${LOCK_MAX_AGE}s max) — removing."
    rm -f "$LOCK_FILE"
    exec 9>"$LOCK_FILE"
    if ! flock -n 9; then
      log "Still cannot acquire lock after clearing stale file — skipping."
      exit 0
    fi
  else
    log "Another reconciliation already running — skipping."
    exit 0
  fi
fi

###########################################################################
# Repo sanity — provision if missing
###########################################################################

if [[ ! -d "${REPO_DIR}/.git" ]]; then
  log "Git repository missing at ${REPO_DIR} — provisioning..."

  # Ensure parent directory exists
  mkdir -p "$(dirname "${REPO_DIR}")"

  # Clone the repository
  if ! retry "git clone" git clone --depth 1 --branch "${BRANCH}" "${GIT_REMOTE}" "${REPO_DIR}"; then
    notify "❌ GitOps failure: failed to clone repository on ${HOST}"
    log "Failed to clone repository from ${GIT_REMOTE}"
    exit 1
  fi

  # Set proper ownership
  chown -R ivali:users "${REPO_DIR}"
  chmod 700 "${REPO_DIR}"

  log "Repository provisioned at ${REPO_DIR}"
fi

cd "$REPO_DIR"

###########################################################################
# Dirty-tree guard — comprehensive check
###########################################################################

dirty=false
dirty_reason=""

# Check for modified tracked files
if ! git diff --quiet 2>/dev/null; then
  dirty=true
  dirty_reason="modified tracked files"
fi

# Check for staged changes
if ! git diff --cached --quiet 2>/dev/null; then
  dirty=true
  dirty_reason="staged changes"
fi

# Check for untracked files (exclude .result if present)
# `grep -v` exits 1 when nothing matches; `|| true` is REQUIRED under
# `set -Eeuo pipefail` or a clean checkout instantly aborts the script.
untracked=$(git ls-files --others --exclude-standard 2>/dev/null | grep -v "^result$" | head -1 || true)
if [[ -n "$untracked" ]]; then
  dirty=true
  dirty_reason="untracked files"
fi

# Check for merge conflicts
if [[ -d ".git/MERGE_HEAD" ]] || [[ -f ".git/MERGE_MSG" ]]; then
  dirty=true
  dirty_reason="merge in progress"
fi

# Check for detached HEAD
if ! git symbolic-ref -q HEAD >/dev/null 2>&1; then
  dirty=true
  dirty_reason="detached HEAD"
fi

if [[ "$dirty" == "true" ]]; then
  notify "⚠️ GitOps skipped: ${dirty_reason} on ${HOST}"
  log "Working tree dirty (${dirty_reason}) — skipping."
  exit 1
fi

###########################################################################
# Fetch and compare (with retry)
###########################################################################

gitops_ensure_remote "$REPO_DIR" "$GIT_REMOTE"

step "Fetch origin"
if ! retry "git fetch" git fetch --prune origin; then
  # Network failure safety: if we can't fetch, the system is still fine
  # Just skip this reconciliation cycle and try again later
  log "Network unavailable or git fetch failed — keeping current configuration"
  log "System is healthy, just unreachable. Will retry next cycle."
  exit 0
fi
step_ok

###########################################################################
# Corruption recovery
###########################################################################

step "Check repository integrity"
if ! git fsck --no-dangling >/dev/null 2>&1; then
  log "Repository corruption detected — re-cloning..."
  rm -rf "${REPO_DIR}"
  if ! retry "git clone" git clone --depth 1 --branch "${BRANCH}" "${GIT_REMOTE}" "${REPO_DIR}"; then
    notify "❌ GitOps failure: repository corruption and clone failed on ${HOST}"
    step_fail
    exit 1
  fi
  cd "$REPO_DIR"
  log "Repository re-cloned successfully"
fi
step_ok

LOCAL="$(git rev-parse HEAD)"
REMOTE="$(git rev-parse "origin/${BRANCH}")"
gitops_write_desired "${DEPLOY_STATE_DIR:-/var/lib/deployment}" "$BRANCH" "$REMOTE"
DEPLOYED="$(gitops_deployed_sha)"

log "LOCAL    = ${LOCAL}"
log "REMOTE   = ${REMOTE}"
log "DEPLOYED = ${DEPLOYED:-<none>}"

# Retry-safe: skip only when the checkout is current AND the running system was
# actually deployed at that revision. If a previous build was interrupted after
# the pull (LOCAL==REMOTE but DEPLOYED!=REMOTE), fall through and retry.
if ! gitops_deploy_needed "$LOCAL" "$REMOTE" "$DEPLOYED"; then
  log "Already up-to-date and deployed (${REMOTE})."
  exit 0
fi

# Guardrail: a commit that was rolled back (a risky one nobody kept, or one
# that failed its health check) is not retried by the timer: every retry
# switches and rolls back again, every 15 min, taking the network down with
# it when the commit broke it. The marker holds the commit and, on its
# second line, why. A new commit, or a deploy the operator starts (the app,
# `ivali flow deploy`, which remove the marker), deploys it again.
not_kept="${DEPLOY_STATE_DIR:-/var/lib/deployment}/not-kept"
if [[ "$(head -n1 "$not_kept" 2>/dev/null)" == "$REMOTE" ]]; then
  log "${REMOTE:0:7} was rolled back after its last deploy ($(sed -n 2p "$not_kept" 2>/dev/null || true)) — not retrying it automatically."
  exit 0
fi

# Guardrail: never switch on a nearly flat battery (a switch cut off by
# the battery dying leaves a half-activated system). The timer tries again;
# the operator hears once per commit.
if gitops_battery_low; then
  pct="$(gitops_battery_percent)"
  log "Battery at ${pct}% and not charging (below ${GITOPS_MIN_BATTERY:-30}%) — deploy of ${REMOTE:0:7} deferred."
  marker="${DEPLOY_STATE_DIR:-/var/lib/deployment}/deferred-battery"
  if [[ "$(cat "$marker" 2>/dev/null)" != "$REMOTE" ]]; then
    printf '%s\n' "$REMOTE" >"$marker" 2>/dev/null || true
    notify_desktop "Deploy waiting for power" "${HOST} → ${REMOTE:0:7}: battery ${pct}%. Plug in and it deploys on the next check." normal battery-low
    notify "🔋 ${HOST}: deploy of ${REMOTE:0:7} is waiting — battery ${pct}% and not charging. It deploys once plugged in."
  fi
  exit 0
fi
rm -f "${DEPLOY_STATE_DIR:-/var/lib/deployment}/deferred-battery"

###########################################################################
# Capture rollback anchor before we touch anything
###########################################################################

# The reconciler runs as the unprivileged `ivali` user (`5386fb8`), so it must
# NOT use `nix-env --list-generations --profile /nix/var/nix/profiles/system`:
# that opens root-owned `/nix/var/nix/profiles/system.lock` and every reconcile
# dies with "Permission denied" right after a successful fetch. `readlink` on
# the system profile symlink is world-readable and parseable instead.
CURRENT_GEN="$(readlink /nix/var/nix/profiles/system | sed -E 's/.*system-([0-9]+)-link.*/\1/')"
log "Current generation: ${CURRENT_GEN}"

OLD_SHA="$LOCAL"

###########################################################################
# Pull (with retry)
###########################################################################

step "Pull updates"
if ! retry "git pull" git pull --ff-only origin "${BRANCH}"; then
  notify "❌ GitOps failure: git pull failed on ${HOST}"
  step_fail
  exit 1
fi
step_ok

SHORT_SHA="$(git rev-parse --short HEAD)"
CHANGELOG="$(gitops_changes "${OLD_SHA}" HEAD)"
CHANGED_FILES="$(git diff --name-only "${OLD_SHA}..HEAD")"
# Risky: the access-critical files (fleet.gitopsReconciler.riskyPaths). A
# risky deploy boots the access canary first and must be kept afterwards.
RISKY_FILES="$(gitops_risky_files "$CHANGED_FILES")"
if [[ -n "$RISKY_FILES" ]]; then
  log "Risky change (access canary, then keep-or-revert):"
  log "$(sed 's/^/  /' <<<"$RISKY_FILES")"
fi

notify_desktop "GitOps deploy started" "${HOST} → ${SHORT_SHA}" normal system-update

###########################################################################
# Validate flake (evaluation only — VM tests are gated in GitLab CI)
# The reconciler runs on a 2-core host; building QEMU VM tests causes
###########################################################################

step "Flake check"
if ! nix flake check --show-trace --no-build; then
  notify "❌ Flake check failed on ${HOST} (${SHORT_SHA})"
  step_fail
  exit 1
fi
step_ok

###########################################################################
# Validate hardware UUIDs
###########################################################################

step "Validate hardware UUIDs"
HW_CHECK="${REPO_DIR}/scripts/validate-hardware.sh"
if [[ -x "$HW_CHECK" ]]; then
  if ! "$HW_CHECK" --quiet; then
    notify "🚨 Hardware UUID mismatch on ${HOST} — aborting deploy"
    step_fail
    exit 1
  fi
else
  log "validate-hardware.sh not found or not executable, skipping"
fi
step_ok

###########################################################################
# Validate Go vendor hashes
###########################################################################

step "Check Go vendor hashes"
HASH_CHECK="${REPO_DIR}/scripts/update-go-hashes.sh"
if [[ -x "$HASH_CHECK" ]]; then
  if ! "$HASH_CHECK" --verify-only; then
    notify "🚨 Stale Go vendorHash detected on ${HOST} — run update-go-hashes.sh to fix"
    step_fail
    exit 1
  fi
else
  log "update-go-hashes.sh not found or not executable, skipping"
fi
step_ok

###########################################################################
# Build
###########################################################################

step "Build system"
if ! NEW_TOPLEVEL="$(nix build --no-link --print-out-paths ".#nixosConfigurations.${HOST}.config.system.build.toplevel")"; then
  notify "❌ Build failed on ${HOST} (${SHORT_SHA})"
  step_fail
  exit 1
fi
step_ok

###########################################################################
# Canary gate (optional) — validate the NixOS VM test derivation
# builds before we touch bare metal. Set GITOPS_CANARY=1 to enable.
# A full headless boot-run needs KVM+QEMU; building the test
# derivation below catches the majority of config regressions
# (broken module imports, bad options) cheaply, before `switch`.
# (tests/laptop-smoke.nix must exist for the .vm attr to resolve.)
###########################################################################
step "Canary VM test"
if [[ -n "$RISKY_FILES" ]]; then
  # Boot the new commit's SSH, users, sudo, firewall and Tailscale modules
  # with prague's settings and log in as the operator (tests/access-canary).
  if ! nix build --no-link -L ".#checks.${GITOPS_SYSTEM:-x86_64-linux}.access-canary"; then
    notify "🚨 Access canary failed on ${HOST} (${SHORT_SHA}): with this change the operator could not get in. Not deployed."
    notify_desktop "Deploy stopped" "${HOST} → ${SHORT_SHA}: the access canary could not log in. Nothing changed." critical dialog-error
    write_deploy_state "failed" "$REMOTE" "access canary failed"
    step_fail
    exit 1
  fi
elif [[ "${GITOPS_CANARY:-0}" == "1" ]]; then
  if command -v nixos-rebuild >/dev/null 2>&1; then
    if ! nix build ".#nixosConfigurations.${HOST}.config.system.build.vm" --show-trace; then
      notify "🚨 Canary VM build failed on ${HOST} — aborting deploy"
      step_fail
      exit 1
    fi
  else
    log "Canary: nixos-rebuild unavailable, skipping VM derivation build."
  fi
else
  log "Canary disabled (GITOPS_CANARY=1 to gate deploys behind a VM test)."
fi
step_ok

###########################################################################
# Activate
###########################################################################

ACTIVATION="$(gitops_activation_mode /run/current-system "$NEW_TOPLEVEL")"

if [[ "$ACTIVATION" == "boot" ]]; then
  # The login stack changes: stage the generation for the next boot instead
  # of swapping the display manager under the running session. Nothing on
  # the running system changes, so there is nothing to health-check yet.
  step "Stage for next boot (gitops-activate boot) — display stack changed"
  if ! gitops_request_activation "$NEW_TOPLEVEL" boot "$REMOTE"; then
    notify "❌ Staging (boot) failed on ${HOST} (${SHORT_SHA})"
    write_deploy_state "failed" "$REMOTE" "boot activation failed"
    step_fail
    exit 1
  fi
  step_ok
  notify_desktop "Reboot to finish update" "${HOST} → ${SHORT_SHA}: the login/desktop stack changed; it activates on the next reboot" normal system-reboot
  notify "🔁 ${HOST}: ${SHORT_SHA} staged for the next boot (display stack changed). Reboot to activate; the previous generation stays in the boot menu."
  write_deploy_state "staged" "$REMOTE"
  log "Staged for next boot (${ACTIVATION}); reboot to activate."
  exit 0
fi

# The exact system to return to if the health gate fails.
PREVIOUS_TOPLEVEL="$(readlink -f /run/current-system)"

step "Activate (gitops-activate switch)"
if ! gitops_request_activation "$NEW_TOPLEVEL" switch "$REMOTE"; then
  gitops_switch_failed "$PREVIOUS_TOPLEVEL" "$(readlink -f /run/current-system)" "$REMOTE" || true
  step_fail
  exit 1
fi
step_ok

###########################################################################
# Grace period — let services settle after rebuild before health gate
###########################################################################

step "Waiting for services to settle..."
GRACE="${GITOPS_GRACE_PERIOD:-30}"
sleep "$GRACE"
step_ok "Grace period complete"

###########################################################################
# Health gate — prefer runtime service health (deployment-health.sh); fall
# back to ivali doctor (config quality) only if the runtime check is absent.
###########################################################################

step "Health check"

health_passed=false
health_output=""

if [[ -x "$HEALTH" ]]; then
  log "Using runtime service health check (deployment-health.sh)..."
  if health_output="$("$HEALTH" 2>&1)"; then
    health_passed=true
  fi
elif [[ "$USE_IVALI" == "true" && -x "$IVALI" ]]; then
  log "Using ivali doctor for health check..."
  if health_output="$("$IVALI" doctor 2>&1)"; then
    health_passed=true
  fi
else
  log "No health check tool available — skipping health gate."
  health_passed=true
fi

if ! "$health_passed"; then
  log "Health check output:"
  log "${health_output}"
  notify "🚨 Health check FAILED on ${HOST} — rolling back"
  notify_desktop "GitOps deploy failed" "${HOST} → ${SHORT_SHA}: health check failed, rolling back" critical dialog-error
  write_deploy_state "failed" "$REMOTE" "health check failed"
  printf '%s\nits health check failed\n' "$REMOTE" >"${DEPLOY_STATE_DIR:-/var/lib/deployment}/not-kept" 2>/dev/null || true
  # rollback.sh is the single rollback authority (cooldown, health gate,
  # notification); give it the exact system that ran before this deploy.
  log "Rolling back to ${PREVIOUS_TOPLEVEL}..."
  ROLLBACK_TARGET="$PREVIOUS_TOPLEVEL" ROLLBACK_COMMIT="$REMOTE" \
    "$(dirname "${BASH_SOURCE[0]}")/rollback.sh" ||
    notify "🚨 Rollback FAILED on ${HOST} — manual recovery needed (docs/DESKTOP.md Recovery)"
  step_fail
  exit 1
fi
step_ok

###########################################################################
# Keep or revert — a risky change must be kept by the operator, proving
# they can still reach prague; otherwise it undoes itself.
###########################################################################

if [[ -n "$RISKY_FILES" && "${GITOPS_KEEP_MODE:-verify}" != "ask" ]] && access_failures="$(gitops_access_verified)"; then
  # verify (the default): prague is still reachable the ways the operator
  # reaches it, so the risky deploy is kept without asking. auto: always.
  step "Keep or revert (risky change): access verified, kept automatically"
  jq -n --arg c "$REMOTE" --arg at "$(date -Iseconds)" \
    '{commit: $c, outcome: "kept", at: $at, by: "prague itself (access verified)"}' \
    >"${DEPLOY_STATE_DIR:-/var/lib/deployment}/last-keep.json" 2>/dev/null || true
  notify_desktop "Deploy kept" "${HOST} → ${SHORT_SHA}: access settings changed; Tailscale, SSH and the control plane all answer, so it was kept" normal dialog-information
  step_ok
elif [[ -n "$RISKY_FILES" && "${GITOPS_KEEP_MODE:-verify}" == "auto" ]]; then
  step "Keep or revert (risky change): kept automatically (keepMode auto)"
  log "Access checks failed but keepMode is auto: ${access_failures:-}"
  step_ok
elif [[ -n "$RISKY_FILES" ]]; then
  step "Keep or revert (risky change: $(wc -l <<<"$RISKY_FILES") access file(s))"
  [[ -n "${access_failures:-}" ]] && log "Access checks failed, asking the operator: ${access_failures}"
  if ! gitops_keep_window "$REMOTE" "$RISKY_FILES"; then
    notify "↩️ ${HOST}: ${SHORT_SHA} was not kept within $((${GITOPS_KEEP_WINDOW:-600} / 60)) min — rolling back (it changed access settings)."
    notify_desktop "Deploy not kept" "${HOST} → ${SHORT_SHA}: rolling back to the previous system" critical dialog-warning
    write_deploy_state "failed" "$REMOTE" "not kept within the keep window"
    printf '%s\nnobody kept it in time\n' "$REMOTE" >"${DEPLOY_STATE_DIR:-/var/lib/deployment}/not-kept" 2>/dev/null || true
    ROLLBACK_TARGET="$PREVIOUS_TOPLEVEL" ROLLBACK_COMMIT="$REMOTE" \
      "$(dirname "${BASH_SOURCE[0]}")/rollback.sh" ||
      notify "🚨 Rollback FAILED on ${HOST} — manual recovery needed (docs/DESKTOP.md Recovery)"
    step_fail
    exit 1
  fi
  step_ok "Kept"
fi

###########################################################################
# Success
###########################################################################

NEW_GEN="$(readlink /nix/var/nix/profiles/system | sed -E 's/.*system-([0-9]+)-link.*/\1/')"

TOTAL_ELAPSED=$((SECONDS - GLOBAL_START))

notify_desktop "GitOps deploy complete" "${HOST}: generation ${CURRENT_GEN} → ${NEW_GEN} (${SHORT_SHA})" normal system-update

notify "$(gitops_success_headline "${HOST}" "${CURRENT_GEN}" "${NEW_GEN}" "${SHORT_SHA}" "${CHANGELOG}")

Generation    : ${CURRENT_GEN} → ${NEW_GEN}
Commit        : ${SHORT_SHA}
Branch        : ${BRANCH}
Duration      : ${TOTAL_ELAPSED}s
Time          : $(date -Iseconds)

Changes
───────
${CHANGELOG}

Files touched
─────────────
${CHANGED_FILES}"

write_deploy_state "complete" "$REMOTE"

log "Reconciliation complete (${TOTAL_ELAPSED}s)."
