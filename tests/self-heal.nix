##############################################################################
#
# Self-heal test
#
# Purpose
# -------
# Boot system/self-heal.nix and prove its watcher heals: a stopped or masked
# essential service is started again, a crashed long-running service is
# restarted, a failed oneshot is left alone, and nothing happens while a
# deploy holds /run/deploy.lock.
#
##############################################################################
{ pkgs, lib ? pkgs.lib }:
pkgs.testers.nixosTest {
  name = "self-heal";
  nodes.machine = { ... }: {
    imports = [ ../system/self-heal.nix ];
    networking.hostName = "self-heal";
    system.stateVersion = "26.11";
    ivali.selfHeal.essential = [ "demo.service" ];
    # The test runs the watcher itself; its timer firing mid-test would race.
    systemd.timers.ivali-self-heal.wantedBy = lib.mkForce [ ];
    systemd.services = {
      demo = {
        wantedBy = [ "multi-user.target" ];
        serviceConfig.ExecStart = "${pkgs.coreutils}/bin/sleep infinity";
      };
      crasher = {
        serviceConfig = { ExecStart = "${pkgs.coreutils}/bin/sleep infinity"; Restart = "no"; };
      };
      broken-oneshot = {
        serviceConfig = { Type = "oneshot"; ExecStart = "${pkgs.coreutils}/bin/false"; };
      };
    };
  };

  testScript = ''
    machine.wait_for_unit("demo.service")
    heal = "systemctl start ivali-self-heal.service"

    # A stopped essential service is started again.
    machine.succeed("systemctl stop demo.service")
    machine.succeed(heal)
    machine.wait_for_unit("demo.service")

    # Masked at runtime, then stopped: unmasked and started.
    machine.succeed("systemctl mask --runtime demo.service && systemctl stop demo.service")
    machine.succeed(heal)
    machine.wait_for_unit("demo.service")
    assert machine.succeed("systemctl is-enabled demo.service").strip() != "masked-runtime"

    # A crashed long-running service is restarted; a failed oneshot is not.
    machine.succeed("systemctl start crasher.service && systemctl kill -s KILL crasher.service")
    machine.wait_until_succeeds("systemctl is-failed crasher.service")
    machine.fail("systemctl start broken-oneshot.service")
    machine.succeed(heal)
    machine.wait_for_unit("crasher.service")
    machine.succeed("systemctl is-failed broken-oneshot.service")

    # While a deploy holds the lock, it does nothing.
    machine.succeed("systemctl stop demo.service")
    machine.succeed("systemd-run --unit=fake-deploy ${pkgs.util-linux}/bin/flock /run/deploy.lock ${pkgs.coreutils}/bin/sleep 300")
    machine.wait_until_succeeds("systemctl is-active fake-deploy.service")
    machine.succeed(heal)
    machine.fail("systemctl is-active demo.service")
    machine.succeed("systemctl stop fake-deploy.service")
    machine.succeed(heal)
    machine.wait_for_unit("demo.service")
  '';
}
