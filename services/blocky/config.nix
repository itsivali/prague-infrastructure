##############################################################################
#
# Services Blocky — DNS Proxy & Ad-Blocker
#
# Purpose
# -------
# Privacy-focused DNS proxy with ad/tracker/malware blocking for the
# tailnet. Tailnet clients query port 53 on tailscale0, which nftables
# redirects to Blocky on 5335 (systemd-resolved owns 127.0.0.53:53).
# Prometheus metrics on port 4000.
#
# Ownership
# ---------
# services/blocky
#
# Does NOT Own
# ------------
# - Firewall policy (security/firewall.nix) — only the blocky ports on
#   tailscale0 are opened here (the same tailscale0-only pattern as the other tailnet services).
# - AppArmor profile (security/apparmor.nix) — the blocky profile is
#   defined there and attached here.
# - Prometheus scrape registration (observability/prometheus.nix) — the
#   blocky job is owned by the observability module.
#
# Security model
# --------------
# * Blocky binds all interfaces on 5335 but the firewall only opens
#   it on `tailscale0` — the same pattern used for SSH and RDP. The
#   service stays unreachable from the public internet.
# * Runs with the nixpkgs hardened service config (DynamicUser,
#   ProtectSystem=strict, NoNewPrivileges, SystemCallFilter) plus an
#   AppArmor profile.
#
# Usage
# -----
#   ivali.services.blocky = {
#     enable = true;
#     upstreams = [ "1.1.1.1" "9.9.9.9" ];
#   };
#
##############################################################################

{ config, lib, ... }:

let
  cfg = config.ivali.services.blocky;
