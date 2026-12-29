##############################################################################
#
# Services — ntfy (push alerts to the operator's phone)
#
# Purpose
# -------
# A self-hosted ntfy server that scripts/notify.sh publishes every alert to,
# beside the email (issue #144): deploy finished, failed or rolled back,
# health failures. The phone's ntfy app subscribes to the "prague" topic.
#
# Access boundary
# ---------------
# - Listens on loopback only; Tailscale Serve publishes it on the tailnet at
#   https://prague.codlet-trench.ts.net:8443. No firewall port is opened.
# - Anonymous access is denied. One declared user, ivali (the phone logs in
#   with its password; the hash is the ntfy_ivali_hash secret), with
#   read-write on every topic (it is the only user), and one publish token (ntfy_publish_token) for
#   notify.sh. Both come from SOPS through a template, never the store.
# - iOS delivers push only through Apple: upstream-base-url sends ntfy.sh a
#   poll request carrying the message ID only; the phone then fetches the
#   message from prague over the tailnet.
#
# Ownership
# ---------
# services.ntfy-sh, sops.templates."ntfy.env", sops.secrets.ntfy_*,
# environment.etc."ivali/ntfy", ivali.tailscale.serve.services.ntfy
#
# Does NOT Own
# ------------
# - What is sent and when (scripts/notify.sh and its callers)
#
##############################################################################

{ config, lib, ... }:

let
  cfg = config.ivali.services.ntfy;
  listen = "127.0.0.1:${toString cfg.port}";
in
{
  options.ivali.services.ntfy = {
    enable = lib.mkEnableOption "the tailnet ntfy server for push alerts";

    port = lib.mkOption {
      type = lib.types.port;
      default = 2586;
      description = "Loopback port ntfy listens on.";
    };

    servePort = lib.mkOption {
      type = lib.types.port;
      default = 8443;
      description = "HTTPS port Tailscale Serve publishes ntfy on.";
    };

    topic = lib.mkOption {
      type = lib.types.strMatching "[A-Za-z0-9_-]+";
      default = "prague";
      description = "Topic notify.sh publishes to and the phone subscribes to.";
    };

    tailnetName = lib.mkOption {
      type = lib.types.str;
      default = "prague.codlet-trench.ts.net";
      description = "This host's MagicDNS name (ntfy's externally visible base URL).";
    };
  };

  config = lib.mkIf cfg.enable {
    services.ntfy-sh = {
      enable = true;
      environmentFile = config.sops.templates."ntfy.env".path;
      settings = {
        listen-http = listen;
        base-url = "https://${cfg.tailnetName}:${toString cfg.servePort}";
        behind-proxy = true;
        auth-default-access = "deny-all";
        # Any topic for ivali, the only user (new-repo #7): a subscription
        # to another topic name was refused as "ivali not authorized".
        # Anonymous access stays denied (deny-all above).
        auth-access = [ "ivali:*:rw" ];
        upstream-base-url = "https://ntfy.sh";
      };
    };

    sops.secrets = {
      ntfy_ivali_hash.sopsFile = ../../secrets/ntfy.yaml;
      # notify.sh runs as root (deployment-health) and as ivali (the GitOps
      # reconciler).
      ntfy_publish_token = {
        sopsFile = ../../secrets/ntfy.yaml;
        owner = "ivali";
        mode = "0400";
      };
    };

    sops.templates."ntfy.env" = {
      content = ''
        NTFY_AUTH_USERS=ivali:${config.sops.placeholder.ntfy_ivali_hash}:user
        NTFY_AUTH_TOKENS=ivali:${config.sops.placeholder.ntfy_publish_token}:notify
      '';
      restartUnits = [ "ntfy-sh.service" ];
    };

    environment.etc."ivali/ntfy".text = ''
      url=http://${listen}
      topic=${cfg.topic}
    '';

    ivali.tailscale.serve = {
      enable = true;
      services.ntfy = {
        path = "/";
        target = "http://${listen}";
        port = cfg.servePort;
        healthCheck = "/v1/health";
        after = [ "ntfy-sh.service" ];
      };
    };
  };
}
