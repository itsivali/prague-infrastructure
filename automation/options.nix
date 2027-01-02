##############################################################################
#
# Automation Options
#
# Purpose
# -------
# Declares all configuration options consumed by the automation modules,
# including GitOps, reconciler, and notification settings.
#
# Ownership
# ---------
# Willis Ivali <ivali>
#
# Responsibilities
# ----------------
# - Declare fleet.gitops options (repo URL, branch)
# - Declare fleet.gitopsReconciler options (retries, doctor, canary)
# - Declare fleet.notifications options (email, OAuth2)
#
##############################################################################

{ lib
, ...
}:

with lib;

{
  options.fleet = {

    ############################################################
    # GitOps Configuration
    ############################################################

    gitops = {

      repo = mkOption {
        type = types.str;
        default = "";
        example = "git@gitlab.com:willisivali/prague-infrastructure.git";
        description = ''
          Git repository used for GitOps reconciliation.
        '';
      };

      branch = mkOption {
        type = types.str;
        default = "main";
        example = "main";
        description = ''
          Git branch monitored by the GitOps reconciler.
        '';
      };

    };

    ############################################################
    # GitOps Reconciler Configuration
    ############################################################

    gitopsReconciler = {

      maxRetries = mkOption {
        type = types.int;
        default = 3;
        description = "Max retries for transient operations (git fetch, git pull)";
      };

      retryDelay = mkOption {
        type = types.str;
        default = "5";
        description = "Initial retry backoff delay in seconds";
      };

      useIvaliDoctor = mkOption {
        type = types.bool;
        default = true;
        description = ''
          Use ivali doctor for post-deployment health checks.
          Falls back to deployment-health.sh when unavailable.
        '';
      };

      riskyPaths = mkOption {
        type = types.listOf types.str;
        default = [
          "ssh/*"
          "security/*"
          "system/users.nix"
          "networking/*"
          # The host's own DNS goes through Blocky (services/blocky).
          "services/blocky/*"
          "boot/*"
          "hardware/*"
          "hosts/*/profile.nix"
          "hosts/*/hardware*.nix"
          "hosts/*.nix"
          "flake.lock"
        ];
        description = ''
          Globs (relative to the repository; * matches across /) of the
          access-critical files. A deploy that changes one boots the access
          canary (tests/access-canary.nix) before it switches, and after it
          switches waits keepWindow seconds for the operator to keep it
          (the phone's Keep button, the app, `ivali keep`), else it rolls
          back.
        '';
      };

      keepMode = mkOption {
        type = types.enum [ "verify" "ask" "auto" ];
        default = "verify";
        description = ''
          After a risky deploy switches: verify (keep it by itself when
          Tailscale is up, sshd answers on the tailnet address and the
          control plane answers on its tailnet URL; ask only when one does
          not), ask (always wait keepWindow for the operator), or auto
          (always keep; no protection against a lockout).
        '';
      };

      keepWindow = mkOption {
        type = types.ints.between 60 3600;
        default = 600;
        description = "Seconds a risky deploy waits to be kept before it rolls back.";
      };

      minBattery = mkOption {
        type = types.ints.between 0 100;
        default = 30;
        description = "No deploy on battery below this percent (0: never hold back); it waits to be plugged in.";
      };

      canary = mkOption {
        type = types.bool;
        default = false;
        description = ''
          Run a NixOS VM smoke test (canary) before activating a new
          generation. Adds a full VM build + boot to every deploy; set to
          false to deploy directly after flake check + build.
        '';
      };

      gracePeriod = mkOption {
        type = types.int;
        default = 30;
        description = ''
          Seconds to wait after nixos-rebuild switch for services to settle
          before running the post-deployment health gate. Increase on slow
          hardware or for services with long startup times.
        '';
      };

    };

    ############################################################
    # Notification Configuration
    ############################################################

    notifications = {

      email = mkOption {
        type = types.str;
        default = "itsivali@outlook.com";
        example = "admin@example.com";
        description = ''
          Recipient of infrastructure alert email. Written to
          /etc/ivali/notify-to, which scripts/notify.sh prefers over the
          notify_email SOPS secret.
        '';
      };

      resend = {
        enable = mkOption {
          type = types.bool;
          # On as soon as the API key exists in secrets/smtp.yaml (SOPS
          # keeps key names in plaintext, so this needs no decryption).
          default = lib.hasInfix "resend_api_key:" (builtins.readFile ../secrets/smtp.yaml);
          defaultText = lib.literalExpression ''"resend_api_key" is a key of secrets/smtp.yaml'';
          description = ''
            Send alert email through Resend SMTP (smtp.resend.com:465) with
            the API key from the resend_api_key SOPS secret.
          '';
        };

        from = mkOption {
          type = types.str;
          default = "onboarding@resend.dev";
          description = ''
            Sender address. Resend rejects any From that is not on a domain
            verified for the account; onboarding@resend.dev needs no domain
            but only delivers to the address the Resend account is
            registered with.
          '';
        };
      };

    };

  };
}
