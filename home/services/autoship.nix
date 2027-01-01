##############################################################################
#
# Autoship
#
# Purpose
# -------
# Save a change in ~/prague-infrastructure and it deploys, through GitLab:
# once the changed files have been quiet for 2 minutes, `ivali flow
# autoship run` formats and checks them (gitleaks, the host evaluates),
# commits them to an auto/ branch, opens an MR that merges itself when CI
# passes, and once it has merged, returns to main and starts the GitOps
# reconciler. See `ivali flow autoship --help`.
#
# Ownership
# ---------
# systemd.user.services.ivali-autoship
#
# Responsibilities
# ----------------
# - Run autoship with the tools it needs (git over the deploy SSH key,
#   glab, gitleaks, the repository formatter, nix)
# - Leave working branches alone: it acts on main and its own auto/ branches
# - `ivali flow autoship off` pauses it without stopping the service
#
##############################################################################
{ config, pkgs, inputs, ... }:
let
  home = config.home.homeDirectory;
  ivali = inputs.self.packages.${pkgs.stdenv.hostPlatform.system}.ivali;
  fmt = import ../../lib/formatter.nix { inherit pkgs; };
in
{
  systemd.user.services.ivali-autoship = {
    Unit = {
      Description = "Autoship: saved changes in prague-infrastructure go to GitLab and deploy";
      After = [ "graphical-session.target" "network-online.target" ];
    };

    Service = {
      ExecStart = "${ivali}/bin/ivali flow autoship run";
      WorkingDirectory = "${home}/prague-infrastructure";
      Environment = [
        "PATH=${pkgs.lib.makeBinPath [ fmt pkgs.git pkgs.openssh pkgs.gitleaks pkgs.glab ]}:/etc/profiles/per-user/${config.home.username}/bin:/run/current-system/sw/bin"
        "IVALI_REPO=${home}/prague-infrastructure"
        # The key the GitOps reconciler uses: no agent needed.
        # Quoted: a systemd Environment= value with spaces is split otherwise.
        ''"GIT_SSH_COMMAND=ssh -i ${home}/.ssh/id_ed25519 -o UserKnownHostsFile=${home}/.ssh/known_hosts -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes"''
      ];
      Restart = "always";
      RestartSec = "30s";
      Nice = 10;
      IOSchedulingClass = "best-effort";
      IOSchedulingPriority = 7;
    };

    Install.WantedBy = [ "default.target" ];
  };
}
