# Context Handoff — Prague platform: Hyprland + Caelestia migration and control plane

_Last updated 2026-12-28. Previous handoffs (GNOME remediation, fresh install)
are in git history._

## Current objective

Turn prague into one coherent platform: NixOS → greetd/UWSM → Hyprland →
Quickshell → the customised Caelestia shell, with `ivali` as the control plane
(the full specification was given by the operator on 2026-12-22). The work
goes in sequential MRs through `ivali flow`.

## Completed (merged to main through ivali flow, CI green)

| MR   | Issue | What                                                                                                                                                                                                                                                                  |
| ---- | ----- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| !101 | #89   | Fresh-install work (BIOS GRUB, stock closure, Blocky on 5335). It matched the running system byte for byte.                                                                                                                                                           |
| !102 | #90   | Prague-only flake: explicit `nixosConfigurations.prague`; Tuscany, TestVM, `hosts/hosts.nix`, the hardware fallback and root auto-discovery removed; new `prague-only` check; new `declared_paths` architecture check (it removed 16 stale manifest entries).         |
| !103 | #91   | Desktop: Hyprland + UWSM, greetd/tuigreet (UWSM session only), pinned Caelestia fork over nixpkgs' plugin, Mokka tokens, GNOME/GDM/GNOME RDP retired; checks `desktop-session`, `hyprland-config`, `greeter-sessions`, `gitops-activation-mode`. See docs/DESKTOP.md. |

## Control-plane plan (operator request 2026-12-27)

Before the remaining open items: make the control plane refined and pretty,
and add Telegram control. One MR each, in order:

1. Health results readable (#141, this branch).
2. Drift's critical services from the host, not a hardcoded list
   (grafana-server is not on prague, so overall_drift is always true).
3. The cd TUI (home/shell/core/startup/15-cd-dashboard.nix → `ivali
status`, internal/commands/status.go) redesigned: compact Mokka cards,
   width-aware, < 300 ms, accurate (deployed commit vs main from the deploy
   records, generation number and age, health from last-results.json, key
   services, sync/tailnet, disk, branch and working tree). Today it compares
   the stale local main, shows every component as "?", events always 0, a
   raw store path and a 19-line domain list. Golden tests at 80/120 columns.
4. Telegram bot (`ivali bot`): long polling (outbound only, no ports, no
   Funnel); answers only the operator's numeric Telegram user ID; acts
   through the local API as operator `telegram` (own role, token and
   signing key, so roles, signing and audit apply). /status /health /drift
   /jobs /deploy /rollback. No arbitrary shell.
5. Laptop control and alerts.

**Superseded 2026-12-27 (operator):** no Telegram (activation needed a
paid SMS). Instead: (A) push alerts through a self-hosted ntfy on the
tailnet (#144), (B) a phone-first web app served by the API on the tailnet
(API MR 7), identity from Tailscale Serve (Tailscale-User-Login, the
operator's login itsivali@outlook.com) and the PIN for destructive actions,
(C) laptop actions (lock, reboot/power off, restart a fixed list of
services, screenshot) as API endpoints with roles, audit and PIN.
The operator chose the PIN (told in the session, not recorded here): store
only its bcrypt hash in SOPS; 4 digits, so lock PIN actions for 15 minutes
after 5 wrong attempts. Web app: React + shadcn/ui, styled after the
operator's portfolio (https://ivali.netlify.app: bg #0e0d0b, surfaces
#15130f/#1d1a15, ink #ece6da, muted #8d8576, accent gold #c9a96e/#e6d2a8,
hairlines rgba(236,230,218,.12); Cormorant Garamond display with italic
accent words, Manrope 300 body; numbered uppercase eyebrows; pill buttons;
film grain; ease cubic-bezier(0.22,1,0.36,1)). Steps
4–5 below are replaced by A–C.

Earlier operator decisions 2026-12-27: Telegram only (free Bot API; WhatsApp's
official API needs a Meta Business account, unofficial clients break its
terms). Laptop actions: lock screen, reboot/power off, restart services
from a fixed list, screenshot. Destructive actions (deploy, rollback,
reboot, power off): confirm button + a PIN kept in SOPS. Push messages:
deploy finished/failed and health failures. Secrets the operator creates
(never the agent): the bot token from @BotFather, the PIN, the `telegram`
operator's API token and signing key.

## SECURITY INCIDENT (issue #168, 2026-12-29): the SOPS age key was public

Found while migrating (GitHub push protection on the cleaned history, then
a full gitleaks scan with default rules): commit e94b0d5 (2026-06-28,
scripts/sops-setup.sh) held the **private age key** that decrypts every
secrets/*.yaml; the repository was public on GitLab and GitHub until
2026-12-29 (806 clones / 151 unique in 14 days on GitHub). Also plaintext
in history: a Google Jules API key (secrets/jules.yaml, cc34673) and a
Telegram bot token (secrets/telegram.yaml). The agent printed the age key
and the old runner token into its session output by mistake.

Done:

- All three repositories made private (old GitLab, old and new GitHub;
  the new GitLab project too). The project page on Pages is offline.
- Operator changed the Bitwarden master password and rotated its API key.
- New age key (public age17j2zrnwm…; .sops.yaml), every SOPS file
  re-wrapped to it only and given a new data key (`sops rotate`);
  verified each opens with the new key alone and refuses the leaked one.
  keys.txt holds both identities until the deploy; the leaked one is also
  in keys.txt.leaked-2026-06-28.bak (delete after the deploy). Check
  `sops-recipients` (RED first) refuses the leaked key for good.
- Rotated: api_token, api_hmac_secret, syncthing_gui_password,
  ntfy_publish_token, restic_b2_env (new B2 key prague-restic-2; delete
  prague-restic after the deploy), restic_password (restic key c5eb24ab added; remove
  the old key 60312460 after the deploy), gitlab-runner-token (new runner
  62390297, enabled on both projects; delete runner 54002854 after the
  deploy). rdp.yaml removed (unused).

To do:

- Deployed 2026-12-29 as generation 64 (5cf023d, cleaned history): healthy,
  rotated values in use (api_token verified by fingerprint). Generation 63
  (a870125) had failed activation: the API's repoPath existed but was
  Syncthing's empty folder; the reconciler did not roll back an activation
  failure (fixed in new-repo #2: gitops_switch_failed rolls back whenever
  the running system changed; check gitops-switch-failed). The runner kept
  its old registration: the NixOS module
  re-registers only on a name/settings change, so the runner is now named
  prague-g<tokenGeneration> (2; check runner-token-generation).
- Visibility 2026-12-29 (operator): the new repositories are public
  (GitHub itsivali/prague-infrastructure, GitLab willisivali/prague-
  infrastructure; history cleaned and gitleaks-verified); the old ones stay
  private (their history still holds the leaked key). GitHub Actions had
  never started a job on the private repo (account billing); public runs
  are free. GitLab → GitHub push mirror over SSH (host keys detected in the
  web form; the API ignores ssh_known_hosts), GitHub deploy key with write.
  GitHub Pages from Actions at https://itsivali.github.io/prague-infrastructure/.
  README badges: GitLab pipeline, GitHub CI, Pages (check readme-badges);
  GitLab project badges set (pipeline, GitHub CI, project page, live status).
- GitHub CI (new-repo #4): the first runs failed only on GitHub. Two
  checks read built files at evaluation (deployment-health-git-trust,
  backup-on-prague: import from derivation), which `--no-build` cannot do
  on a clean machine; they now check those files when built, and both CI
  configs run flake check with allow-import-from-derivation false. Two
  service tests called the real systemctl at NixOS's path; they use a fake
  systemctl now (reproduced RED with /run hidden in bubblewrap).
- Cleanup 2026-12-30 (operator: "full control"): old restic key 60312460
  removed (only c5eb24ab; 2 snapshots readable); old runner 54002854
  deleted (its leaked token revoked; 62390297 is the only runner); the
  leaked identity removed from ~/.config/sops/age/keys.txt (every secrets
  file decrypts with the new one alone) and its backup deleted; GitLab PAT
  prague-key self-rotated (expires 2027-12-29; old token 401) into SOPS
  (new-repo #5); old repositories archived (private, read-only; old mirror
  disabled); old local checkout deleted. Left for the operator: delete the
  B2 key prague-restic (Backblaze signed out); save the new age key and the
  new restic password/B2 key to Bitwarden; revoke Jules and the Telegram
  bot; the bundles in ~/.local/share/nixos-infrastructure/ still hold the
  old history (leaked key) — delete them.
- prague-status (new-repo #8, 2026-12-30): Funnel had given prague's own
  name public DNS, so devices that resolved it publicly (the iPhone) reached
  the Funnel relays and were refused on 443/8443 ("handleIngress ...
  unconfigured"). Now a second tailscaled (tailscaled-status: own state,
  socket /run/tailscale-status/tailscaled.sock, userspace networking) joins
  once as prague-status with a one-time tag:public-status auth key
  (tailscale_status_authkey) and Funnels only GET /status; prague's own
  identity has no Funnel (check public-status). Policy: tagOwners
  tag:public-status (operator); since new-repo #10 the funnel nodeAttr is for
  the tag only (prague: 0 funnel capabilities) and one rule lets the
  operator's devices reach tag:public-status:10000 (the card on the tailnet).
  Verified 2026-12-30: the status answers through Funnel (public DNS →
  relays) and over the tailnet; prague's own public DNS records should lapse.
  Status URL https://prague-status.codlet-trench.ts.net:10000/status (site,
  CSP, README badge; GitLab project badge to update).
- New-repo #12: deploy alerts are titled "prague · deployed" (notify.sh
  severity deployed; ✅ alone stays RECOVERED for recoveries); the health
  check sets uptime ("3d 2h") for the phone app's tile, which showed "—".
- Phone note: ntfy and the remote need the iPhone's Tailscale app to use
  Tailscale DNS; Tailscale still publishes public A records for prague's
  name (relays), and a phone resolving publicly is refused there.
- LocalSend (new-repo #11): always running — Restart=always (quitting from
  the tray brings it back in 3 s, no start limit), and ExecStartPre sets its
  flutter.ls_minimize_to_tray preference (closing the window keeps it in the
  tray; set before every start because the app writes its prefs back).
- Alerts (new-repo #9): the deploy alert's first line is "✅ prague gen A →
  B · main <sha> — <newest change>", and Changes lists each change by its
  merge request title and number (gitops_changes, from GitLab's merge commit
  body); a merge-commit subject had made gen 70 look like a branch deploy.
- ntfy (new-repo #7): ivali may use any topic (auth-access ivali:*:rw);
  anonymous denied. The web app's "ivali not authorized" was a 403 for a
  topic other than prague.
- New Resend key (old one deleted by the operator) and new Bitwarden API key
  and master password in SOPS (entered by the operator).
- Operator 2026-12-29: keeps the same PIN (exposed; risk accepted); new
  ntfy phone password (new-repo issue #1).
- Operator: bitwarden_clientid/clientsecret/password into SOPS (command in
  the session); new PIN (store only the hash in api_pin_hash); new ntfy
  phone password (ntfy_ivali_hash, and the phone app); Resend API key
  (smtp.yaml); revoke Jules (Google) and the Telegram bot (@BotFather).
- Agent: rotate gitlab_token (self-rotate) right before the deploy;
  revoke tailscale_authkey in the admin console and drop it (the node is
  logged in); grafana admin password via grafana-cli; remove the leaked
  identity from keys.txt; update the Bitwarden restic item; then strip the
  key, jules.yaml and telegram.yaml from the new history before any push.

## In progress — this branch (issue #167): the repository becomes prague-infrastructure

`architecture/rename-the-repository-to-prague-infrastructure-`, stacked on
!189. **Do not merge before the switchover below**: deployed early, the API
would look for /home/ivali/prague-infrastructure, fail, and roll back.

- Every tracked mention of the old name (160 files: Go module and imports,
  .golangci local-prefixes, GitOps remote, gitlab-runner and token scripts
  and their tests, the API repoPath, home repoDir, backups' probe, docs,
  site, the app footer) now says prague-infrastructure. The dated log here
  is unchanged. Check `repo-identity` (RED first).
- Switchover runbook (operator decisions 2026-12-29: new GitLab and GitHub
  repositories with cleaned history, old ones archived; module and folder
  renamed):
  1. Stop gitops-reconciler.timer (root).
  2. Merge !189 and this MR in the old project; full mirror bundle backup.
  3. Mirror-clone, `git filter-repo` message callback removing only
     "🤖 Generated with Codebuff" and "Co-Authored-By: Codebuff …" (11
     commits); verify no Codebuff text in any ref.
  4. Create willisivali/prague-infrastructure (public; main protected),
     push; new project runners (tokens straight into SOPS); new project
     access token for the automation (into SOPS).
  5. Create itsivali/prague-infrastructure (description, homepage, topics,
     Pages from Actions); GitLab push mirror over SSH with a GitHub deploy
     key (write).
  6. mv ~/nixos-infrastructure ~/prague-infrastructure; remotes to the new
     repos; re-clone /var/lib/gitops from the new project; start the timer;
     verify deploy, health, API, backups, public status, Pages.
  7. Disable the old mirror, delete the old runners (revokes the runner
     token printed by mistake on 2026-12-29), archive both old repos.

## Issue #166 (!189, open, CI green): ivali flow enhancements

`feature/flow-sync-source-of-truth-pulls-more-types-no-doub`, stacked on
!188 (#165, which superseded !186 after a rebase).

Operator request 2026-12-29 ("enhance the ivali flow cli"), from what broke
while merging #164/#165:

- `ivali flow sync` (flow_sync.go): rebase the feature branch onto the
  source of truth's main and push again with --force-with-lease on the
  commit last pushed; a conflict aborts the rebase, leaves the branch
  unchanged and names the files; refuses main and a dirty tree. Before
  this, a rebased branch could not be pushed (flow push has no force) and
  each conflicting MR had to be replaced by a new one (!185 → !187,
  !186 → !188).
- Pulls (merge, deploy, run) come from sourceRemote: the `gitlab` remote
  when configured, else origin, fast-forward only. origin fetches from the
  lagging GitHub mirror.
- Types: one table (flowTypes) for start, run, the menu and the commit type;
  refactor, chore, test and ci added; an invalid type lists the valid ones.
- commitMessage: a description already starting with a known commit type is
  not prefixed again (no more "docs: docs: …").
- flow push: a non-fast-forward rejection points to `ivali flow sync`.
- Tests RED first (flow_sync_test.go, real git with a lagging mirror and a
  GitLab bare repo; 7 tests). IVALI_FLOW.md documents sync and the types.

## Issue #164 (!187, merged 2026-12-29; !185 superseded): AI tool configuration and wording removed

`docs/remove-ai-tool-configuration-and-wording-opencode-`

Operator request 2026-12-29: remove the Codebuff contributor, rename the
repository and move the history; remove AI mentions, the Kilo and OpenCode
folders. Choices: new repository with cleaned history
(`prague-infrastructure`, old one archived); scope "repo text and config
only" (Claude Code stays installed); only attribution lines are stripped
from old commit messages.

- Removed: .opencode/ (plans, skills; untracked node_modules deleted),
  .kilo/, kilo.jsonc, opencode.json, GEMINI.md, SKILLS.md, package.json
  (@kilocode/cli only), home/environment/ai-cleanup.nix (agy cleanup, done).
- opencode/ (8 operator docs) → docs/handbook/; `ivali docs --codex` →
  `--handbook` writing docs/handbook/modules.md (creates the folder; test
  TestWriteHandbookModules RED first); `ivali ai` and the ai plugin look
  for docs/handbook/README.md, no longer .opencode.
- AGENTS.md → ENGINEERING_CONTRACT.md, addressed to every contributor (no
  tool list, no AI wording; the rules unchanged). AI wording neutralised in
  ARCHITECTURE*.md, ENGINEERING.md, IVALI_FLOW.md, MODULES.md, SUMMARY.md,
  README.md, CONTRIBUTING.md, docs/; DOCS.md regenerated.
- Kept on purpose (installed tools the operator keeps): packages/cli/ai
  (claude-code, opencode, the `ai` wrapper), developer/openhands.nix,
  `ivali ai`, `ivali flow --ai/--implement` and their aliases. This log's
  dated entries are left as written.
- MR 2 (#165, stacked): the dead fallbacks in flow.go (runAITool) and ai.go (routeTask) removed; TestRunAITool_NoKiloOrAgyFallback RED first.
  (test first). Then Phase B, the history move: filter the 11 Codebuff
  commits' "Generated with Codebuff" and "Co-Authored-By: Codebuff" lines
  (git filter-repo, message callback only), push to new GitLab and GitHub
  repositories `prague-infrastructure`, move GitOps (reconciler remote,
  runner, project tokens, mirror, Pages, topics), archive the old ones.

## Issue #163 (!184, merged 2026-12-29): shells showed UTC

`bugfix/timezone-shells-show-utc-because-the-session-sets-`

- home/environment/locale.nix set TZ=Africa/Nairobi in the session without
  TZDIR; glibc cannot find a bare zone name on NixOS (no
  /usr/share/zoneinfo), so it read "Africa" as an abbreviation with no
  offset: shells outside the systemd user manager showed UTC ("Africa,
  +0000"; journal and timedatectl output too). System services were right
  (/etc/localtime): the backup timer fires at 13:00 EAT.
- TZ removed; time.timeZone is the one owner. Check `timezone` (RED: the
  session sets TZ). scripts/notify.sh's TZDIR workaround stays (harmless).
- Running sessions keep the old TZ until the next login (`unset TZ` fixes a
  terminal now).
- 2026-12-28: !183 (bw-tui, #162) merged; the restic item saved to
  Bitwarden ("prague — restic backup (B2)", verified by hash against
  SOPS); backups ran: snapshots 3310ccb5 (1.55 GiB, 709 MiB stored) and
  31d62b32, restore verified, check clean.

## Issue #162 (!183, merged and deployed 2026-12-28, generation 57): bw-tui signs in with the stored credentials

`bugfix/bw-tui-sign-in-with-the-stored-api-key-and-passwor` (from main
after !178–!182 merged and deployed as generation 56, 2026-12-28: Funnel
status live and healthy, Pages 200).

- Causes: bw-tui signed in with email+password (Bitwarden emails a
  new-device code it could not take) and never used the API key in SOPS;
  Shift+S never matched (Bubble Tea reports "S"; the old tests sent the
  text "shift+s"); the stored sign-in needed bitwarden_email, which is
  empty in secrets/bitwarden.yaml and not declared on prague.
- internal/bitwarden/credentials.go: LoadStoredCredentials (BW_CLIENTID_FILE,
  BW_CLIENTSECRET_FILE, BW_MASTER_PASSWORD_FILE, BW_SOPS_EMAIL_FILE;
  unset → the /run/secrets/bitwarden_* defaults, "" → none),
  Client.SignInStored (login --apikey when logged out, then unlock),
  Client.LoginPassword (email+password, optional --method 1 --code;
  ErrVerificationRequired), hintFor. LoginAndUnlock removed.
- internal/bitwarden/connect.go: the connect screen — status card (vault,
  account, stored API key/password), menu (↑↓/Enter or S/E/P/Q), form
  (Tab, Ctrl+P stored password, Esc back), code step, spinner, error +
  hint. home/shell/bitwarden: BW_CLIENTID_FILE/BW_CLIENTSECRET_FILE.
- Tests RED first (connect_test.go, 12 with a fake bw); the two old Shift+S
  tests ported to real key events.
- Not verified against the live vault by the agent (signing in is the
  operator's). Pending after sign-in: save the restic password and B2 key
  to Bitwarden (item "prague — restic backup (B2)"); first backup run
  (`sudo systemctl start restic-backup`, needs root).

## Issue #161 (!182, merged and deployed 2026-12-28, generation 56): off-site backups to Backblaze B2

`feature/off-site-backups-restic-to-backblaze-b2-restore-ve`, stacked on
#160 (merge !178–!181 first).

- B2 (created 2026-12-28 in the operator's account, via the web console):
  private bucket `ivali-prague-restic` (us-east-005, SSE-B2 encryption,
  no Object Lock, lifecycle "keep all versions"; restic deletes what it
  prunes), application key `prague-restic` limited to that bucket, read
  and write, no expiry, no listing of other buckets.
- secrets/restic.yaml: restic_password (48 chars, generated, never
  printed; the operator must keep a copy off the laptop) and restic_b2_env
  (B2_ACCOUNT_ID/B2_ACCOUNT_KEY, entered by the operator: the browser tool
  could not hand the key over without showing it).
- scripts/restic-backup.sh replaces the inline script that exited 0 on
  init failure and only warned on check failure: init only on restic exit
  10, open timeout, backup, restore the probe and cmp, forget --prune
  (7/4/6), check 2%. tests/restic-backup.sh (real restic, local repo, 16
  cases; RED: script missing; a hang found: restic retries an unusable
  backend for minutes, hence BACKUP_OPEN_TIMEOUT).
- recovery/backup.nix: repository/paths/excludes/restoreProbe options;
  rclone mode removed (unused); unit hardened, EnvironmentFile from SOPS,
  wait-online ExecCondition, onFailure → restic-backup-failed (notify);
  timer 13:00 daily, Persistent. prague: b2:ivali-prague-restic:prague.
  Check backup-on-prague (RED first) also fails while a declared key is
  missing from secrets/restic.yaml (sops-nix would fail activation).
- First run after deploy: `sudo systemctl start restic-backup` and watch
  `journalctl -u restic-backup -f` (expect "restore verified").

## Issue #160 (!181): README as it is today

`docs/readme-describe-the-whole-platform-as-it-is-today`, stacked on #159
→ #158 → #157 (merge !178, !179, !180 first).

- README: Highlights table, keywords, project page and live-status badges
  (shields.io dynamic JSON on :10000/status), the API's three listeners
  and roles, the GitOps mechanics (reconciler → gitops-activate → health
  gate → automatic rollback), the tailnet exposure table (443/8443/22000
  Serve, 10000 Funnel). Corrected against prague's config: login greetd
  (not GDM), no Mutter, DNS Blocky, no Alloy/OpenTelemetry/Falco;
  Mokka, not Catppuccin; the roadmap's done control-plane items moved to
  "Done"; backups to B2 still waiting.
- 2026-12-28 operator requests done outside git: tailnet policy saved
  with nodeAttrs funnel for itsivali@outlook.com (via the admin console);
  GitHub Pages source set to GitHub Actions (operator); GitHub/GitLab
  description, homepage (the Pages URL) and 20 topics set; stale
  branches deleted on GitLab, GitHub and locally (merged, or closed with
  their commits in main; !21, !22, !80 closed as stale). Every deleted
  branch is archived in
  ~/.local/share/nixos-infrastructure/stale-branches-2026-12-28.bundle
  (`git fetch <bundle> 'refs/remotes/origin/<branch>:refs/heads/<branch>'`).

## Issue #158 (!179): the project page

`feature/project-site-on-github-pages-with-the-live-public-`, stacked on
#157 (merge !178 first).

- site/: static page (index.html, style.css, status.js, favicon.svg) in the
  portfolio's palette; sections status, architecture, gitops, recovery,
  control, security, observability, stack. No inline script; CSP allows
  connect-src only to https://prague.codlet-trench.ts.net:10000. status.js
  renders with textContent only; anything but a well-formed answer shows
  "offline". Figures on the page (233 Nix files, 69 checks, 500+ Go tests,
  178+ MRs) were counted 2026-12-28; update them by hand.
- .github/workflows/pages.yml deploys site/ from the GitHub mirror on push
  to main (contents: read, pages: write, id-token: write).
- Check `project-site` (RED first: site/index.html missing) runs
  tests/project-site.mjs (page contract + status logic) with the status URL
  derived from prague's config, and checks the workflow publishes site/.
- **Operator steps:** GitHub mirror → Settings → Pages → Source "GitHub
  Actions" (once); then the page is https://itsivali.github.io/nixos-infrastructure/.
  For the live card, allow Funnel in the tailnet policy, then turn on
  ivali.services.webUI.publicStatus.enable on prague (one MR).

## Issue #157 (!178): public read-only status

`feature/public-read-only-status-endpoint-over-tailscale-fu`

Operator request 2026-12-28: a descriptive project page for the portfolio
(https://ivali.netlify.app), with the control plane as a private remote
control. Choices: "Public read-only status, private control"; project page
on GitHub Pages (the public mirror itsivali/nixos-infrastructure); backups
to Backblaze B2 (waits on the operator's bucket and bucket-scoped key).

- internal/api/public.go: PublicHandler, a separate handler on its own
  socket (IVALI_API_PUBLIC_SOCKET): only GET/HEAD /status → {status,
  healthy, generation, commit (7), uptime_seconds, checked_at, checks
  [{name, healthy}]}. No component messages (addresses, paths), no
  identity header, no actions; error → 503 {"status":"unknown"} without
  detail; cached 30 s (one health check per 30 s whatever the visitors);
  CORS * without credentials. Tests RED first (5).
- services/web-ui: `publicStatus.enable` (default false) adds the socket
  and a Funnel mapping on 10000 (443 is the app, 8443 ntfy; Funnel allows
  only 443/8443/10000).
- networking/tailscale-serve.nix: `funnel = true` ran `tailscale serve
--funnel`, a flag tailscale 1.104 does not have; it now runs `tailscale
funnel` (same flags). Check `public-status` (RED first: option missing).
- **Enabled on prague by #159** (policy saved 2026-12-28, nodeAttrs funnel for itsivali@outlook.com only; CapMap shows funnel-ports 443,8443,10000). Before that the node had no `funnel` attribute in the tailnet
  policy (`tailscale status --json` CapMap). A failing Funnel unit would
  fail the deploy's health gate and roll it back, so prague enables
  publicStatus only after the operator adds `nodeAttrs: [{target:
["autogroup:member"], attr: ["funnel"]}]` (or the tag) in the admin
  console. Then the URL is https://prague.codlet-trench.ts.net:10000/status.
- Next: the GitHub Pages project site (site/, Pages workflow on the
  mirror), reading that URL and showing "offline" when it does not answer.

## Issue #156 (!177, merged and deployed 2026-12-28, generation 55): the app's laptop controls

`feature/web-app-laptop-controls-lock-screenshot-reboot-pow`

- Section 05 Laptop: Lock and Screenshot (operator+), Reboot and Power
  off (admin, disabled while a job runs; the API also refuses during a
  deploy). Each through ConfirmDialog with the PIN; the dialogs say the
  consequence (reboot: unreachable until back; power off: stays off).
  Jobs open their live log; a screenshot opens in a viewer with Save.
  api.postBlob for the JPEG; shown as a data: URL (the CSP allows data:
  images, not blob:).
- Tests RED first: api.postBlob (2), App lock / screenshot / reboot
  wording (3); 34 total. Also fixed a <div> inside <p> in Stat (React's
  nesting warning since #150).
- !175/!176 deployed 2026-12-28 as generation 54: IVALI_API_GRIM set,
  pkcheck login1.reboot for ivali = yes.

## Issue #155 (!176, merged and deployed 2026-12-28): grafana and restic "stopped"

`bugfix/services-grafana-and-restic-shown-as-stopped-wrong`, stacked on
#154 (merge !175 first).

- The phone app listed grafana and restic as stopped. NixOS's Grafana unit
  is grafana.service (running); grafana-server.service does not exist.
  prague has no restic-backup.timer: fleet.backup (recovery/backup.nix) is
  not enabled, so no backup has ever run.
- Fix: GET /api/v1/services skips not-found units (as health/drift since
  #142) and Status uses the stubbable runner; grafana.service in the view
  list, health's critical list, the restart allowlist and
  restartableUnits. Tests: TestServiceManagerList_OnlyTheHostsUnits RED →
  GREEN; api-polkit fails on grafana-server.service / a non-restartable
  enabled Grafana (RED → GREEN). Fixture renames in health_test and
  server_test.
- Left: internal/services/impl (SystemHealthChecker) is used only by its
  tests and still names grafana-server — dead code to remove.
- Operator decisions 2026-12-28: backups to a cloud bucket (B2/S3); a
  public read-only status page with all control kept on the tailnet; a
  descriptive project page on GitHub Pages, linked from the portfolio.

## Issue #154 (!175, merged and deployed 2026-12-28): laptop actions (C), backend

`feature/laptop-actions-lock-reboot-power-off-and-screensho`

- POST /api/v1/laptop/lock (operator), /screenshot (operator), /reboot and
  /poweroff (admin); PIN on the tailnet like every mutation. Lock, reboot,
  power off are jobs (kinds lock/reboot/poweroff); reboot and power off
  answer 409 while /run/deploy.lock is held (lockHeld). Screenshot returns
  image/jpeg directly, Cache-Control no-store, audited, never stored; 503
  without a graphical session.
- operations.Laptop (internal/operations/laptop.go): lock = loginctl
  show-user <uid> -p Display → loginctl lock-session (logind allows the
  session owner; Caelestia's lock follows logind's Lock signal); reboot /
  poweroff = systemctl (inhibitors respected); screenshot = grim -t jpeg
  -q 75 - with WAYLAND_DISPLAY/XDG_RUNTIME_DIR of /run/user/<uid>.
  Verified: grim under the unit's sandbox settings returns a JPEG.
- Nix: polkit rule adds login1 reboot/power-off (+ multiple-sessions) for
  ivali, never *-ignore-inhibit; IVALI_API_GRIM. Check api-polkit
  extended (RED: no grim; GREEN, 21 cases). openapi.yaml lists the routes.
- Tests RED first: operations laptop (6), api laptop (5), route roles.
- Not yet: the web app's Laptop section; lock/reboot not exercised on the
  real desktop (would lock or reboot the operator's laptop).

## Issue #153 (!174, merged and deployed 2026-12-28): one dropped ping failed the gate

`bugfix/health-one-dropped-ping-fails-the-post-deploy-gate`, stacked on
#152 (merge !173 first).

- check_network's ping and dig now try NETWORK_ATTEMPTS (3) times,
  NETWORK_RETRY_DELAY (2 s) apart, via retry_probe. Also fixes a latent
  abort: a failing dig ended the script under set -e instead of recording
  the dns check. tests/deployment-health-network.sh (check
  deployment-health-network): RED (one dropped ping failed; dns aborted),
  GREEN (8). Live: ping passes on prague.

## Issue #152 (!173, merged and deployed 2026-12-28): automatic rollback always runs

`bugfix/rollback-the-reconcilers-automatic-rollback-cannot`

Operator rule (2026-12-28): when the health gate says roll back, it rolls
back automatically; there must never be a manual rollback.

- 2026-12-28 15:05 UTC: the #151 deploy's strict gate failed on one ping;
  the reconciler (ivali) ran rollback.sh, which died on
  `exec 9>/run/rollback.lock` (root-only /run): no rollback, "manual
  recovery" alert. Its cooldown could also skip a second failed deploy's
  rollback, and ivali could not write the record in the root-owned
  /var/lib/deployment-health.
- Fix: lock and cooldown record in GITOPS_ACTIVATE_DIR
  (/var/lib/gitops-activate, ivali-owned, root writes too); lock opened
  read-only (flock needs no write); record replaced via temp + mv. An
  explicit ROLLBACK_TARGET (the reconciler's exact previous system) skips
  the cooldown; the implicit rollback-on-failure path keeps it.
  rollback-on-failure gets the dir in ReadWritePaths.
- tests/rollback-unprivileged.sh (check rollback-unprivileged): rollback.sh
  run unprivileged against a fake gitops-activate. RED (died on the lock),
  GREEN (10 checks).
- A failed commit is retried on the next reconcile (deployed_sha only
  counts complete/staged), so a persistently bad commit deploys and rolls
  back every cycle until a new commit; a transient failure heals itself.
- The strict gate's single ping: #153.

## Issue #151 (!172, merged and deployed 2026-12-28): the app's own origin refused

`bugfix/web-app-assets-and-actions-refused-as-origin-not-a`

- After #150 deployed, the phone showed a blank page: the module script
  and stylesheet got 403. Vite marks both crossorigin, so the browser
  sends Origin (it does on every POST too); the API's CORS guard only
  knew http://127.0.0.1:8080 and answered "origin not allowed".
  Reproduced with curl -H "Origin: https://prague.codlet-trench.ts.net".
- Fix: IVALI_API_ALLOWED_ORIGINS (ivali api) set by services/web-ui to
  https://<hostName>.<ivali.tailscale.tailnetDomain> when tailscaleServe.
  Check web-ui-origin (RED: unset; GREEN). Go contract test
  TestWeb_TheAppsOwnOriginOnTheTailnet: the app's asset and a PIN deploy
  with its Origin succeed, another origin is 403.
- index.html: mobile-web-app-capable replaces the deprecated apple tag.

## Issue #150 (!171, merged and deployed 2026-12-28): the phone web app (B2)

`feature/web-app-the-phone-control-plane-ui-react-shadcnui`, stacked on
#149's commit (merge !170 first).

- services/web-ui/app/: Vite + React 19 + TypeScript 5.9 + Tailwind 4 with
  shadcn/ui primitives (Button, Card, Badge, Dialog, Skeleton; Radix),
  lucide icons, fonts bundled from @fontsource (the API's CSP allows only
  same-origin fonts). Portfolio tokens in src/index.css (@theme).
- One page, phone-first: 01 verdict (summarize: health, then drift, then
  stopped services) and stats; 02 deploy/rollback, generations ("Return"
  to one), history; 03 health components and drift; 04 services with
  restart (operator+); 05 jobs. Every mutation goes through ConfirmDialog
  (PIN, wrong/locked/conflict explained) and opens the job's live log
  (JobLog: GET /jobs/{id} + SSE job.log/job.updated). Reads poll while
  visible (usePoll). 401 → "not an operator" page.
- Tests (vitest, jsdom): api client, status helpers, usePoll,
  ConfirmDialog, JobLog, App flow — 29. RED first for each; one regression
  found in Chrome: current Chrome's scrollIntoView returns a Promise, so an
  expression-bodied effect blanked the page (JobLog test now stubs that).
- Nix: services/web-ui/app/package.nix (buildNpmPackage; build = tsc +
  vite, check = vitest); ivali.services.webUI.webApp defaults to it when
  tailscaleServe is on. Check web-ui-app (RED: webApp null; GREEN).
- Visual check: against a scratch mock API in Chrome (desktop width; the
  PIN dialog's wrong-PIN state). The phone-width and on-device check is
  still to do after deploy: https://prague.codlet-trench.ts.net/.
- Not done here: C (laptop actions). Root package.json still lists
  @kilocode/cli (left over from #146).

## In progress — this branch (issue #149): two health warnings as root

`bugfix/deployment-health-gitops-repo-and-flake-eval-alway`

deployment-health.service (root, ProtectHome, ProtectSystem=strict) warned
on two checks every run; both pass as ivali.

- gitops-repo probed the reconciler's SSH remote, but the unit has no ssh
  and cannot see ivali's deploy key. The repo is public: the probe now
  asks it over anonymous HTTPS (gitops_probe_url, GIT_TERMINAL_PROMPT=0).
  tests/deployment-health-gitops.sh (check deployment-health-gitops): RED
  (the SSH URL was probed), GREEN; the live HTTPS probe passes.
- flake-eval: reproduced as ivali on a root-owned repo: Nix's libgit2
  refuses it ("not owned by current user"). A safe.directory in
  ~/.gitconfig fixes it; GIT_CONFIG_* variables do not. The unit's HOME
  now links a store gitconfig trusting /var/lib/gitops (tmpfiles L+), and
  nix uses the daemon (NIX_REMOTE=daemon; the store is read-only there).
  Check deployment-health-git-trust: RED (no rule), GREEN.
- Not verified as root yet: confirm both pass in last-results.json after
  GitOps deploys it.

## Issue #147 (!169, merged 2026-12-28): the tailnet policy

- 2026-12-28: the phone's ntfy app timed out. tailscaled on prague logged
  `Drop: TCP{100.120.252.65 > 100.73.12.80:8443} no rules matched` and
  `flow TCP … > 100.120.252.65:22000 rejected due to acl`: the live policy
  (admin console) let itsivali@outlook.com reach tag:personal, tag:infra
  and the internet, but prague and the phone are untagged. This also
  explains why tailnet Syncthing never connected (#136/#137).
- Operator saved a rule: src itsivali@outlook.com → dst
  itsivali@outlook.com:443,8443,22000, plus a policy test (accept prague
  100.73.12.80 on 443/8443/22000, deny 22/8080). Verified: no drops after
  10:38:58Z; the phone subscribed and received a test push.
- security/tailscale-policy.hujson never matched the live policy (it used
  an undefined group:admin, which Tailscale would reject) and nothing
  applies it (enablePolicy off, no API key). It now mirrors the saved
  policy. Check `tailscale-policy` (tests/tailscale-policy.py; RED: no
  rule, no tests, undefined group; GREEN; hujsonfmt parses it).

## Issue #148 (!168, merged 2026-12-28): CI runner lost git (regression from #146)

- After !166 deployed, every CI job failed in get_sources: `bash: git:
command not found` (the shell executor found git only in the system
  profile; #146 made git Home Manager only). !167's pipeline is the first
  victim. Same cause, silent: notify.sh's alert panel falls back from
  /run/current-system/sw/bin/fastfetch to uname.
- Fix: git and fastfetch back in the catalog system-wide
  (packages/cli/git.nix, monitoring.nix); Home Manager keeps their config
  with programs.{git,fastfetch}.package = null (still one install each);
  the runner declares git itself (services.gitlab-runner.extraPackages).
- Checks: ci-runner-tools (RED: git not on the runner's PATH) and
  app-catalog's new rule: git and fastfetch must be system-wide (RED: both
  Home Manager only). The #146 check verified "installed somewhere", not
  "reachable by the users that need it": that gap is what let this through.
- Landed (operator's choice): prague switched once to !168's build with
  `sudo nixos-rebuild switch --flake .#prague` (generation 49; 48 is the
  rollback), then !168's pipeline was retried, passed and merged normally.

## Issue #146 (!166, merged and deployed 2026-12-28): the app catalog

`architecture/app-catalog-every-gui-and-terminal-app-in-packa` (rebased onto
main after !164 merged)

- Operator request 2026-12-28: every GUI and terminal app in one place,
  grouped GUI / CLI with category folders; duplicates removed; Antigravity
  and Kilo Code removed ("I don't use them anymore"). Operator choices:
  layout packages/gui/<cat>.nix + packages/cli/<cat>.nix + cli/developer/,
  cli/ai/; service tools stay with their service.
- packages/default.nix: options ivali.apps.{gui,cli} (installed once,
  system-wide) and ivali.apps.homeManaged (names of apps whose Home
  Manager module installs and configures them: firefox, zed-editor, bat,
  eza, fzf, zoxide, starship, direnv, btop, fastfetch, git, git-lfs).
  Moved: developer/{go,node,python,kotlin,nix,devops,ai-fallback}.nix,
  cloud CLIs, desktop/common/packages.nix, the home/desktop apps,
  home/shell/bitwarden's tools, home/git/packages.nix, packages/{cli,
  desktop,system,user}. Removed: developer/{kilocode,antigravity,
  languages}.nix, prague's enables and its FHS cache. ivali.devops and
  ivali.dev.aiFallback keep their names (now owned by shared.packages);
  the ai wrapper tries opencode then claude.
- `secrets.nix` is git-ignored (`*secret*`): the category is
  encryption.nix.
- Check `app-catalog`: installed set (system and ivali's home.packages) ==
  tests/app-catalog-baseline.txt (agy, kilo removed deliberately); no app
  both system-wide and per-user except 5 NixOS/HM base-module ones; every
  homeManaged name really comes from Home Manager. On main: 48 apps
  installed twice.
- Closure: main 25.55 GiB -> 21.29 GiB. Besides Antigravity/Kilo, the
  `gitlab` package (the GitLab server, no binaries) dropped out: it was
  only kept by Home Manager's profile; system-wide it links nothing. The
  operator confirmed it was a mistake for glab (installed): removed from
  packages/cli/git.nix and the baseline.
- architecture/domains.yaml: shared.packages lists the catalog; developer
  keeps databases, aliases, shell, openhands. README tree; DOCS.md
  regenerated (ivali docs).
- Go: internal/commands/flow.go's AI fallback still names kilo and agy
  (runAITool); they are simply absent now. Not changed here.

## Issue #145 (!164, merged 2026-12-28): tailnet identity, PIN, web app serving (B1)

- internal/api/tailnet.go: TailnetHandler (the routes, caller from
  Tailscale Serve's Tailscale-User-Login matched to an operator's
  TailscaleLogin, case-insensitive; unknown → 401 audited); on that socket
  a mutation needs X-Ivali-PIN (bcrypt) instead of a signature, role
  first; 5 wrong in a row → 429 pin_locked for 15 min; a right PIN resets.
  listenTailnet: stale socket removed, mode 0600. The header on the
  loopback port is ignored.
- internal/api/web.go: WebDir served at / (GET/HEAD outside /api),
  index.html for app routes, 404 for missing /assets/*, immutable cache for
  assets, CSP default-src 'self' + nosniff/no-referrer/DENY. No WebDir: the
  JSON 404 as before.
- ivali api: IVALI_API_TAILNET_SOCKET, IVALI_API_PIN_HASH_FILE,
  IVALI_API_WEB_DIR; manifest key tailscale_login.
- services/web-ui: operators.<n>.tailscaleLogin, pinHashSecret
  (api_pin_hash in secrets/web-ui-pin.yaml, 0400 ivali), webApp (package,
  null until B2), RuntimeDirectory operations-web-ui 0700, socket
  /run/operations-web-ui/tailnet.sock; Serve targets unix:<socket>;
  networking/tailscale-serve.nix health-checks unix targets with
  curl --unix-socket. prague: ivali.tailscaleLogin = itsivali@outlook.com.
- secrets/web-ui-pin.yaml: the operator's PIN (chosen in the session, not
  recorded here) as a bcrypt hash, generated and encrypted by the agent on
  the operator's request (never printed; plaintext shredded).
- Tests: v1_tailnet_test.go (9), web_test.go (6), TestLoadOperators_
  TailscaleLogin. Checks api-on-prague (socket, runtime dir 0700, PIN
  secret, Serve target and health probe, ivali's login; replaces the
  loopback-target assertions: the requirement changed) and api-operators
  (tailscale_login in the manifest). RED first for each.
- After deploy: https://prague.codlet-trench.ts.net/api/v1/me from the
  phone (Tailscale on) returns ivali/admin without a token; POST without
  the PIN → 401.

## Issue #144 (!163, merged and deployed 2026-12-28): push alerts through ntfy

`feature/push-alerts-to-the-phone-through-a-self-hosted-ntf`

- scripts/notify.sh `send_push`: after the email, POST the alert to
  /etc/ivali/ntfy's url/topic with the token from
  /run/secrets/ntfy_publish_token in a 0600 header file (never argv);
  Priority 5/4/3 and Tags from `severity`; system curl fallback for narrow
  unit PATHs (as sendmail, #108); every failure non-fatal.
- services/ntfy (ivali.services.ntfy, enabled in hosts/prague/profile.nix):
  ntfy-sh on 127.0.0.1:2586, base-url https://prague.codlet-trench.ts.net:8443
  (Tailscale Serve), deny-all, auth-access ivali:prague:rw,
  upstream-base-url https://ntfy.sh, NTFY_AUTH_USERS/NTFY_AUTH_TOKENS from
  the sops template ntfy.env (secrets/ntfy.yaml: ntfy_ivali_hash,
  ntfy_publish_token).
- Checks: `notify-push` (17; RED 9 against main's notify.sh), `ntfy`
  (RED: not enabled). notify-recipient and notify-banner still pass.
- secrets/ntfy.yaml (2026-12-28): the operator asked the agent to generate
  the values. The phone login password is the operator's choice (told in
  the session, not recorded here); its bcrypt hash and a generated publish
  token were encrypted with `sops --encrypt --filename-override
secrets/ntfy.yaml` (values never printed); the plaintext was shredded,
  including a leftover sops temp file from the operator's first attempt.
  The private age key is not on this account: the file cannot be
  decrypted here, so changing a value means regenerating both.
- After deploy: the phone's ntfy app adds server
  https://prague.codlet-trench.ts.net:8443, user ivali, topic prague.

## Issue #143 (!162, merged 2026-12-27): the overview on cd

`feature/a-pretty-accurate-overview-when-you-cd-into-the-re` (stacked on
!161, which is stacked on !160: merge !160, !161, then this)

- Operator choice 2026-12-27: the "Cards" layout. New `ivali overview`
  (internal/overview: Collect + Render; internal/commands/overview.go);
  the cd hook (home/shell/core/startup/15-cd-dashboard.nix) runs it
  instead of `ivali status`. `ivali status` is unchanged (its integration
  tests pin the inventory output: Modules, Domains, Repository Status).
- Reads local state only: last-deploy.json / history / desired.json,
  /var/lib/deployment-health/last-results.json (readable after #141),
  one `systemctl show` for operations.CriticalServices() (units the host
  does not define are left out), `git status --porcelain=v2 --branch`,
  /proc, statfs (df's formula). 115 ms on prague (status: 321 ms).
- Header: host, OS, generation, uptime; health pill (healthy / N failing
  with names / unknown, stale > 30 min in yellow); sync pill (in sync,
  behind main, staged, last deploy failed). Cards: Deploy, Services,
  Workspace, System; two columns from 100 columns, max 112.
- Tests: collect_test.go (9), render_test.go (golden 80 and 120, every
  line fits 60–200 columns, column switch, 10 states, NO_COLOR), command
  tests (colour, width), TestIntegrationOverview (real binary, every card,
  no escape codes, < 2 s). Check `overview-on-cd`: the hook runs it, and
  every colour constant equals theme/mokka/colors.nix (mutation-tested).
  The width test caught a header one column too wide.

## Issue #142 (!161): drift's critical services

- drift.checkServiceDrift had its own list and flagged every listed unit
  not active, so grafana-server.service (not on prague) made overall_drift
  always true (ivali drift, GET /api/v1/drift).
- Now one list, `criticalServices` (operations/health.go), for health and
  drift; both skip units this host does not define (`unitDefined`: systemd
  LoadState not-found; a failing systemctl counts as defined so it is not
  hidden). Drift's runner is injectable like health's.
- Tests: drift_units_test.go (3; behavioural RED: grafana reported, the
  inactive sshd missed, health's list not used). Health tests unchanged and
  passing. Live, read-only: this branch's `ivali drift` on prague →
  services_drift false, overall_drift false (was true).
- Not changed: serviceManager.List (services.go) keeps its own wider list
  (it also lists timers, for display); unify later if the TUI needs it.

## Issue #141 (!160): health results readable

- /var/lib/deployment-health/last-results.json and history/ were 0600/0700
  root (deployment-health.service UMask=0077): no operator tool could read
  them. The reconciler's gate (same script, as ivali) printed "line 473:
  …: Permission denied" on every deploy.
- write_results: results dir overridable (DEPLOYMENT_HEALTH_RESULTS_DIR,
  for tests); skips quietly when the directory is not writable; files
  0644, directories 0755 (check names, states, messages; no secrets). The
  health domain stays the only writer.
- Check `deployment-health-results` (7; RED 4; the writability guard
  mutation-tested). `deployment-health-rebuild` still passes.
- After deploy: the files become 0644 on the next timer run (≤ 5 min).

## Issue #140 (!159, merged 2026-12-26): the GitHub mirror stalled on a fake token

Mirror back in sync (55df54c, then 50d2f9d synced on its own).

- GitLab is canonical; GitHub (public, github.com/itsivali/
  nixos-infrastructure) is only a push mirror (GitLab remote mirror
  4081380). It last succeeded 2026-12-24 11:59; every update since failed
  ("RST_STREAM"). Cause, confirmed by one direct push of gitlab/main
  (fast-forward, operator-approved): GH013 push protection, "GitLab Access
  Token" at tests/gitops-remote.sh:36 in 801e002 (#120), a fake
  `glpat-` + 20-character fixture. No other commit matched.
- Operator decision 2026-12-26: allow that one secret on GitHub ("used in
  tests") through the unblock URL; push protection stays on. Then retry the
  mirror (GitLab: Settings → Repository → Mirroring, or the API).
- This branch: the fixture is built at runtime; check `no-token-literals`
  fails on any GitLab/GitHub token-shaped literal in the tree, printing
  file names only (RED: tests/gitops-remote.sh; GREEN). Other glpat
  fixtures are not 20 characters long and were never blocked.

## Issue #139 (!158, merged 2026-12-26): LocalSend starts at login

- Operator request 2026-12-26. Home Manager user service `localsend`
  (home/desktop): `localsend_app --hidden` (the tray, no window), wanted by
  and PartOf graphical-session.target, Restart=on-failure; only when the
  host enables programs.localsend (read through osConfig).
- Check `localsend`: the unit exists, starts with and stops with the
  session, runs the installed package, `--hidden` (RED: no unit; the
  `--hidden` assertion mutation-tested; GREEN).
- Trial in the live session (transient user unit, stopped after 8 s):
  active, 53317 tcp+udp listening, tray icon, no window; a startup
  warning from its TrayHelper (LateInitializationError) did not stop it.
- After deploy: `systemctl --user status localsend` active after the
  next login (Home Manager starts it on activation too).

## Issue #138 (!157, merged and deployed 2026-12-26): the phone's Syncthing ID was stale

- The operator read the phone's own ID in Möbius (2026-12-26):
  Q6RUTZA-36MLPVI-72K5U23-EVG74E6-4HO6W6U-VDZZTF6-ETZ7UXQ-F57ZYA2. Prague
  declared GPR4LQE… (ef975c0), so it could never accept the phone, on any
  network. The `phone` device's id is now Q6RUTZA…; the folders refer to
  it by name, so sharing is unchanged.
- Check `syncthing`: asserts the phone's ID (RED, GREEN).
- After deploy: with Möbius open on home Wi-Fi, prague shows the phone
  connected (GET /rest/system/connections).

## Issue #137 (!156, merged and deployed 2026-12-26): Syncthing over home Wi-Fi

- Operator decision 2026-12-26: the phone syncs on home Wi-Fi with
  Tailscale off. wlp2s0 opens 22000/tcp (sync), 22000/udp (QUIC) and
  21027/udp (local discovery), beside LocalSend's 53317. The GUI (8384)
  stays tailnet-only; relays and NAT stay off.
- Why it never connected on the LAN: the phone (192.168.100.24) found
  prague at 192.168.100.26:22000, which the firewall dropped (22000 was
  tailscale0-only). The phone dialling prague over the tailnet also never
  reached Syncthing (no connection, no pending device); not yet explained:
  the tailnet ACL is unreadable without root, refused connections are not
  logged. The phone's real ID turned out to be Q6RUTZA… (#138).
- Check `syncthing`: the three ports on wlp2s0, never 8384 there, local
  discovery not disabled (RED: three failures; GREEN).

## Issue #136 (!155): Syncthing dials the phone by name

- The operator re-paired the phone (2026-12-26); it still did not connect.
  Its Tailscale had been offline 67 days and came back as a new node
  address (100.123.158.47 → 100.120.252.65); prague dialled the pinned old
  IP. Relays are off and 22000 is tailnet-only, so nothing else reached it.
- Fix: the phone's addresses are `tcp://` and `quic://`
  iphone183.codlet-trench.ts.net:22000 (+ dynamic). Verified the stub
  resolver Syncthing uses (127.0.0.53) answers it with the current IP.
- Check `syncthing`: dialled at the MagicDNS name and never at a raw
  100.x IP (RED: both failures; GREEN).

## Issue #135 (!154, merged and deployed 2026-12-26, generation 40): finding 13, the API's repo-derived state

- Was: drift's desired commit = `git fetch` + `rev-parse origin/main` in
  REPO_DIR (the operator's working copy), deployed = last-deploy.json's
  commit even when that deploy failed (else working-copy HEAD); health
  `git_commit` and Status() without a record = working-copy HEAD.
- Now: the reconciler publishes the branch head it fetched each run
  (`gitops_write_desired` → /var/lib/deployment/desired.json, atomic,
  0644). operations/deployed_state.go reads desired.json and the deployed
  commit = the newest complete or staged deploy (last-deploy.json, else
  history/). No git runs in drift, health or status; NewDriftService() and
  NewHealthService() no longer take a repository. StateStaged added.
  `ivali drift` uses the same service.
- Tests: deployed_state_test.go (6; behavioural RED on 3: desired empty,
  failed deploy counted as deployed, health commit from git); check
  `gitops-desired` (8; RED: no function). Existing reconciler checks
  unchanged and passing. The old drift tests only test a mock.
- After deploy: desired.json appears on the reconciler's next run;
  `ivali drift` and GET /api/v1/drift report it.

## Issue #134 (!147, merged 2026-12-26): API MR 6, each operator signs its own mutations

- Operator decision 2026-12-26: per-operator signing for deploy and
  rollback (and restarts). Each operator/admin has a signing key
  (`ivali.services.webUI.operators.<name>.signingKeySecret`, api_*) that
  is never sent; POSTs are verified with the caller's own key
  (requireSignature, after requireAuth and requireRole: `guard`). Another
  operator's key, the old shared secret or the bearer token → 401, audited
  with the operator's name. A leaked token alone can no longer mutate.
- The shared HMAC secret is gone (Config.HMACSecret, IVALI_API_HMAC_FILE,
  IVALI_API_HMAC_TOKEN). `ivali` keeps signing with the same secret
  (`api_hmac_secret` is now its signingKeySecret), so no new secret is
  needed to deploy this.
- Validation (Start and Nix assertions): operator/admin need a key; key ≥
  32 characters, equal to no token, not shared across operators (rotation
  entries of one operator share it). Viewers have none.
- Tests: v1_signing_test.go (own key 202; another's key 401 + audit, no
  job; token or unsigned 401; role first 403; key validation); roles/jobs/
  server tests moved to per-operator keys with every assertion kept
  (TestValidateOperators: admins now carry keys so each bad case still
  fails for its own reason); TestLoadOperators (signing_key_file);
  `api-operators` (ivali's signing_key_file = api_hmac_secret, viewer none,
  no shared secret; RED first); assertions exercised with bad inputs.

## Issue #128 (!141, merged and deployed 2026-12-24): Tailscale Serve unit syntax

- !140 (#127) deployed 2026-12-24 23:02 (+03:00): operations-web-ui is
  active and answers http://127.0.0.1:8080/api/v1/health 200. Remaining
  failure: tailscale-serve-web-ui ran `tailscale serve --bg --https=443 /
http://127.0.0.1:8080` → "Error: invalid argument format" (tailscale
  1.104 takes the path as `--set-path`), so switch-to-configuration
  exited 4 and the reconciler still records the deploy failed.
  networking/tailscale-serve.nix also removed mappings with `--remove`,
  which does not exist (errors hidden by `|| true`).
- Fix: `tailscale serve --bg --https=<port> --set-path=<path> <target>`;
  removal `tailscale serve --https=<port> --set-path=<path> off`.
- Check `api-on-prague`: the generated start/stop scripts use that syntax
  and no --remove (RED: 3 failures; GREEN).
- Verified against the installed CLI as ivali (not the tailscale operator,
  so nothing applied): old form → "invalid argument format"; new form →
  parsed, "Access denied" (the unit runs as root); `off` → "handler does
  not exist" (tolerated). `tailscale serve status` unchanged.

## Issue #127 (!140, merged and deployed 2026-12-24): the API could not exec under its AppArmor profile

- !139 (#126) deployed 2026-12-24 22:17 (+03:00): the namespace error is
  gone; the unit then died at once: `coreutils/bin/env: Operation not
permitted` (126). Under NoNewPrivileges AppArmor refuses every exec
  transition, and the ivali-api profile runs every tool it needs
  (systemctl, journalctl, git, nix, rollback.sh, here env) through `ux`.
  The profile can never have worked in this unit. Reproduced exactly:
  `setpriv --no-new-privs aa-exec -p ivali-api -- sh -c env…` fails; either
  alone works. (My #126 test ran aa-exec without NNP, so it missed this.)
- Operator decision 2026-12-24: detach the profile. The unit keeps
  NoNewPrivileges and the systemd sandbox; `InaccessiblePaths=-~/.ssh
-~/.gnupg` keeps the profile's one protection beyond them. Nothing
  enforced before is lost (the unit never ran). Rejected: dropping
  NoNewPrivileges (ivali has NOPASSWD sudo for nixos-rebuild). Follow-up:
  an ix-based profile, tested under NNP.
- Check `api-on-prague`: the API cannot read ~/.ssh or ~/.gnupg (RED), and
  at build a unit with NNP must not be attached to a profile with
  ux/px/cx rules (the current profile matches 3 such lines, so it would
  fail). The "confined by ivali-api" assertion is replaced by these, per
  the decision.
- Verified on prague: the deployed binary in a transient user unit with
  NoNewPrivileges=yes, the unit's SystemCallFilter and
  RestrictAddressFamilies: starts, /api/v1/health 200 (its checks exec
  systemctl and tailscale), unauthenticated /status 401.

## Issue #126 (!139, merged and deployed 2026-12-24): ReadWritePaths

- !138 deployed by GitOps 2026-12-24 21:48 (+03:00), `switch`, generation
  32, now running. switch-to-configuration exited 4: operations-web-ui
  failed at NAMESPACE (226) — "Failed to set up mount namespacing:
  /var/lib/observability: No such file or directory". ReadWritePaths
  listed /var/lib/observability and /var/lib/tailscale-metrics (state
  directories of units that do not run on prague) without "-". A
  long-standing module bug, never hit while the API was disabled.
  tailscale-serve-web-ui failed with it; gitops-reconciler recorded the
  deploy failed (last-deploy.json state failed, commit null), so every
  timer run retries the same commit and fails the same way (and mails)
  until this merges. deployment-health passed; no rollback.
- Fix: those two are optional ("-"); /var/lib/deployment/audit removed
  (inside /var/lib/deployment, the unit's StateDirectory). Regression
  assertion in `api-on-prague`: every ReadWritePaths entry without "-"
  must be /tmp, the unit's StateDirectory or a tmpfiles path (RED: it named
  exactly these three; GREEN).
- Verified on the running generation 32 (read-only; the API answered only
  GET /api/v1/health and an unauthenticated 401): the deployed `ivali`
  under `aa-exec -p ivali-api` runs as `ivali-api (enforce)`, reads
  /run/secrets/api_token and api_hmac_secret (0400 ivali), passes operator
  validation (so api_token is ≥ 32 characters), creates its job directory
  and serves /health 200. Not covered by that run: writing
  /var/lib/ivali-api (created by systemd at start).
- Tailnet HTTPS certificates enabled by the operator 2026-12-24
  (CertDomains = prague.codlet-trench.ts.net).

## API MR 5 (issue #125, !138, merged 2026-12-24): the API on prague behind Tailscale

- hosts/prague/profile.nix enables `ivali.services.webUI` (127.0.0.1:8080,
  tailscaleServe): `tailscale-serve-web-ui` serves it at
  https://prague.codlet-trench.ts.net/ (443, no Funnel, no open port).
  GitOps deploys it once merged.
- Found while preparing, fixed here (each would have broken the first
  deploy or was unsafe):
  - AppArmor (enforcing on prague): the `ivali-api` profile could not read
    /run/secrets (operator tokens, HMAC secret) or write
    /var/lib/ivali-api (job store), so the API could not start, the
    health gate (operations-web-ui inactive = fail) would roll the deploy
    back. Profile now: `/run/secrets.d/*/api_* r`,
    `/var/lib/ivali-api/{,**} rwk`, `/nix/store/*-scripts/rollback.sh ux`.
    Operator token secrets must be named `api_*` (option type).
  - Rollback ran `${REPO_DIR}/scripts/rollback.sh`, i.e. the operator's
    working copy in /home (uncommitted edits would run on an API call;
    and the profile gives the repo no exec, so it failed anyway). Now
    `IVALI_API_ROLLBACK_SCRIPT` = the packaged `${../../scripts}/rollback.sh`
    (SetRollbackScript; empty keeps the repo's, for local dev).
  - Prometheus scraped job `ivali-api` at :8080/metrics, which does not
    exist (404 → a permanently down target). Removed; no alert used it.
- Check `api-on-prague` (prague as deployed, no extendModules): enabled,
  loopback, no firewall port, Serve without Funnel targeting loopback,
  packaged rollback script, no ivali-api scrape, unit confined by
  ivali-api, api_* secrets; at build: the profile rules present and
  `apparmor_parser --skip-kernel-load` accepts it (a broken copy is
  rejected, exit 1). RED on main (4 failures), GREEN here. Go:
  TestRollbackRunsTheConfiguredScript (RED: no SetRollbackScript).
- Not verifiable before deploy: the new profile in the kernel (loading
  needs root). If the API still cannot start, the health gate rolls the
  deploy back (safe, noisy). After deploy: `systemctl status
operations-web-ui tailscale-serve-web-ui`, `journalctl -k | grep
'apparmor="DENIED".*ivali-api'`, `curl -s
https://prague.codlet-trench.ts.net/api/v1/health` from a tailnet device.
- Operator prerequisites (1 verified 2026-12-24 under #126):
  1. `api_token` in secrets/web-ui.yaml must be ≥ 32 characters (the API
     refuses shorter); I cannot read it. Length only:
     `sops -d --extract '["api_token"]' secrets/web-ui.yaml | tr -d '\n' | wc -c`.
  2. HTTPS certificates enabled for the tailnet (admin console → DNS):
     `tailscale status --json` shows no CertDomains, and `tailscale serve
--https=443` needs them. Without it the Serve unit fails (system
     degraded = warn, not a rollback) and the API stays loopback-only.
- Finding 13 (fixed in #135): the API's repo-derived data (health
  `git_commit`, drift) comes from REPO_DIR = the operator's working copy,
  not the deployed GitOps checkout; drift's `git fetch` there fails under
  ProtectHome=read-only. Pointing it at /var/lib/gitops instead would let
  the API write the reconciler's private checkout (fetch). Needs a
  read-only design (e.g. the deployed commit from last-deploy.json).

## API MR 4 (issue #123, !136, merged 2026-12-24): operator identity + roles

- Every caller is a named operator with its own bearer token and a role
  (internal/api/auth.go): `viewer` reads state, jobs and events;
  `operator` also restarts allowlisted units and reads the audit log;
  `admin` also deploys and rolls back. The minimum role is the `Role`
  column of `v1Routes` (the single policy source); `requireAuth`
  authenticates and attaches the caller, `requireRole` authorizes: below
  the minimum → 403 `forbidden`, audited ("forbidden: <name> (<role>)
  needs <role>"), nothing started. Tokens compared in constant time
  against every entry.
- The operator's name is the actor of jobs, audit submissions,
  DeployOpts/RollbackOpts and `job.updated` events (metadata `actor`), no
  longer the constant "api". `GET /api/v1/me` → `{name, role}`.
- Start refuses an invalid set (validateOperators): none configured
  (unless --insecure), names not `^[a-z][a-z0-9_-]{0,31}$`, tokens under
  32 characters, a token shared by two entries, one name with two roles.
  Rotation = two entries, same name and role. Errors never quote a token.
- `ivali api` reads `IVALI_API_OPERATORS_FILE` (JSON `[{name, role,
token_file}]`, strict); the single shared IVALI_API_TOKEN /
  IVALI_API_TOKEN_FILE / /run/secrets/api_token path and the server's
  secondary token are gone (the API was never enabled on prague and has no
  clients yet, so no compatibility path).
- Nix: `ivali.services.webUI.operators.<name> = { role; tokenSecret; }`;
  `ivali` (admin, `api_token`, the existing secret) is always present via
  mkDefault, so enabling needs no new secret. Each tokenSecret becomes a
  0400 ivali-owned SOPS secret from secrets/web-ui.yaml; the manifest
  (store, no secrets) lists paths only. Assertions: ≥1 operator, names,
  no token named api_hmac_secret.
- Unchanged by decision: the HMAC signing secret stays shared. Identity
  comes from the token; the signature binds the request. Whether to key
  signatures per operator (a browser GUI would otherwise need the shared
  secret) is a design question for the GUI MR.
- openapi.yaml: `x-ivali-role` on every operation, 403 on operator/admin
  routes, /me, Identity schema; `TestRoles_OpenAPIDocumentsThePolicy`
  checks both against the route table. Validated with
  openapi-spec-validator.
- Tests: v1_roles_test.go (policy table, every route × every role,
  forbidden audited with no job, actor propagation incl. events, /me,
  validateOperators, Start refusal, ParseRole, OpenAPI); commands
  TestLoadOperators; 12 existing auth tests moved from `apiToken` to
  operators with assertions kept (secondary token → rotation entry; deploy
  actor now the operator, not "api"); flake check `api-operators`.
- Live (branch binary, 127.0.0.1:18080, throwaway tokens and manifest):
  /me for admin/viewer/operator; viewer GET /audit → 403 `forbidden`;
  operator /audit 200; unknown token 401; a short token →
  startup refused without quoting it. Signed forbidden POSTs were not sent
  live (blocked by the permission system: that process could really
  deploy); covered by unit tests.
- Lesson from !135: run CI's exact gosec command locally (golangci-lint
  does not enable G115/G703). Done here: clean.

## API MR 3 (issue #122, !135, merged 2026-12-24)

- `events.Bus` (existing, extended rather than duplicated): Emit assigns
  the id and appends to history in one critical section — history used to
  be appendable out of id order under concurrent emits (reproduced 3/3);
  `Since(seq)` returns the missed events and whether the gap is complete;
  `LastSeq()`; `Event.Seq`.
- `jobs`: `OnChange` hook after each persisted transition (outside locks);
  `IDFromContext`; `ValidID`.
- `GET /api/v1/events` (v1_events.go): text/event-stream; `job.updated`,
  `job.log` (deploy: the reconciler's journal, `journalctl --follow`),
  `reset` when the gap fell out of history; Last-Event-ID resume (header or
  ?last_event_id); ?job= filter; `: ping` heartbeat (15 s); the server's
  WriteTimeout lifted for the stream only; subscriber removed on
  disconnect. Subscribers only signal; order and completeness come from
  history, so a slow client never blocks emitters (no re-entrancy deadlock
  for existing subscribers that emit from Handle).
- Tests: events (4 new, incl. a concurrent signal+Since gap-free test),
  jobs (2), API SSE (9) over a real HTTP server; 3 runs with -race.
  OpenAPI validated. Live: stream headers, retry, a real heartbeat after
  15 s, 400/401 cases; the journal follower's exact command reads the
  reconciler journal as ivali.
- Finding 10 verified at runtime: at 15:45 the reconciler reset origin to
  SSH; no token left in /var/lib/gitops/.git/config.

## API MR 2 (issue #121, !134, merged 2026-12-24)

- `internal/jobs`: durable job records (JSON per job, atomic, 0600 in a
  0700 dir); queued → running → succeeded/failed; on start, queued/running
  jobs become `interrupted` (outcome unknown), never succeeded; one job at
  a time (ErrBusy); timeout and panic → failed; IDs validated (no path
  traversal).
- API v1: POST /api/v1/deployments, /rollbacks ({"generation"}),
  /services/{unit}/restart → 202 + Location; GET /api/v1/jobs[/{id}]. Strict
  bodies (unknown fields → 400), signature v2, 409 `conflict`, 503
  `unavailable`, audit entry per submission. Wildcard-aware 404/405. Legacy
  /api/* and its handlers/tests removed; JSON 404 for every unknown path;
  one error format.
- No sudo anywhere in the API path. Deploy = blocking `systemctl start
gitops-reconciler` (the job follows the reconcile run; fails if it
  fails); Restart = `systemctl restart`; both authorized by a narrow polkit
  rule (services/web-ui, between `ivali-api` markers). Rollback keeps the
  gitops-activate boundary (`-/var/lib/gitops-activate` in ReadWritePaths).
  `ivali.services.webUI.restartableUnits` is the single source for the API
  (IVALI_API_RESTARTABLE_UNITS) and the rule; sshd/tailscaled/NetworkManager
  left out (restarting them over Tailscale can cut off the operator).
- Tests: internal/jobs (9), internal/api v1 jobs (11), operations Deploy/
  Restart (4 new/changed), commands parseUnitList; check `api-polkit` runs
  the generated rule in node (10 cases incl. near misses). OpenAPI validated
  with openapi-spec-validator. Live (read-only/rejected requests only):
  jobs list, 404/405, legacy 404, unsigned POST 401 with no job created.
  A live signed deploy was blocked by the permission system — correctly:
  my script's busy-check POST could have started a real rollback.
- 21 legacy handler tests removed with the handlers (v1 tests cover them);
  32 security/middleware tests kept with every assertion, paths moved to v1.

## Finding 12 — fixed (issue #124, !137, merged 2026-12-24)

Was: `security/hardening.nix` returned `YES` for every polkit action to
wheel (no password; e.g. any process running as ivali could start
transient units as root over D-Bus) and `AUTH_ADMIN` for everyone else,
first in the file, so no later rule ever ran (the NetworkManager group
rules and the API's narrow rule were shadowed). Operator decision
2026-12-24: tighten.

Now: wheel is not special-cased; each action's own defaults decide
(allowed for the active local session where the action permits it, e.g.
reboot, mounting removable media; otherwise an admin password through
hyprpolkitagent, e.g. managing system units, mounting system disks). The
NetworkManager group rule and the API rule are reached. Non-wheel subjects
still get AUTH_ADMIN, from a catch-all that now runs last (mkAfter).
Unchanged: sudo (NOPASSWD nixos-rebuild kept by operator decision); root
callers (systemd authorizes uid 0 itself). Expected visible effect:
`ivali backup` (systemctl start restic-backup) and other interactive
systemctl/udisks actions as ivali ask for the password once.

Check `polkit-rules`: runs the assembled 10-nixos.rules in node (11 cases;
RED on main: 4 wheel cases `yes`, the NetworkManager rule shadowed for its
group; GREEN here). Not yet observed at runtime (needs a deploy): verify
with `pkcheck --action-id org.freedesktop.systemd1.manage-units --process $$`
(should ask, not pass) and that Wi-Fi and power actions in the Caelestia
shell still work without a prompt.

## Token in clone URLs (issue #120, !133, merged 2026-12-24)

- gitlab-runner-reconcile no longer creates /var/lib/gitops by cloning
  `https://oauth2:<token>@gitlab.com/…` (token in plain text in
  .git/config, and quoted by git in error lines that went into the report
  mail). A missing checkout is reported as a failure; the reconciler, which
  owns it, re-clones over SSH.
- It had already happened: /var/lib/gitops `origin` was that HTTPS URL with
  an old token (dead: GitLab answers invalid_token; not the current host
  token). Note: I printed it once with `git remote -v` while diagnosing
  (2026-12-24); dead, so no exposure of a usable credential.
- The reconciler now runs `gitops_ensure_remote` before each fetch: origin
  = GITOPS_REPO (SSH, deploy key), old URL never logged. That scrubs the
  token from .git/config on its next run.
- Tests: 6 cases in `tests/gitlab-runner-reconcile.sh` (RED: dir created,
  clone attempted), `tests/gitops-remote.sh` (5; RED: no function), checks
  `gitlab-runner-reconcile`, `gitops-remote`; existing reconciler tests
  unchanged and passing.

## Activation deadlock (issue #119, !132, merged 2026-12-24)

- 2026-12-24 00:25 UTC, the first `switch` deploy after #105: the
  reconciler requested `gitops-activate switch` and waited for its result;
  `switch-to-configuration` restarted gitops-reconciler (its unit changed in
  that deploy) and waited for the oneshot's run to finish. Deadlock until
  the reconciler's 30-minute activation timeout (00:55 UTC). The operator's
  manual `nixos-rebuild switch` of the same system then failed with "Could
  not acquire lock". Everything except that final wait had already run
  (secrets incl. the new gitlab_token installed).
- Expected resolution without intervention: the reconciler times out
  (one false "Activation failed" mail, no rollback), switch-to-configuration
  completes, the next timer run redeploys the identical system and records
  it.
- Fix: `restartIfChanged = false` on gitops-reconciler (gitops-activate
  already has it). Check `gitops-privilege` asserts it (RED on main, GREEN
  here); the built unit carries X-RestartIfChanged=false.

## Merged 2026-12-24 (deployed by GitOps at 00:25 UTC, see above)

- !127 #114 health false negatives; !128 #115 runner alerts (named cause,
  mail on state change, packaged notify, token off argv); !129 #116 HTML
  alert banner; !131 #118 new gitlab host token (valid until 2027-01-23,
  all scopes; verified with GitLab); !130 #117 gitlab-token-replace.sh and
  gitlab-token-rotate.sh --now (token never on a command line).

## Control-plane API v1 — plan and status

MR 1 merged 2026-12-23 as !126 (#113).

Plan (operator-approved 2026-12-23; decisions: keep legacy /api/* until
MR 2, then remove; GUI embedded with go:embed later):

| MR                             | Scope                                                                                                                                               |
| ------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1 (done, !126)                 | v1 contract: read routes under /api/v1, envelope, X-Request-ID, no error leaks, JSON 404/405, docs/api/openapi.yaml checked against the route table |
| 1b (done, !127)                | Fix finding 9 (health false negatives)                                                                                                              |
| 2 (done, !134)                 | Durable jobs: POST /api/v1/deployments and /rollbacks → 202 + job ID; survive restarts (interrupted ≠ succeeded); remove legacy /api/*              |
| 3 (done, !135)                 | GET /api/v1/events (SSE): job progress/logs, heartbeats, Last-Event-ID                                                                              |
| 4 (done, !136)                 | Operator identity + roles, enforced server-side                                                                                                     |
| 5 (done, !138; start fix #126) | Enable the service on prague behind Tailscale Serve                                                                                                 |
| 6 (this branch, #134)          | Per-operator request signing (operator decision 2026-12-26)                                                                                         |
| 7                              | Embedded GUI (go:embed)                                                                                                                             |

MR 1 contents (merged):

- `internal/api/v1.go`: `v1Routes` (single table for mux, 404/405 and the
  OpenAPI test), Go 1.22 method patterns, envelope
  `{"data","meta":{"request_id"}}` / `{"error":{"code","message","request_id"}}`,
  request-ID middleware (client ID echoed if `^[A-Za-z0-9._-]{8,64}$`, else
  generated; in logs and auth-failure audit), internal errors logged and
  answered as "internal error", audit `limit` 1–500 / `action` validated.
- `Server.Handler()` extracted from `Start()` (testable routing).
- Middleware errors use the v1 envelope on /api/v1 (`fail`); legacy format
  unchanged elsewhere. CORS now allows X-Request-Nonce (signature v2 from a
  browser was blocked) and X-Request-ID.
- `docs/api/openapi.yaml`; web-ui Tailscale health check → /api/v1/health.
- Tests: `internal/api/v1_test.go` (11 tests; RED behaviourally after the
  Handler() refactor, GREEN; the 55 legacy tests unchanged and passing).
  Live: the branch's `ivali api` on 127.0.0.1:18080 served all 7 routes
  with real prague data; 401/405(+Allow)/404 envelopes verified.

## Merged, awaiting verification

- #112 (!125) nixos-exporter collects on a timer and serves the file;
  unreadable sources omitted. Merged 2026-12-23.
- #111 (!124) exporter cache asks the Nix daemon, no boot catch-up, valid
  exposition. Merged 2026-12-23; a boot with it not yet observed.
- #110 (!123, replacing !122 after a rebase) rainbow Starship prompt.
  Merged 2026-12-23; visible after a Home Manager switch.
- #109 (!121) network timer jobs wait for the network after resume
  (`fleet.network.waitOnline` ExecCondition, skip when offline). Merged
  2026-12-23; an actual resume with it is not yet observed.
- #108 (!120) notify.sh falls back to the system sendmail. Merged
  2026-12-23; verified with a live alert (250).
- #107 (!119) the rebuild skip in deployment-health.sh is observer-only;
  the strict GitOps gate always checks. Merged 2026-12-23.
- #106 (!118) token rotation runs (ExecStart) and retries a stranded push.
  Merged 2026-12-23. Fails daily until the expired token is replaced.
- #105 (!117) diffutils on the reconciler path. Merged 2026-12-23. The
  reconciler that picks it up is the old unit, so that deploy is staged for
  boot; switch deploys start after the next reboot or a manual switch.
- #104 (!116) runner health understands the SSH remote. Merged 2026-12-23;
  it will report the expired token (finding 1) until that is replaced.
- #102 (!114) activation exchange out of the checkout, and #103 (!115) alert
  recipient → itsivali@outlook.com. Deployed 2026-12-23 08:57 by the
  operator (`nixos-rebuild switch`). `/var/lib/gitops/activate` is gone and
  the checkout is clean. VERIFIED at runtime 12:02–12:03: the reconciler
  built main, `gitops-activate` returned ok, and Resend accepted the email
  to outlook (smtpstatus=250). It staged with `boot`, wrongly (finding 6).

## New findings 2026-12-23 (not yet fixed; next MRs)

1. **`gitlab_token` (secrets/gitlab.yaml) is expired** — GitLab answers
   "Token is expired". Operator: create a new PAT and `sops` it in. Rotation
   cannot recover an already-expired token.
2. Fixed in #106 (!118). **`gitlab-token-rotate.service` had no ExecStart** —
   `automation/gitlab-token-rotate.nix` defines `rotateScript` but never
   uses it ("Service has no ExecStart= … Refusing."), so rotation never
   ran. That is why the token expired. Needs a check that the unit runs the
   script.
3. Fixed in #109 (!121). **Suspend/resume race:** prague suspends when idle. `Persistent=true`
   timers fire on resume before Wi-Fi reconnects (~7–12 s), so the
   reconciler's msmtp fails with "cannot locate host" (07:37, 08:54).
4. Diagnosed and fixed in #111 (!124). **Slow boot:** userspace took 11 min 7 s on 2026-12-23
   (`nixos-exporter-cache` 4 min 17 s in `systemd-analyze blame`).
5. Fixed in #108 (!120): notify.sh callers without msmtp on their
   unit PATH (four units) skipped email.
6. **Every GitOps deploy is staged with `boot`:** `gitops_activation_mode`
   calls `diff`, but diffutils is not in the gitops-reconciler unit path, so
   `! diff` is always true ("display stack changed" on 4/4 deploys since
   #92, including 12:03 today, where new == running). The
   `gitops-activation-mode` check adds diffutils itself, which hides it.
   Fixed in #105 (!117).
7. Reframed and fixed in #107 (!119): the rebuild skip is now
   observer-only, so the gate does not depend on pgrep being absent.
8. Fixed in #112 (!125). **nixos-exporter did not answer** (port 9101 accepts, never replies;
   6 connections queued): it sits at MemoryMax=16M, swapping, with 105
   tasks — every scrape forks socat and runs nix-env and git status. Not
   fixed before #112.

## Deployment state on prague (runtime, not repository)

- Running and booted: the Hyprland generation built from `0386770` (#101),
  booted 2026-12-23 06:51. Caelestia shell is active.
- Failed units at that boot: `gitops-reconciler` (this issue),
  `tailscaled-autoconnect` (the auth key in SOPS is invalid: "API key does
  not exist"; the operator supplies a new key), `gitlab-runner-health` /
  `gitlab-runner-reconcile` (ran before the network was up: "Cannot reach
  GitLab", "System state: starting").
- Alert email was rejected by Resend: the test sender only delivers to the
  account owner, `itsivali@outlook.com`, not the configured gmail address.
  Operator decision (2026-12-23): send to outlook. Fixed in #103; active once
  that generation runs.
- NOT yet verified at runtime: docs/DESKTOP.md §11 checklist.

## Tests run / not run

- Run on every MR: `ivali flow validate` (fmt, shellcheck, go build, vet,
  `go test -race`, `nix flake check`, gosec), every non-VM flake check
  built, `go run ./cmd/check-architecture`, golangci-lint, a full
  `nix build` of the prague toplevel, and CI.
- Not run: the `*-smoke` NixOS VM tests (they only evaluate; booting QEMU
  is too heavy on prague's 2 cores). There is no runtime verification of
  the desktop yet.

## Known blockers and open work (next MRs, in priority order)

1. **Operator:** reboot into the Hyprland generation and run docs/DESKTOP.md §11.
2. **Caelestia Updates page** (issue #94): `ivali updates [--check] --json`
   and `ivali updates apply` (internal/updates) are implemented, and the fork
   page is in itsivali/caelestia-shell PR #1. The flake input pin is bumped
   once that PR merges; the `caelestia-no-arch` check stays RED until then.
3. Fixed (issue #95): `ivali flow start` and `ivali flow run` no longer
   spawn opencode, kilo or agy without a TTY unless `--implement` is given
   explicitly (`implementWanted` in internal/commands/flow.go). The PATH
   stubs are no longer needed once this is deployed.
4. Fixed (issue #96): `ivali desktop health` checks the compositor
   (Hyprland inside a UWSM graphical-session.target), greetd,
   caelestia-shell, hyprpolkitagent and the Caelestia lock screen instead of
   gnome-shell, GDM and the GNOME lock. `ivali remote` was removed (GNOME
   Remote Desktop is retired).
5. Fixed (issue #98): `scripts/rollback.sh` returns to the exact previous
   system: `ROLLBACK_TARGET` from the caller, otherwise the newest generation
   older than the _running_ one. It no longer uses `nixos-rebuild
--rollback`, which went one profile generation back, onto a system that
   never ran after staged boots. Root callers activate directly, and the
   unprivileged reconciler goes through gitops-activate. It is again the
   single rollback authority (the reconciler calls it). The shared request
   code is in `scripts/lib/gitops-activation.sh`. `rollback-on-failure` ran a
   single-file copy, which would have lacked lib/; the `rollback-packaging`
   check now enforces a whole-directory copy.
6. Spec §11.2 review (2026-12-22): findings are in ARCHITECTURE_PROGRESS.md §29.
   #1 gitlab-runner trusted-users: fixed (#99). #2 and #3: fixed (#100); the
   Go engine delegates to the GitOps reconciler and rollback.sh, and
   rebuild.sh takes the deploy lock. #5: fixed (#101); signature v2 with a
   body hash and nonce, peer-keyed rate limiting, REPO_DIR honoured. #4 (NOPASSWD nixos-rebuild):
   kept by operator decision.
7. Alert email: Resend relay implemented (issue #93; docs/observability.md
   "Alert email"), sending from onboarding@resend.dev to itsivali@outlook.com (the Resend
   account owner; the gmail address was rejected with 550, fixed in #103).
   The key is in SOPS (#97) and rotates monthly (resend-key-rotate.timer).
   The first key was pasted into a chat, so run one rotation right after
   the first boot of this generation: `sudo systemctl start
resend-key-rotate`.
8. Observed once: PID 1 D-Bus queries timed out for several minutes.
   `nixos-exporter` restarts and leaves stray `socat` processes in its
   cgroup.

## Architectural decisions (operator-confirmed)

- Remote desktop is retired, not replaced.
- Terminal: foot. File manager: Nautilus.
- The reconciler stages display-stack changes with `boot` (permanent rule).
- The earlier GNOME → KDE plan (docs/MIGRATION-READINESS.md,
  STABILIZATION-MATRIX.md) is superseded by the Hyprland + Caelestia
  decision. Banners were added and the history kept.
- Caelestia packaging: nixpkgs builds the plugin, extras, m3shapes and
  wrapper, and the fork's QML tree replaces only `share/caelestia-shell`. No
  vendored copy.
- Remotes: `origin` fetches from the GitHub mirror and pushes to GitLab
  (canonical). A `gitlab` remote exists for glab.

## Next exact action

Follow "Control-plane plan" (top of this file). !160–!164 merged; this
B2, the web app, is #150 (services/web-ui/app; see above). Next: check it on
the phone after deploy, then C, laptop actions. After those: an ix-based AppArmor
profile tested under NoNewPrivileges. Syncthing
with the phone works (both folders shared, 2026-12-26). GRUB theme and the
logind lid setting show at the next reboot. Local `main` carries a stray
old copy of #121 (be3908f, merged as 7282aae): base new branches on
gitlab/main.

## Relevant documents

ENGINEERING_CONTRACT.md, IVALI_FLOW.md, docs/DESKTOP.md, ARCHITECTURE.md,
ARCHITECTURE_PROGRESS.md (§25 and §26), README.md (Desktop Architecture), this
file.
