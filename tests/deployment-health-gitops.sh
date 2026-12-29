#!/run/current-system/sw/bin/bash
# deployment-health-gitops.sh — unit test for check_gitops_repo in
# scripts/deployment-health.sh (issue #149)
#
# deployment-health.service is a root observer with ProtectHome and no ssh
# on its PATH: it cannot use the reconciler's deploy key, so probing the
# SSH remote (git@gitlab.com:…) always warned. The repo is public; the
# probe asks the same repo over anonymous HTTPS instead, and never prompts
# for credentials.
#
# Usage: bash deployment-health-gitops.sh <path-to-deployment-health.sh>
set -euo pipefail

health="${1:?usage: deployment-health-gitops.sh <deployment-health.sh>}"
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

# A fake git records its argv and environment, and answers ls-remote.
mkdir -p "$tmp/bin"
cat > "$tmp/bin/git" <<EOF
#!${BASH}
printf '%s\n' "\$*" > "$tmp/git.argv"
printf '%s\n' "\${GIT_TERMINAL_PROMPT:-unset}" > "$tmp/git.prompt"
echo "0123456789abcdef0123456789abcdef01234567	refs/heads/main"
EOF
chmod +x "$tmp/bin/git"

# probe <GITOPS_REPO>: one check_gitops_repo; prints its recorded status
probe() {
  rm -f "$tmp/git.argv" "$tmp/git.prompt"
  env PATH="$tmp/bin:$PATH" GITOPS_REPO="$1" GITOPS_BRANCH=main HOST_NAME=prague STRICT_HEALTH=false \
    bash -c 'source "$1"; check_gitops_repo; printf "%s\n" "${CHECK_RESULTS[@]}"' _ "$health"
}

out="$(probe git@gitlab.com:willisivali/prague-infrastructure.git)"
check "an SSH remote is probed over HTTPS" \
  "ls-remote --heads https://gitlab.com/willisivali/prague-infrastructure.git main" "$(cat "$tmp/git.argv" 2>/dev/null)"
check "the probe never prompts for credentials" 0 "$(cat "$tmp/git.prompt" 2>/dev/null)"
check "a reachable repo passes" 1 "$(grep -c '"status":"pass"' <<< "$out" || true)"

probe ssh://git@gitlab.com/willisivali/prague-infrastructure.git > /dev/null
check "an ssh:// remote is probed over HTTPS" \
  "ls-remote --heads https://gitlab.com/willisivali/prague-infrastructure.git main" "$(cat "$tmp/git.argv" 2>/dev/null)"

probe https://gitlab.com/willisivali/prague-infrastructure.git > /dev/null
check "an HTTPS remote is probed as is" \
  "ls-remote --heads https://gitlab.com/willisivali/prague-infrastructure.git main" "$(cat "$tmp/git.argv" 2>/dev/null)"

exit "$fail"