in
{
  options.ivali.services.blocky = {
    enable = lib.mkEnableOption "Blocky DNS proxy and ad-blocker";

    port = lib.mkOption {
      type = lib.types.port;
      default = 53;
      description = ''
        DNS port tailnet clients query (on tailscale0). nftables redirects it
        to `listenPort`.
      '';
    };

    listenPort = lib.mkOption {
      type = lib.types.port;
      default = 5335;
      description = ''
        Port Blocky actually binds. Not 53: systemd-resolved owns
        127.0.0.53:53 and 127.0.0.54:53, so binding :53 fails. Not 5353:
        that is mDNS (Avahi).
      '';
    };

    metricsPort = lib.mkOption {
      type = lib.types.port;
      default = 4000;
      description = "HTTP port for Blocky's Prometheus metrics endpoint.";
    };

    upstreams = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      # Cloudflare, encrypted (DNS over HTTPS), by IP so no lookup is
      # needed to reach it; Cloudflare validates DNSSEC.
      default = [ "https://1.1.1.1/dns-query" "https://1.0.0.1/dns-query" ];
      example = [ "https://1.1.1.1/dns-query" "tcp-tls:1.0.0.1:853" ];
      description = ''
        Upstream DNS resolvers Blocky forwards queries to.
        Supports plain DNS, DoH (https://) and DoT (tcp-tls://).
      '';
    };

    blocklists = lib.mkOption {
      type = lib.types.attrsOf (lib.types.listOf lib.types.str);
      # uBlock Origin's defaults, as DNS lists: its ad and privacy lists
      # (EasyList, EasyPrivacy, uBO's own) are in HaGeZi Pro and OISD Big;
      # Peter Lowe's list is one of uBO's defaults; HaGeZi TIF stands in for
      # its malware lists; pop-up ads are the DNS side of its annoyances.
      default = {
        ads = [
          "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/pro-onlydomains.txt"
          "https://big.oisd.nl/domainswild2"
          "https://pgl.yoyo.org/adservers/serverlist.php?hostformat=hosts&showintro=0&mimetype=plaintext"
        ];
        annoyances = [
          "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/popupads-onlydomains.txt"
        ];
        threats = [
          "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/tif.medium-onlydomains.txt"
        ];
        content = [
          "https://raw.githubusercontent.com/StevenBlack/hosts/master/alternates/fakenews-gambling-porn/hosts"
        ];
        # Firefox's canary: when this does not resolve, Firefox does not turn
        # on its own DNS-over-HTTPS, which would go around Blocky.
        doh-canary = [ "use-application-dns.net" ];
      };
      description = ''
        Denylists by group: URLs of domain lists (hosts, plain or wildcard
        format), or inline domains. Downloaded at startup and every hour.
        See https://filterlists.com for candidates.
      '';
    };

    allow = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "s.youtube.com" "*.example.org" ];
      description = "Domains never blocked (a site a list breaks); wildcards allowed.";
    };

    systemResolver = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Route this host's own DNS through Blocky: systemd-resolved forwards
        every query (but the tailnet's, which stay with Tailscale) to it, and
        NetworkManager takes no DNS servers from DHCP, so nothing goes
        around it.
      '';
    };

    tailscaleOnly = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Restrict the DNS port to the Tailscale interface. When disabled,
        the port is opened on all interfaces — not recommended.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    services.blocky = {
      enable = true;
      settings = {
        ports = {
          dns = cfg.listenPort;
          # Metrics and the API (which can turn blocking off): localhost only.
          http = "127.0.0.1:${toString cfg.metricsPort}";
        };
        log.level = "warn";

        upstreams.groups = {
          default = cfg.upstreams;
        };

        blocking = {
          denylists = lib.mapAttrs (_: ls: map (l: if lib.hasInfix "://" l then l else l + "\n") ls) cfg.blocklists;
          allowlists = lib.genAttrs (lib.attrNames cfg.blocklists) (_: lib.optional (cfg.allow != [ ]) (lib.concatStringsSep "\n" cfg.allow + "\n"));
          clientGroupsBlock.default = lib.attrNames cfg.blocklists;
          # At boot blocky can start before Wi-Fi has an address: answer at
          # once, fetch the lists in the background and keep retrying for
          # ~2.5 min, then every hour; not an empty denylist for 4 h.
          loading = {
            strategy = "fast";
            refreshPeriod = "1h";
            downloads = {
              attempts = 10;
              cooldown = "15s";
              # The big lists (HaGeZi Pro, OISD) are several MB: the 5 s
              # default cut them off mid-file on this connection, leaving
              # a tenth of each loaded.
              timeout = "2m";
            };
          };
        };

        prometheus.enable = true;
        # Popular names answered from cache, refreshed before they expire.
        caching.prefetching = true;
      };
    };

    # This host's own DNS through Blocky (systemResolver).
    services.resolved.settings.Resolve = lib.mkIf cfg.systemResolver {
      DNS = lib.mkForce [ "127.0.0.1:${toString cfg.listenPort}" ];
      # All names but the tailnet's (tailscale0 claims ~ts.net) go here.
      Domains = [ "~." ];
      # Blocky talks to the upstreams; local TLS to it would only fail.
      DNSOverTLS = lib.mkForce "no";
      # No DNSSEC validation here: Blocky does not pass the signatures
      # through, so resolved rejected whole zones ("com IN DS:
      # no-signature") and gitlab.com stopped resolving once Blocky was the
      # only server (a health check rolled that deploy back, 2027-01-02).
      # The upstream, Cloudflare, validates DNSSEC itself.
      DNSSEC = lib.mkForce "false";
    };
    # NetworkManager hands resolved no DNS at all (not the router's from
    # DHCP, which a per-link server would let queries go around Blocky by):
    # a Wi-Fi profile's own ignore-auto-dns=no wins over a global default,
    # so the defaults alone did not do it. Tailscale sets tailscale0's DNS
    # in resolved itself, not through NetworkManager.
    networking.networkmanager.dns = lib.mkIf cfg.systemResolver (lib.mkForce "none");

    # ── Tailnet DNS: tailscale0:port -> listenPort ────────────────────────
    # Redirect happens at prerouting (dstnat), before the input filter, so
    # the firewall below must open listenPort, not port.
    networking.nftables.tables.ivali-blocky = {
      family = "inet";
      content = ''
        chain prerouting {
          type nat hook prerouting priority dstnat; policy accept;
          iifname "tailscale0" udp dport ${toString cfg.port} redirect to :${toString cfg.listenPort}
          iifname "tailscale0" tcp dport ${toString cfg.port} redirect to :${toString cfg.listenPort}
        }
      '';
    };

    # `redirect` needs nft_redir. Load it at boot: security.lockKernelModules
    # disables module loading afterwards, and the ruleset would fail to load.
    boot.kernelModules = [ "nft_redir" ];

    # ── Firewall: DNS on Tailscale only (mirrors ssh/daemon.nix and RDP) ──
    networking.firewall.interfaces.tailscale0.allowedTCPPorts =
      lib.mkIf cfg.tailscaleOnly [ cfg.listenPort ];
    networking.firewall.interfaces.tailscale0.allowedUDPPorts =
      lib.mkIf cfg.tailscaleOnly [ cfg.listenPort ];
    networking.firewall.allowedTCPPorts =
      lib.mkIf (!cfg.tailscaleOnly) [ cfg.listenPort ];
    networking.firewall.allowedUDPPorts =
      lib.mkIf (!cfg.tailscaleOnly) [ cfg.listenPort ];

    # ── AppArmor confinement ──────────────────────────────────────────────
    systemd.services.blocky.serviceConfig.AppArmorProfile =
      lib.mkIf (config.security.apparmor.enable or false) "blocky";
  };
}
