##############################################################################
#
# Self-heal
#
# Purpose
# -------
# Services come back by themselves: a crash restarts the service, and a
# watcher starts essential services that are stopped, failed or masked, and
# restarts the Wi-Fi stack when there has been no connectivity for a while.
#
# Ownership
# ---------
# ivali.selfHeal, systemd.services.ivali-self-heal (+ timer), and the
# default restart policy of every Nix-defined long-running service
#
# Responsibilities
# ----------------
# - Restart on failure, with a backoff from 2 s to 5 min and no permanent
#   give-up (StartLimitIntervalSec=0), for the long-running services that
#   ship without a Restart= (wpa_supplicant, bluetooth, nix-daemon, rtkit,
#   gitlab-runner, ntfy-sh); checks.restart-policy keeps new ones from
#   appearing without one
# - Every 2 minutes: start essential units that are inactive/failed/masked,
#   restart any crashed long-running service, and restart NetworkManager and
#   wpa_supplicant after connectivityStrikes checks without connectivity
# - Stay out of a deploy's way (skip while /run/deploy.lock is held)
# - Report what it fixed (scripts/notify.sh: the phone and email)
#
##############################################################################
{ config, lib, pkgs, ... }:
let
  cfg = config.ivali.selfHeal;

  # The restart policy, as defaults a unit's own settings override.
  restartPolicy = {
    Restart = lib.mkDefault "on-failure";
    RestartSec = lib.mkDefault "2s";
    RestartSteps = lib.mkDefault 10;
    RestartMaxDelaySec = lib.mkDefault "5min";
  };

  notify = ../scripts/notify.sh;

  healScript = pkgs.writeShellApplication {
    name = "ivali-self-heal";
    runtimeInputs = with pkgs; [ systemd networkmanager util-linux coreutils gnugrep gawk ];
    text = ''
      state=/run/ivali-self-heal
      mkdir -p "$state"
      # A deploy restarts units on purpose; a paused watcher does nothing.
      if [[ -e "$state/pause" ]]; then exit 0; fi
      exec 9>>/run/deploy.lock
      if ! flock -n 9; then
        echo "a deploy is running; not healing now"
        exit 0
      fi
      flock -u 9

      fixed=()
      heal() { # heal <unit> <why>
        local unit="$1" why="$2"
        systemctl reset-failed "$unit" 2>/dev/null || true
        if systemctl start "$unit"; then
          fixed+=("$unit ($why): started")
        else
          fixed+=("$unit ($why): FAILED to start — see journalctl -u $unit")
        fi
      }

      # Essential units: up, whatever stopped them.
      essential=(${lib.escapeShellArgs cfg.essential})
      for unit in "''${essential[@]}"; do
        [[ "$(systemctl show "$unit" -p LoadState --value 2>/dev/null)" == "loaded" || "$(systemctl is-enabled "$unit" 2>/dev/null)" == masked-runtime ]] || continue
        if [[ "$(systemctl is-enabled "$unit" 2>/dev/null)" == masked-runtime ]]; then
          systemctl unmask --runtime "$unit"
          heal "$unit" "was masked"
          continue
        fi
        case "$(systemctl show "$unit" -p ActiveState --value)" in
          failed) heal "$unit" "had failed" ;;
          inactive) heal "$unit" "was stopped" ;;
        esac
      done

      # Any other crashed long-running service. A failed oneshot is left
      # alone: running its side effects again is not ours to decide.
      while read -r unit _; do
        [[ -n "$unit" ]] || continue
        [[ " ${toString cfg.essential} " == *" $unit "* ]] && continue
        [[ " ${toString cfg.neverRestart} " == *" $unit "* ]] && continue
        if [[ "$(systemctl show "$unit" -p Type --value)" != oneshot ]]; then
          heal "$unit" "had failed"
        fi
      done < <(systemctl list-units --type=service --state=failed --no-legend --plain)

      # Connectivity: after ${toString cfg.connectivityStrikes} checks in a row with none while
      # Wi-Fi is on, restart the Wi-Fi stack.
      if systemctl is-active -q NetworkManager && [[ "$(nmcli radio wifi 2>/dev/null)" == enabled ]]; then
        conn="$(nmcli networking connectivity check 2>/dev/null || echo unknown)"
        if [[ "$conn" == none ]]; then
          strikes=$(( $(cat "$state/strikes" 2>/dev/null || echo 0) + 1 ))
        else
          strikes=0
        fi
        if (( strikes >= ${toString cfg.connectivityStrikes} )); then
          systemctl restart wpa_supplicant.service NetworkManager.service &&
            fixed+=("network: no connectivity for $strikes checks: NetworkManager and wpa_supplicant restarted") ||
            fixed+=("network: no connectivity for $strikes checks: restarting NetworkManager FAILED")
          strikes=0
        fi
        echo "$strikes" >"$state/strikes"
      fi

      if (( ''${#fixed[@]} > 0 )); then
        printf '%s\n' "''${fixed[@]}"
        msg="🩹 ${config.networking.hostName} self-heal:"$'\n'"$(printf '• %s\n' "''${fixed[@]}")"
        # notify.sh wants the system's tools (hostname, curl, msmtp).
        PATH="$PATH:/run/current-system/sw/bin" ${notify} "$msg" || true
      fi
    '';
  };
in
{
  options.ivali.selfHeal = {
    enable = lib.mkEnableOption "self-healing services (restart on failure; a watcher for essential units and connectivity)" // { default = true; };

    essential = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [
        "NetworkManager.service"
        "wpa_supplicant.service"
        "systemd-resolved.service"
        "tailscaled.service"
        "sshd.service"
        "nftables.service"
        "blocky.service"
        "operations-web-ui.service"
        "ntfy-sh.service"
        "nginx.service"
        "gitops-reconciler.timer"
        "gitops-activate.path"
      ];
      description = ''
        Units kept up whatever stopped them: started when inactive or
        failed, unmasked when masked at runtime. Units this host does not
        have are skipped.
      '';
    };

    neverRestart = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ "gitops-reconciler.service" "gitops-activate.service" "rollback-on-failure.service" ];
      description = "Units the watcher never restarts when they fail (deploys and rollbacks report their own failures).";
    };

    connectivityStrikes = lib.mkOption {
      type = lib.types.ints.positive;
      default = 3;
      description = "Consecutive 2-minute checks without connectivity before the Wi-Fi stack is restarted.";
    };

    interval = lib.mkOption {
      type = lib.types.str;
      default = "2min";
      description = "How often the watcher runs.";
    };
  };

  config = lib.mkIf cfg.enable {
    # Long-running services that ship without Restart= (upstream units, and
    # NixOS modules that set none). checks.restart-policy fails when a new
    # one appears, so it is added here (or to its allowlist, with a reason).
    systemd.services = lib.genAttrs [ "wpa_supplicant" "bluetooth" "nix-daemon" "rtkit-daemon" "gitlab-runner" "ntfy-sh" ]
      (_: {
        serviceConfig = restartPolicy;
        unitConfig.StartLimitIntervalSec = lib.mkDefault 0;
      }) // {
      ivali-self-heal = {
        description = "Self-heal: start essential units, restart crashed services, recover the network";
        serviceConfig = {
          Type = "oneshot";
          ExecStart = "${healScript}/bin/ivali-self-heal";
        };
      };
    };

    systemd.timers.ivali-self-heal = {
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnBootSec = "3min";
        OnUnitActiveSec = cfg.interval;
        AccuracySec = "15s";
      };
    };
  };
}
