#!/usr/bin/env bash
# restic-backup.sh — one backup run (recovery/backup.nix, issue #161)
#
# Backs up BACKUP_PATHS_FILE (one path per line, minus BACKUP_EXCLUDES_FILE)
# to RESTIC_REPOSITORY (on prague, Backblaze B2: b2:<bucket>:<host>, with
# B2_ACCOUNT_ID/B2_ACCOUNT_KEY from the environment file), then proves the
# snapshot restores: BACKUP_RESTORE_PROBE comes back from it byte for byte.
# Then forgets and prunes old snapshots and checks a sample of the data.
#
# Every failure fails the run (and the unit, which alerts): a backup that
# cannot reach its repository is not "skipped". The repository is
# initialised only when restic says it does not exist (exit 10), never on
# another error such as a wrong password, which would orphan the real one.
set -euo pipefail

: "${RESTIC_REPOSITORY:?}" "${RESTIC_PASSWORD_FILE:?}" "${BACKUP_PATHS_FILE:?}"
excludes="${BACKUP_EXCLUDES_FILE:-/dev/null}"
probe="${BACKUP_RESTORE_PROBE:-}"
export RESTIC_REPOSITORY RESTIC_PASSWORD_FILE

log() { printf '[restic-backup] %s\n' "$*"; }

# restic retries an unreachable backend for many minutes; give up sooner.
open_timeout="${BACKUP_OPEN_TIMEOUT:-300}"
rc=0
timeout "$open_timeout" restic cat config >/dev/null 2>&1 || rc=$?
case "$rc" in
  0) ;;
  10)
    log "initialising the repository"
    restic init
    ;;
  *)
    log "cannot open the repository (restic exit $rc)"
    timeout "$open_timeout" restic cat config >/dev/null || true # its error, for the journal
    exit 1
    ;;
esac

log "backing up"
restic backup --one-file-system --exclude-caches \
  --files-from "$BACKUP_PATHS_FILE" --exclude-file "$excludes" \
  --tag "${BACKUP_TAG:-scheduled}"

if [[ -n "$probe" ]]; then
  [[ -f "$probe" ]] || {
    log "restore probe $probe is not a file"
    exit 1
  }
  out="$(mktemp -d)"
  trap 'rm -rf "$out"' EXIT
  restic restore latest --target "$out" --include "$probe" >/dev/null
  if cmp -s "$probe" "$out$probe"; then
    log "restore verified: $probe"
  else
    log "restore FAILED: $probe did not come back from the snapshot"
    exit 1
  fi
fi

log "forgetting old snapshots"
restic forget --prune --keep-daily 7 --keep-weekly 4 --keep-monthly 6

log "checking the repository"
restic check --read-data-subset="${BACKUP_CHECK_SUBSET:-2%}"
log "done"
