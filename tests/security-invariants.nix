##############################################################################
#
# Security invariants check
#
# Purpose
# -------
# Prove security/invariants.nix refuses the mistakes it exists for: prague
# as configured evaluates, and each mutation below (one at a time) must not.
# Evaluation only, so it runs in seconds.
#
##############################################################################
{ pkgs, lib, prague, username }:
let
  evaluates = c: (builtins.tryEval (builtins.deepSeq c.config.system.build.toplevel.drvPath true)).success;
  mutated = m: prague.extendModules { modules = [ m ]; };
  mutations = {
    "SSH password login" = { services.openssh.settings.PasswordAuthentication = lib.mkForce true; };
    "SSH root login" = { services.openssh.settings.PermitRootLogin = lib.mkForce "yes"; };
    "sshd off" = { services.openssh.enable = lib.mkForce false; };
    "no SSH key" = { users.users.${username}.openssh.authorizedKeys.keys = lib.mkForce [ ]; };
    "Tailscale off" = { services.tailscale.enable = lib.mkForce false; };
    "firewall off" = { networking.firewall.enable = lib.mkForce false; };
    "trusted wlp2s0" = { networking.firewall.trustedInterfaces = [ "wlp2s0" ]; };
    "out of wheel" = { users.users.${username}.extraGroups = lib.mkForce [ "video" ]; };
    "a stray global port" = { networking.firewall.allowedTCPPorts = [ 6379 ]; };
    "a stray Wi-Fi port" = { networking.firewall.interfaces.wlp2s0.allowedTCPPorts = [ 8080 ]; };
    "SSH open everywhere" = { services.openssh.openFirewall = lib.mkForce true; };
  };
  slipped = lib.attrNames (lib.filterAttrs (_: m: evaluates (mutated m)) mutations);
in
assert lib.assertMsg (evaluates prague) "security-invariants: prague itself fails its invariants";
assert lib.assertMsg (slipped == [ ]) "security-invariants: these mistakes were NOT refused: ${lib.concatStringsSep ", " slipped}";
pkgs.runCommand "security-invariants" { } ''
  echo "prague holds its invariants; refused: ${lib.concatStringsSep ", " (lib.attrNames mutations)}" > $out
''
