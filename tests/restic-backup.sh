#!/run/current-system/sw/bin/bash
# restic-backup.sh — end-to-end test of scripts/restic-backup.sh (issue #161)
#
# Off-site backups to Backblaze B2. The old script skipped silently (exit 0)
# when the repository could not be opened or initialised, and only warned
# when the integrity check failed, so a broken backup looked like a working
# one. Now, with a real restic and a local repository standing in for B2:
#   - the first run initialises the repository and takes a snapshot;
#   - every run proves the snapshot restores: the probe file comes back
#     byte for byte;
#   - excluded paths stay out;
#   - a later run adds a snapshot without initialising again;
#   - a wrong password fails the run and never re-initialises (that would
#     orphan the real repository);
#   - an unreachable repository fails the run.
#
# Usage: bash restic-backup.sh <path-to-scripts-dir>
set -euo pipefail

scripts="${1:?usage: restic-backup.sh <scripts-dir>}"
fail=0
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

expect() { # expect <desc> <want> <got>
  if [[ "$3" == "$2" ]]; then echo "ok   - $1"; else echo "FAIL - $1 (want '$2', got '$3')"; fail=1; fi
}

# The data: a home with a cache that must not be backed up.
data="$tmp/home"
mkdir -p "$data/project" "$data/.cache"
printf 'the flake\n' > "$data/project/flake.nix"
head -c 4096 /dev/urandom > "$data/project/blob"
printf 'cache\n' > "$data/.cache/junk"

printf 'correct horse battery staple\n' > "$tmp/password"
printf '%s\n' "$data" > "$tmp/paths"
printf '%s\n' "$data/.cache" > "$tmp/excludes"

repo="$tmp/repo"

run() { # run [env...]: one backup; prints the exit code
  env RESTIC_REPOSITORY="$repo" RESTIC_PASSWORD_FILE="$tmp/password" \
    BACKUP_PATHS_FILE="$tmp/paths" BACKUP_EXCLUDES_FILE="$tmp/excludes" \
    BACKUP_RESTORE_PROBE="$data/project/flake.nix" RESTIC_CACHE_DIR="$tmp/cache" BACKUP_OPEN_TIMEOUT=5 \
    "$@" bash "$scripts/restic-backup.sh" > "$tmp/out" 2>&1 && echo 0 || echo $?
}

snapshots() {
  RESTIC_REPOSITORY="$repo" RESTIC_PASSWORD_FILE="$tmp/password" RESTIC_CACHE_DIR="$tmp/cache" \
    restic snapshots --json 2>/dev/null | jq length
}

# 1. First run: initialise, back up, prove the restore.
code="$(run)"
expect "the first run succeeds" 0 "$code"
[[ "$code" == 0 ]] || cat "$tmp/out"
expect "it initialised the repository" yes "$([[ -f "$repo/config" ]] && echo yes || echo no)"
expect "it took one snapshot" 1 "$(snapshots)"
expect "it says the restore was verified" yes "$(grep -q 'restore verified' "$tmp/out" && echo yes || echo no)"
listing="$(RESTIC_REPOSITORY="$repo" RESTIC_PASSWORD_FILE="$tmp/password" RESTIC_CACHE_DIR="$tmp/cache" restic ls latest 2>/dev/null)"
expect "the project is in the snapshot" yes "$(grep -q '/project/blob$' <<< "$listing" && echo yes || echo no)"
expect "the cache is not" no "$(grep -q '/.cache' <<< "$listing" && echo yes || echo no)"

# 2. A later run adds a snapshot, no second init.
printf 'changed\n' >> "$data/project/flake.nix"
code="$(run)"
expect "a second run succeeds" 0 "$code"
expect "it added a snapshot" 2 "$(snapshots)"
expect "it did not initialise again" no "$(grep -qi 'initiali' "$tmp/out" && echo yes || echo no)"

# 3. A wrong password fails and never re-initialises.
printf 'wrong\n' > "$tmp/wrong"
before="$(cat "$repo/config" | sha256sum)"
code="$(run RESTIC_PASSWORD_FILE="$tmp/wrong")"
expect "a wrong password fails the run" yes "$([[ "$code" != 0 ]] && echo yes || echo no)"
expect "the repository was not replaced" "$before" "$(cat "$repo/config" | sha256sum)"

# 4. An unreachable repository fails the run (never "skipping").
: > "$tmp/blocker" # a file where the repository's parent directory should be
code="$(run RESTIC_REPOSITORY="$tmp/blocker/repo")"
expect "an unusable repository fails the run" yes "$([[ "$code" != 0 ]] && echo yes || echo no)"
expect "it does not claim to skip" no "$(grep -qi 'skipping' "$tmp/out" && echo yes || echo no)"

# 5. A restore that does not match fails the run.
code="$(run BACKUP_RESTORE_PROBE="$data/project/missing-file")"
expect "a probe that cannot be restored fails the run" yes "$([[ "$code" != 0 ]] && echo yes || echo no)"

exit "$fail"
