{ pkgs, config, ... }:

let
  repoDir = "${config.home.homeDirectory}/prague-infrastructure";
in

{
  programs.zsh.initContent = ''
    ######################################################################
    # Overview on cd into the repo (issues #143, #170): `ivali overview` reads
    # local state only (deploy records, health results, systemd, git,
    # /proc, the API's job records), so it is fast enough for every new
    # shell; its Control plane card shows the API and its latest jobs.
    # `ivali dashboard` is the full TUI and opens on its Control tab.
    ######################################################################
    _ivali_auto_dashboard() {
      # Only trigger on interactive terminals
      [[ -z "$SSH_TTY" ]] || return
      [[ $TERM != "dumb" ]] || return

      local repo_dir="${repoDir}"

      # Check if we just entered the repo directory
      if [[ "$PWD" == "$repo_dir" || "$PWD" == "$repo_dir"/* ]]; then
        # Only show once per shell session
        if [[ -z "$IVALI_DASHBOARD_SHOWN" ]] && command -v ivali &>/dev/null; then
          export IVALI_DASHBOARD_SHOWN=1
          ivali overview 2>/dev/null || true
        fi
      fi
    }

    # Register chpwd hook (avoid Nix interpolation with ''$)
    typeset -ag chpwd_functions
    if [[ -z "''${chpwd_functions[(r)_ivali_auto_dashboard]}" ]]; then
      chpwd_functions+=(_ivali_auto_dashboard)
    fi

    # Run once on initial shell start
    _ivali_auto_dashboard
  '';
}
