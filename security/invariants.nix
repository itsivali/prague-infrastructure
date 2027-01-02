##############################################################################
#
# Security invariants
#
# Purpose
# -------
# Settings a change must not break by accident: the ones that keep the
# operator able to reach and administer prague, and the network surface.
# They are assertions, so a configuration that breaks one does not
# evaluate: autoship refuses to ship it, CI fails, and the reconciler never
# builds it. To change one on purpose, change the invariant here too, in
# the same change, where it is plain to see.
#
# Ownership
# ---------
# ivali.security.invariants
#
# Responsibilities
# ----------------
# - SSH: on, keys only, no root login, the operator has a key
# - Tailscale on; the firewall on, with no trusted interface but lo
# - The operator is a normal user in wheel, and sudo exists
# - SSH is reachable on Tailscale only (ivali.ssh.tailscaleOnly), never on
#   every interface
# - Open ports: exactly the ones listed below, per interface
#
##############################################################################
{ config, lib, username, ... }:
let
  cfg = config.ivali.security.invariants;
  fw = config.networking.firewall;
  ssh = config.services.openssh;
  user = config.users.users.${username} or { };

  # "tcp 80" entries for a firewall (or one interface of it).
  portsOf = f:
    map (p: "tcp ${toString p}") (f.allowedTCPPorts or [ ])
    ++ map (p: "udp ${toString p}") (f.allowedUDPPorts or [ ])
    ++ map (r: "tcp ${toString r.from}-${toString r.to}") (f.allowedTCPPortRanges or [ ])
    ++ map (r: "udp ${toString r.from}-${toString r.to}") (f.allowedUDPPortRanges or [ ]);

  extra = allowed: actual: lib.subtractLists allowed (lib.unique actual);

  openedGlobally = extra cfg.openPorts.global (portsOf fw);
  openedOn = lib.filterAttrs (_: v: v != [ ]) (lib.mapAttrs
    (name: f: extra (cfg.openPorts.interfaces.${name} or [ ]) (portsOf f))
    fw.interfaces);
in
{
  options.ivali.security.invariants = {
    enable = lib.mkEnableOption "the security invariants (assertions that keep the operator's access and the network surface intact)" // { default = true; };

    openPorts = {
      global = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        # Tailscale's own (3478 STUN, 41641 WireGuard) only.
        default = [ "udp 3478" "udp 41641" ];
        description = ''Ports open on every interface, as "tcp 22" / "udp 41641" / "tcp 1000-2000".'';
      };
      interfaces = lib.mkOption {
        type = lib.types.attrsOf (lib.types.listOf lib.types.str);
        default = {
          # 1714-1764: KDE Connect (tailnet only).
          tailscale0 = [ "tcp 22" "tcp 80" "tcp 443" "tcp 5335" "tcp 8384" "tcp 22000" "tcp 53317" "udp 5335" "udp 22000" "udp 53317" "tcp 1714-1764" "udp 1714-1764" ];
          wlp2s0 = [ "tcp 22000" "tcp 53317" "udp 21027" "udp 22000" "udp 53317" ];
        };
        description = "Ports open on one interface each, in the same form.";
      };
    };
  };

  config.assertions = lib.mkIf cfg.enable [
    {
      assertion = ssh.enable;
      message = "security invariant: services.openssh must stay enabled (it is how prague is reached when the desktop is not).";
    }
    {
      assertion = (ssh.settings.PasswordAuthentication or true) == false && (ssh.settings.KbdInteractiveAuthentication or true) == false;
      message = "security invariant: SSH must stay key-only (PasswordAuthentication and KbdInteractiveAuthentication false).";
    }
    {
      assertion = (ssh.settings.PermitRootLogin or "prohibit-password") == "no";
      message = "security invariant: SSH PermitRootLogin must stay \"no\".";
    }
    {
      assertion = (user.openssh.authorizedKeys.keys or [ ]) != [ ] || (user.openssh.authorizedKeys.keyFiles or [ ]) != [ ];
      message = "security invariant: ${username} must keep at least one SSH authorized key, or key-only SSH locks everyone out.";
    }
    {
      assertion = !(config.ivali.ssh.tailscaleOnly or false) || !(lib.elem "tcp ${toString (config.ivali.ssh.port or 22)}" (portsOf fw));
      message = "security invariant: ivali.ssh.tailscaleOnly is set, but the SSH port is open on every interface (is services.openssh.openFirewall on?).";
    }
    {
      assertion = config.services.tailscale.enable;
      message = "security invariant: Tailscale must stay enabled (the phone app, SSH from the tailnet and the deploy alerts depend on it).";
    }
    {
      assertion = fw.enable;
      message = "security invariant: networking.firewall must stay enabled.";
    }
    {
      assertion = lib.subtractLists [ "lo" ] fw.trustedInterfaces == [ ];
      message = "security invariant: no interface but lo may be trusted (a trusted interface opens every port on it); trusted now: ${toString fw.trustedInterfaces}.";
    }
    {
      assertion = (user.isNormalUser or false) && lib.elem "wheel" (user.extraGroups or [ ]);
      message = "security invariant: ${username} must stay a normal user in wheel, or nobody can administer prague.";
    }
    {
      assertion = config.security.sudo.enable || (config.security.sudo-rs.enable or false);
      message = "security invariant: sudo (or sudo-rs) must stay enabled.";
    }
    {
      assertion = openedGlobally == [ ];
      message = "security invariant: ports opened on every interface that are not in ivali.security.invariants.openPorts.global: ${lib.concatStringsSep ", " openedGlobally}. If that is intended, add them there (security/invariants.nix).";
    }
    {
      assertion = openedOn == { };
      message = "security invariant: ports opened that are not in ivali.security.invariants.openPorts.interfaces: ${lib.concatStringsSep "; " (lib.mapAttrsToList (i: ps: "${i}: ${lib.concatStringsSep ", " ps}") openedOn)}. If that is intended, add them there (security/invariants.nix).";
    }
  ];
}
