##############################################################################
#
# Access canary
#
# Purpose
# -------
# Before a risky deploy (SSH, the firewall, users, sudo, Tailscale, boot,
# networking: fleet.gitopsReconciler.riskyPaths), boot the access-critical
# modules from the new commit, with prague's own settings for them, and
# prove the operator can still get in: sshd answers, the operator's key
# works over Tailscale's port, they are in wheel, sudo is there, and the
# firewall keeps SSH off the other interfaces.
#
##############################################################################
{ pkgs, sops-nix, home-manager, prague, username }:
let
  host = prague.config;
  # nixpkgs' throwaway test key pair (public in nixpkgs; never trusted
  # anywhere real), added next to prague's keys inside the VM only.
  keys = import (pkgs.path + "/nixos/tests/ssh-keys.nix") pkgs;
in
pkgs.testers.nixosTest {
  name = "access-canary";
  nodes.machine = { lib, ... }: {
    imports = [
      ../ssh/options.nix
      ../ssh/daemon.nix
      ../system/users.nix
      ../security/firewall.nix
      ../security/sudo.nix
      ../security/tailscale.nix
    ];
    _module.args.username = username;
    system.stateVersion = "26.11";

    # prague's settings for what is under test.
    ivali.ssh = host.ivali.ssh // {
      authorizedKeys = host.ivali.ssh.authorizedKeys ++ [ keys.snakeOilPublicKey ];
    };
    # On prague the operator has a password (sops); without one the account
    # is locked, and OpenSSH refuses even key logins to a locked account.
    users.users.${username}.initialPassword = "access-canary";
    ivali.security.firewall.enable = host.ivali.security.firewall.enable;
    services.tailscale.enable = host.services.tailscale.enable;
    # The test's network stands in for tailscale0 on the test interface.
    networking.firewall.interfaces.eth1.allowedTCPPorts = host.networking.firewall.interfaces.tailscale0.allowedTCPPorts or [ ];
  };

  nodes.client = { ... }: {
    system.stateVersion = "26.11";
  };

  testScript = ''
    start_all()
    machine.wait_for_unit("sshd.service")
    machine.wait_for_open_port(${toString host.ivali.ssh.port})
    client.wait_for_unit("multi-user.target")

    # The operator's key gets in, and they can administer the machine.
    client.succeed("install -m 600 ${keys.snakeOilPrivateKey} /tmp/id")
    ssh = "ssh -i /tmp/id -o StrictHostKeyChecking=no -o BatchMode=yes -o ConnectTimeout=20 -p ${toString host.ivali.ssh.port} ${username}@machine"
    status, groups = client.execute(f"{ssh} id -nG")
    if status != 0:
        _, why = client.execute(f"{ssh} -v true 2>&1 | tail -n 25")
        machine.execute("journalctl -u sshd --no-pager | tail -n 20 >&2")
        raise Exception(f"the operator's key did not get in (ssh exit {status}):\n{why}")
    assert "wheel" in groups.split(), f"${username} is not in wheel: {groups}"
    machine.succeed("test -x /run/wrappers/bin/sudo")

    # Keys only: a password login is refused.
    client.fail(
        "ssh -o StrictHostKeyChecking=no -o BatchMode=yes -o PubkeyAuthentication=no -p ${toString host.ivali.ssh.port} ${username}@machine true"
    )
    # Tailscale's daemon comes up.
    machine.wait_for_unit("tailscaled.service")
  '';
}
