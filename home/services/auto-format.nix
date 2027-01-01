##############################################################################
#
# Format on save
#
# Purpose
# -------
# Watch the prague-infrastructure checkout and, a second after a save,
# format the files that differ from git (modified, added and new files)
# with the repository's formatter, lib/formatter.nix: Nix, Go, shell,
# TypeScript, CSS, HTML, JSON, YAML and Markdown. Secrets, patches, lock
# files and QML are never touched.
#
# Ownership
# ---------
# systemd.user.services.nix-repo-auto-format
#
# Responsibilities
# ----------------
# - Watch ~/prague-infrastructure (not .git) for saves
# - Format only the changed files; a run is idempotent, so its own writes
#   trigger one more run that changes nothing
# - Low CPU priority (nice 10, idle IO)
#
##############################################################################
{ config, pkgs, ... }:
let
  repoDir = "${config.home.homeDirectory}/prague-infrastructure";
  fmt = import ../../lib/formatter.nix { inherit pkgs; };

  formatChanged = pkgs.writeShellApplication {
    name = "format-changed-files";
    runtimeInputs = [ pkgs.git fmt ];
    text = ''
      cd "${repoDir}"
      # Paths that differ from HEAD or are new: porcelain v1, NUL-separated;
      # a rename lists the new path first.
      files=()
      while IFS= read -r -d "" entry; do
        status="''${entry:0:2}"
        path="''${entry:3}"
        [[ "$status" == R* || "$status" == C* ]] && IFS= read -r -d "" _
        [[ "$status" == *D* ]] && continue
        [[ -f "$path" ]] && files+=("$path")
      done < <(git status --porcelain=v1 -z --untracked-files=all)
      [[ ''${#files[@]} -eq 0 ]] && exit 0
      ivali-fmt "''${files[@]}"
    '';
  };

  watcher = pkgs.writeShellApplication {
    name = "auto-format-repo";
    runtimeInputs = [ pkgs.watchexec formatChanged ];
    text = ''
      repo="${repoDir}"
      if [ ! -d "$repo" ]; then
        echo "Repository not found: $repo"
        exec sleep infinity
      fi
      exec watchexec \
        --watch "$repo" \
        --ignore "$repo/.git/**" \
        --ignore "**/node_modules/**" \
        --debounce 1000ms \
        --on-busy-update queue \
        --postpone \
        -- format-changed-files
    '';
  };
in
{
  systemd.user.services.nix-repo-auto-format = {
    Unit = {
      Description = "Format changed files in prague-infrastructure on save";
      After = [ "graphical-session.target" ];
    };

    Service = {
      ExecStart = "${watcher}/bin/auto-format-repo";
      Restart = "on-failure";
      RestartSec = "5s";

      Nice = 10;
      IOSchedulingClass = "best-effort";
      IOSchedulingPriority = 7;
    };

    Install = {
      WantedBy = [ "default.target" ];
    };
  };
}
