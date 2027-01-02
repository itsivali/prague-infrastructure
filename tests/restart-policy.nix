##############################################################################
#
# Restart policy check
#
# Purpose
# -------
# Every long-running service on prague restarts itself when it dies: fail
# when one is defined (ExecStart or script, not oneshot, not timer-driven)
# with no Restart= or Restart=no. Fix it in system/self-heal.nix, or allow it
# below with the reason. Evaluation only.
#
##############################################################################
{ pkgs, lib, prague }:
let
  services = prague.config.systemd.services;
  # Not long-running, or restarted by their upstream unit file (which the
  # Nix definition does not show).
  allowed = {
    "getty@" = "login console; the upstream unit has Restart=always";
    "serial-getty@" = "login console; the upstream unit has Restart=always";
    "container-getty@" = "login console; the upstream unit has Restart=always";
    "sshd@" = "one instance per SSH connection";
    "auditd" = "the upstream unit has Restart=on-failure";
    "docker" = "the upstream unit has Restart=always";
    "polkit" = "the upstream unit has Restart=on-failure";
    "tailscaled-autoconnect" = "runs once at boot until Tailscale is up, then exits";
    "reload-systemd-vconsole-setup" = "runs once per console setup";
  };
  missing = lib.filter
    (n:
      let s = services.${n}; sc = s.serviceConfig; in
      s.enable
      && (sc.Type or "simple") != "oneshot"
      && ((sc.ExecStart or null) != null || (s.script or "") != "")
      && (s.startAt or [ ]) == [ ]
      && (sc.Restart or "no") == "no"
      && !(allowed ? ${n}))
    (lib.attrNames services);
in
assert lib.assertMsg (missing == [ ]) "restart-policy: these long-running services do not restart when they die: ${lib.concatStringsSep ", " missing}. Add them to system/self-heal.nix (or allow them in tests/restart-policy.nix with a reason).";
pkgs.runCommand "restart-policy" { } "echo ok > $out"
