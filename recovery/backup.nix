##############################################################################
#
# Backups — restic, off-site (Backblaze B2)
#
# Purpose
# -------
# Encrypted, deduplicated backups of the operator's home and the state a
# full restore needs (SSH host keys, deploy records; the sops age key is in
# the home). Git is not a backup: this is.
#
# Ownership
# ---------
# fleet.backup.*, systemd restic-backup.{service,timer},
# restic-backup-failed.service, secrets/restic.yaml
#
# Behaviour (issue #161)
# ----------------------
# scripts/restic-backup.sh: initialise the repository only when restic says
# it does not exist; back up; restore a probe file from the new snapshot
# and compare it byte for byte (every run proves the backup restores);
# forget and prune (7 daily, 4 weekly, 6 monthly); check a 2% data sample.
# Any failure fails the unit, which alerts (notify). Nothing is "skipped".
#
# Dependencies
# ------------
# secrets/restic.yaml (SOPS):
#   restic_password -> the repository password (keep a copy off the laptop:
#                      without it the backup cannot be read)
#   restic_b2_env   -> B2_ACCOUNT_ID=… / B2_ACCOUNT_KEY=… (a key limited to
#                      the bucket, read and write)
#
# Restore
# -------
#   sudo -i
#   set -a; . /run/secrets/restic_b2_env; set +a
#   export RESTIC_REPOSITORY=b2:ivali-prague-restic:prague RESTIC_PASSWORD_FILE=/run/secrets/restic_password
#   restic snapshots
#   restic restore latest --target /tmp/restore --include /home/ivali/Documents
#
##############################################################################

{ config, lib, pkgs, ... }:

let
  cfg = config.fleet.backup;
  notify = import ../shared/notify.nix { inherit pkgs; };
in
{
  options.fleet.backup = {
    enable = lib.mkEnableOption "restic backups";

    repository = lib.mkOption {
      type = lib.types.str;
      example = "b2:ivali-prague-restic:prague";
      description = ''
        The restic repository: b2:<bucket>:<path> for Backblaze B2 (the
        credentials come from the restic_b2_env secret), or a local path.
      '';
    };

    paths = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ "/home/ivali" "/etc/ssh" "/var/lib/deployment" "/root" ];
      description = "What is backed up.";
    };

    excludes = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [
        "/home/ivali/.cache"
        "/home/ivali/.local/share/Trash"
        "/home/ivali/.local/share/Steam"
        "/home/ivali/go/pkg"
        "/home/ivali/.cargo/registry"
        "/home/ivali/.rustup"
        "/home/ivali/.npm"
        "**/node_modules"
        "/home/ivali/.config/google-chrome/*/Cache"
        "/home/ivali/.config/google-chrome/*/Code Cache"
        "/home/ivali/.config/google-chrome/*/GPUCache"
        "/home/ivali/.config/google-chrome/*/Service Worker/CacheStorage"
        "/home/ivali/.config/*/Cache"
        "/home/ivali/.config/*/CachedData"
      ];
      description = "Paths and patterns left out (restic --exclude-file).";
    };

    restoreProbe = lib.mkOption {
      type = lib.types.str;
      default = "/home/ivali/prague-infrastructure/flake.nix";
      description = ''
        A file under paths that every run restores from the new snapshot
        and compares byte for byte, proving the backup restores.
      '';
    };

    schedule = lib.mkOption {
      type = lib.types.str;
      default = "*-*-* 13:00:00";
      description = ''
        systemd OnCalendar for the backup timer (Persistent: a run missed
        while the laptop was off happens at the next boot).
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    environment.systemPackages = [ pkgs.restic ];

    sops.secrets = lib.genAttrs [ "restic_password" "restic_b2_env" ] (_: {
      sopsFile = ../secrets/restic.yaml;
      owner = "root";
      mode = "0400";
    });

    systemd.services.restic-backup = {
      description = "Restic backup to ${cfg.repository}";
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      onFailure = [ "restic-backup-failed.service" ];
      path = [ pkgs.restic pkgs.coreutils pkgs.diffutils ];
      environment = {
        RESTIC_REPOSITORY = cfg.repository;
        RESTIC_PASSWORD_FILE = config.sops.secrets.restic_password.path;
        RESTIC_CACHE_DIR = "/var/cache/restic";
        BACKUP_PATHS_FILE = "${pkgs.writeText "restic-paths" (lib.concatStringsSep "\n" cfg.paths)}";
        BACKUP_EXCLUDES_FILE = "${pkgs.writeText "restic-excludes" (lib.concatStringsSep "\n" cfg.excludes)}";
        BACKUP_RESTORE_PROBE = cfg.restoreProbe;
      };
      serviceConfig = {
        Type = "oneshot";
        # Offline (the laptop away from a network): skip this run, do not
        # fail it; the next timer run backs up.
        ExecCondition = "${config.fleet.network.waitOnline}/bin/wait-online";
        ExecStart = "${pkgs.bash}/bin/bash ${../scripts}/restic-backup.sh";
        EnvironmentFile = [ config.sops.secrets.restic_b2_env.path ];
        CacheDirectory = "restic";
        CacheDirectoryMode = "0700";
        Nice = 19;
        IOSchedulingClass = "idle";
        # Reads everything it backs up, writes only its cache.
        NoNewPrivileges = true;
        PrivateTmp = true;
        ProtectSystem = "strict";
        ProtectHome = "read-only";
        ProtectKernelTunables = true;
        ProtectControlGroups = true;
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
        TimeoutStartSec = "6h";
      };
    };

    systemd.services.restic-backup-failed = {
      description = "Alert: the restic backup failed";
      serviceConfig.Type = "oneshot";
      script = ''
        ${notify}/bin/notify "🚨 Backup failed on ${config.networking.hostName} (restic → ${cfg.repository}). journalctl -u restic-backup"
      '';
    };

    systemd.timers.restic-backup = {
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnCalendar = cfg.schedule;
        Persistent = true;
        RandomizedDelaySec = "30min";
      };
    };
  };
}
