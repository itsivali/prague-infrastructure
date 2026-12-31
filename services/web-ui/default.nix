##############################################################################
#
# Operations Web UI
#
# Purpose
# -------
# Internal operations API server for NixOS infrastructure management.
# Provides REST API endpoints for health, deployments, services, drift
# detection, and audit logging. Designed to be accessed via Tailscale Serve.
#
# Ownership
# ---------
# services/web-ui
#
# Responsibilities
# ----------------
# - Run the operations API server (ivali api)
# - Expose via Tailscale Serve (optional)
# - Provide health check endpoint for monitoring
# - Manage systemd service lifecycle
#
# Usage
# -----
# ivali.services.webUI = {
#   enable = true;
#   port = 8080;
#   tailscaleServe = true;
# };
#
##############################################################################

{ config, lib, pkgs, ... }:

{
  options.ivali.services.webUI = {
    enable = lib.mkEnableOption "Operations Web UI API server";

    port = lib.mkOption {
      type = lib.types.int;
      default = 8080;
      description = ''
        Port for the operations API server.
        This is the local port the server listens on.
      '';
    };

    address = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1";
      description = ''
        Address to bind the operations API server.
        Use 127.0.0.1 for local-only access (recommended with Tailscale Serve).
        Use 0.0.0.0 to listen on all interfaces (only if firewall is configured).
      '';
    };

    repoPath = lib.mkOption {
      type = lib.types.str;
      default = "/home/ivali/prague-infrastructure";
      description = ''
        Path to the NixOS infrastructure repository.
        Used by the API server for Git operations and deployment.
      '';
    };

    tailscaleServe = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Whether to expose via Tailscale Serve.
        When enabled, the API is accessible at:
        https://{hostname}.{tailnet}/
      '';
    };

    restartableUnits = lib.mkOption {
      type = lib.types.listOf (lib.types.strMatching "[a-zA-Z0-9_.@-]+\\.(service|timer)");
      default = [
        "nginx.service"
        "prometheus.service"
        "grafana.service"
        "loki.service"
        "alertmanager.service"
        "deployment-health.timer"
        "gitops-reconciler.timer"
        "restic-backup.timer"
      ];
      description = ''
        Units POST /api/v1/services/{unit}/restart may restart: the single
        source for both the API (IVALI_API_RESTARTABLE_UNITS) and the polkit
        rule. sshd, tailscaled and NetworkManager are left out on purpose:
        restarting them through an API reached over Tailscale can cut off
        the operator's own access.
      '';
    };

    operators = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule {
        options = {
          role = lib.mkOption {
            type = lib.types.enum [ "viewer" "operator" "admin" ];
            description = ''
              viewer reads state, jobs and events; operator also restarts
              restartableUnits and reads the audit log; admin also deploys
              and rolls back.
            '';
          };
          tokenSecret = lib.mkOption {
            type = lib.types.strMatching "api_[a-z0-9_]+";
            description = ''
              Key in secrets/web-ui.yaml holding this operator's bearer token
              (at least 32 characters, not shared with another operator).
              Named api_*: the ivali-api AppArmor profile reads only those.
            '';
          };
          signingKeySecret = lib.mkOption {
            type = lib.types.nullOr (lib.types.strMatching "api_[a-z0-9_]+");
            default = null;
            description = ''
              Key in secrets/web-ui.yaml holding this operator's signing key
              (issue #134): its mutations are signed with it and verified
              against it; it is never sent. Required for the operator and
              admin roles; at least 32 characters, equal to no token and not
              shared with another operator.
            '';
          };
          tailscaleLogin = lib.mkOption {
            type = lib.types.nullOr lib.types.str;
            default = null;
            example = "itsivali@outlook.com";
            description = ''
              The tailnet user (Tailscale-User-Login) who is this operator on
              the Tailscale Serve socket (issue #145): the phone web app's
              caller. Its mutations need the operator PIN. Unique.
            '';
          };
        };
      });
      default = { };
      description = ''
        The API's callers (issue #123), by name (^[a-z][a-z0-9_-]{0,31}$).
        `ivali` (admin, token secret api_token) is always present; its role
        and secret can be overridden, and operators added beside it.
        The operator's name is the actor of the jobs, audit entries and
        deployment records it causes. The API refuses to start with an
        invalid set (short or shared tokens).
      '';
    };

    pinHashSecret = lib.mkOption {
      type = lib.types.str;
      default = "api_pin_hash";
      description = ''
        Key in secrets/web-ui-pin.yaml holding the bcrypt hash of the
        operator PIN that tailnet (web app) mutations carry (issue #145).
      '';
    };

    webApp = lib.mkOption {
      type = lib.types.nullOr lib.types.package;
      default = if config.ivali.services.webUI.tailscaleServe then pkgs.callPackage ./app/package.nix { } else null;
      defaultText = lib.literalExpression "if tailscaleServe then the app in ./app else null";
      description = ''
        The phone web app's built files, served at / (issues #145, #150):
        by default the React app in ./app whenever the API is on the
        tailnet.
      '';
    };

    publicStatus.enable = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = ''
        Publish a read-only status to the internet through Tailscale Funnel
        (issue #157), for the project page: https://{hostname}.{tailnet}:10000/status.
        The API answers it on a separate socket with one route, GET /status
        (overall state, generation, short commit, uptime, each check's name
        and pass/fail; cached 30 s), no identity and no actions. The control
        plane on 443 stays tailnet only. Needs the tailnet policy to grant
        this node the funnel attribute, or the Funnel unit fails.

        New-repo #8: Funnel runs on a separate tailnet node (publicStatus.
        nodeName, its own tailscaled in userspace networking, tagged
        tag:public-status), so this host's own name never gets public DNS
        and stays tailnet-only on every device: the URL is
        https://{nodeName}.{tailnet}:10000/status.
      '';
    };

    publicStatus.nodeName = lib.mkOption {
      type = lib.types.strMatching "[a-z0-9-]+";
      default = "${config.networking.hostName}-status";
      defaultText = lib.literalExpression ''"''${networking.hostName}-status"'';
      description = "Tailnet name of the Funnel-only node that publishes the public status.";
    };

    publicStatus.authKeySecret = lib.mkOption {
      type = lib.types.str;
      default = "tailscale_status_authkey";
      description = ''
        Key in secrets/tailscale.yaml: a one-time auth key tagged
        tag:public-status, used only on the node's first join (its state
        persists in /var/lib/tailscale-status).
      '';
    };

    focusModes = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule ({ name, ... }: {
        options = {
          label = lib.mkOption { type = lib.types.str; default = name; description = "Shown name, e.g. Do Not Disturb."; };
          order = lib.mkOption { type = lib.types.int; default = 50; description = "Position in the phone app and Settings."; };
          icon = lib.mkOption { type = lib.types.str; default = "do_not_disturb_on"; description = "Material Symbols icon name."; };
          color = lib.mkOption { type = lib.types.strMatching "#[0-9a-fA-F]{6}"; default = "#7c6cf0"; description = "Tile colour."; };
          silence = lib.mkOption { type = lib.types.bool; default = true; description = "Silence notification popups (they still collect in the list)."; };
          allow = lib.mkOption {
            type = lib.types.listOf lib.types.str;
            default = [ ];
            description = "Apps (notification app names or desktop entries, any case) that still pop up while silenced. Urgent notifications always do.";
          };
          keepAwake = lib.mkOption { type = lib.types.bool; default = false; description = "Keep the screen from idling (Caelestia's idle inhibitor)."; };
          gameMode = lib.mkOption { type = lib.types.bool; default = false; description = "Caelestia game mode."; };
          brightness = lib.mkOption { type = lib.types.nullOr (lib.types.ints.between 1 100); default = null; description = "Screen brightness, percent."; };
          volume = lib.mkOption { type = lib.types.nullOr lib.types.float; default = null; description = "Output volume, 0 to 1."; };
          mute = lib.mkOption { type = lib.types.nullOr lib.types.bool; default = null; description = "Mute or unmute the output."; };
          pauseMedia = lib.mkOption { type = lib.types.bool; default = false; description = "Pause every media player."; };
          workspace = lib.mkOption { type = lib.types.ints.between 0 10; default = 0; description = "Switch to this workspace (0: stay)."; };
          launch = lib.mkOption { type = lib.types.listOf lib.types.str; default = [ ]; description = "Desktop entry IDs to open, e.g. firefox.desktop."; };
          onEnter = lib.mkOption { type = lib.types.lines; default = ""; description = "Extra shell (bash -lc) when the mode starts."; };
          onExit = lib.mkOption { type = lib.types.lines; default = ""; description = "Extra shell (bash -lc) when the mode ends."; };
          shortcutNames = lib.mkOption {
            type = lib.types.listOf lib.types.str;
            default = [ ];
            description = "iPhone Focus names that select this mode from an iOS Shortcuts automation, besides its name and label.";
          };
        };
      }));
      default = { };
      description = ''
        iPhone-style Focus modes, by name (^[a-z][a-z0-9-]{0,23}$): the phone
        app, schedules, iOS Shortcuts (POST /api/v1/focus/shortcut) and
        `ivali focus` / Settings -> Focus on the laptop switch them. Written
        to /etc/ivali/focus-modes.json.
      '';
    };

    routines = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule {
        options = {
          description = lib.mkOption {
            type = lib.types.str;
            default = "";
            description = "What the routine does, shown in the phone app.";
          };
          command = lib.mkOption {
            type = lib.types.str;
            description = ''
              The shell command line (bash -lc), run as the API's user in
              the user session, from the home directory, for at most 30
              minutes.
            '';
          };
        };
      });
      default = { };
      example = lib.literalExpression ''
        {
          focus = { description = "Mute, dim and start a timer"; command = "wpctl set-mute @DEFAULT_AUDIO_SINK@ 1; brightnessctl set 40%"; };
        }
      '';
      description = ''
        Named routines the phone app may run (issue #170), by name
        (^[a-z0-9][a-z0-9-]{0,39}$): POST /api/v1/routines/{name}/run, for
        operators and admins. The command is not shown to the phone.
      '';
    };

    openFirewall = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = ''
        Whether to open the API port in the firewall.
        Only enable this if you need direct access without Tailscale.
      '';
    };
  };

  config =
    let
      cfg = config.ivali.services.webUI;
      tokenSecrets = lib.unique (lib.mapAttrsToList (_: o: o.tokenSecret) cfg.operators);
      tailnetSocket = "/run/operations-web-ui/tailnet.sock";
      publicSocket = "/run/operations-web-ui/public.sock";
      publicOn = cfg.tailscaleServe && cfg.publicStatus.enable;
      # The Funnel-only node's tailscaled (new-repo #8).
      statusSocket = "/run/tailscale-status/tailscaled.sock";
      tsStatus = "${pkgs.tailscale}/bin/tailscale --socket=${statusSocket}";
      signingSecrets = lib.unique (lib.filter (x: x != null) (lib.mapAttrsToList (_: o: o.signingKeySecret) cfg.operators));
      # Names, roles and token paths only; the tokens stay in SOPS.
      operatorManifest = pkgs.writeText "ivali-api-operators.json" (builtins.toJSON
        (lib.mapAttrsToList
          (name: o: {
            inherit name;
            inherit (o) role;
            token_file = config.sops.secrets.${o.tokenSecret}.path;
          } // lib.optionalAttrs (o.signingKeySecret != null) {
            signing_key_file = config.sops.secrets.${o.signingKeySecret}.path;
          } // lib.optionalAttrs (o.tailscaleLogin != null) {
            tailscale_login = o.tailscaleLogin;
          })
          cfg.operators));
    in
    lib.mkIf cfg.enable {
      # The API (User=ivali, NoNewPrivileges) cannot use sudo (issue #121).
      # Polkit lets it start exactly the GitOps reconciler, restart only
      # cfg.restartableUnits, and reboot or power off the laptop (#154), over
      # D-Bus. Rollback goes through the
      # gitops-activate request boundary instead (ReadWritePaths below).
      # The markers let the `api-polkit` check test this rule on its own.
      # For `ivali phone` (Settings -> Phone & control plane on the laptop).
      environment.etc."ivali/phone.json".text = builtins.toJSON {
        app_url = lib.optionalString (cfg.tailscaleServe && config.ivali.tailscale.tailnetDomain != null)
          "https://${config.networking.hostName}.${config.ivali.tailscale.tailnetDomain}/";
        push_topic = lib.optionalString config.ivali.services.ntfy.enable config.ivali.services.ntfy.topic;
      };

      # The Focus modes as operations.FocusMode JSON, in display order.
      environment.etc."ivali/focus-modes.json".text = builtins.toJSON (map
        (name:
          let m = cfg.focusModes.${name}; in
          {
            inherit name;
            inherit (m) label icon color silence allow launch;
            keep_awake = m.keepAwake;
            game_mode = m.gameMode;
            pause_media = m.pauseMedia;
            shortcut_names = m.shortcutNames;
            on_enter = m.onEnter;
            on_exit = m.onExit;
          }
          // lib.optionalAttrs (m.brightness != null) { inherit (m) brightness; }
          // lib.optionalAttrs (m.volume != null) { inherit (m) volume; }
          // lib.optionalAttrs (m.mute != null) { inherit (m) mute; }
          // lib.optionalAttrs (m.workspace > 0) { inherit (m) workspace; })
        (lib.sort
          (a: b: let x = cfg.focusModes.${a}; y = cfg.focusModes.${b}; in if x.order == y.order then a < b else x.order < y.order)
          (lib.attrNames cfg.focusModes)));

      security.polkit.extraConfig = ''
        // ivali-api:begin
        polkit.addRule(function(action, subject) {
          if (subject.user != "ivali") {
            return polkit.Result.NOT_HANDLED;
          }
          // Laptop actions (#154): reboot and power off, also with other
          // sessions open; never past an inhibitor (no *-ignore-inhibit).
          var power = [
            "org.freedesktop.login1.reboot",
            "org.freedesktop.login1.reboot-multiple-sessions",
            "org.freedesktop.login1.power-off",
            "org.freedesktop.login1.power-off-multiple-sessions"
          ];
          if (power.indexOf(action.id) >= 0) {
            return polkit.Result.YES;
          }
          if (action.id != "org.freedesktop.systemd1.manage-units") {
            return polkit.Result.NOT_HANDLED;
          }
          var unit = action.lookup("unit"), verb = action.lookup("verb");
          if (unit == "gitops-reconciler.service" && verb == "start") {
            return polkit.Result.YES;
          }
          var restartable = ${builtins.toJSON cfg.restartableUnits};
          if (verb == "restart" && restartable.indexOf(unit) >= 0) {
            return polkit.Result.YES;
          }
          return polkit.Result.NOT_HANDLED;
        });
        // ivali-api:end
      '';

      # Validate configuration
      assertions = [
        {
          assertion = cfg.operators != { };
          message = "ivali.services.webUI.operators: at least one operator is required";
        }
        {
          assertion = lib.all (n: builtins.match "[a-z][a-z0-9_-]{0,31}" n != null) (lib.attrNames cfg.operators);
          message = "ivali.services.webUI.operators: names must match ^[a-z][a-z0-9_-]{0,31}$";
        }
        {
          assertion = lib.all (o: o.role == "viewer" || o.signingKeySecret != null) (lib.attrValues cfg.operators);
          message = "ivali.services.webUI.operators: operators and admins need a signingKeySecret (issue #134)";
        }
        {
          assertion = lib.all (k: !(builtins.elem k tokenSecrets)) signingSecrets;
          message = "ivali.services.webUI.operators: a signing key secret cannot also be a token secret";
        }
        {
          assertion = builtins.length signingSecrets
            == builtins.length (lib.filter (o: o.signingKeySecret != null) (lib.attrValues cfg.operators));
          message = "ivali.services.webUI.operators: each operator needs its own signingKeySecret";
        }
        {
          assertion = lib.all (n: builtins.match "[a-z][a-z0-9-]{0,23}" n != null) (lib.attrNames cfg.focusModes);
          message = "ivali.services.webUI.focusModes: names must match ^[a-z][a-z0-9-]{0,23}$";
        }
        {
          assertion = lib.all (n: builtins.match "[a-z0-9][a-z0-9-]{0,39}" n != null) (lib.attrNames cfg.routines);
          message = "ivali.services.webUI.routines: names must match ^[a-z0-9][a-z0-9-]{0,39}$";
        }
        {
          assertion = cfg.port > 0 && cfg.port < 65536;
          message = "Port must be between 1 and 65535";
        }
        {
          assertion = cfg.tailscaleServe -> (config.services.tailscale.enable or false);
          message = "Tailscale Serve requires Tailscale to be enabled";
        }
      ];

      # The primary user is always an operator (merged with any others).
      # Its signing key is the former shared HMAC secret (issue #134).
      ivali.services.webUI.operators.ivali = lib.mapAttrs (_: lib.mkDefault) {
        role = "admin";
        tokenSecret = "api_token";
        signingKeySecret = "api_hmac_secret";
      };

      # Each operator's bearer token and signing key; behind Tailscale Serve,
      # the operator PIN's bcrypt hash (issue #145).
      sops.secrets = lib.genAttrs (tokenSecrets ++ signingSecrets)
        (_: {
          sopsFile = ../../secrets/web-ui.yaml;
          owner = "ivali";
          mode = "0400";
        })
      // lib.optionalAttrs cfg.tailscaleServe {
        ${cfg.pinHashSecret} = {
          sopsFile = ../../secrets/web-ui-pin.yaml;
          owner = "ivali";
          mode = "0400";
        };
      }
      # The Funnel-only node's one-time auth key (new-repo #8).
      // lib.optionalAttrs publicOn {
        ${cfg.publicStatus.authKeySecret} = {
          sopsFile = ../../secrets/tailscale.yaml;
          owner = "root";
          mode = "0400";
        };
      };

      systemd.services.operations-web-ui = {
        description = "Operations Web UI API Server";
        after = [ "network-online.target" ];
        wants = [ "network-online.target" ];
        wantedBy = [ "multi-user.target" ];

        path = with pkgs; [
          bash
          coreutils
          git
          nix
          nixos-rebuild
          systemd
          curl
          procps
        ];

        environment = {
          HOST_NAME = config.networking.hostName;
          REPO_DIR = cfg.repoPath;
          API_ADDR = "${cfg.address}:${toString cfg.port}";
          IVALI_API_OPERATORS_FILE = "${operatorManifest}";
        };

        preStart = ''
          # Validate required tools exist
          for cmd in git nix nixos-rebuild systemctl; do
            if ! command -v "$cmd" >/dev/null 2>&1; then
              echo "[operations-web-ui] WARNING: Required command '$cmd' not found in PATH"
            fi
          done

          # Validate repository path exists
          if [ ! -d "${cfg.repoPath}" ]; then
            echo "[operations-web-ui] ERROR: Repository path does not exist: ${cfg.repoPath}"
            exit 1
          fi

          echo "[operations-web-ui] Starting operations API on ${cfg.address}:${toString cfg.port}"
          echo "[operations-web-ui] Repository: ${cfg.repoPath}"
          echo "[operations-web-ui] Tailscale Serve: ${if cfg.tailscaleServe then "enabled" else "disabled"}"
        '';

        environment = {
          IVALI_API_JOBS_DIR = "/var/lib/ivali-api/jobs";
          IVALI_API_RESTARTABLE_UNITS = lib.concatStringsSep "," cfg.restartableUnits;
          # The packaged rollback.sh (with its lib/), never the working
          # copy's (issue #125).
          IVALI_API_ROLLBACK_SCRIPT = "${../../scripts}/rollback.sh";
          # Tailscale Serve's socket and the PIN for its callers, and the
          # phone web app (issue #145).
          IVALI_API_TAILNET_SOCKET = lib.mkIf cfg.tailscaleServe tailnetSocket;
          IVALI_API_PIN_HASH_FILE = lib.mkIf cfg.tailscaleServe config.sops.secrets.${cfg.pinHashSecret}.path;
          IVALI_API_WEB_DIR = lib.mkIf (cfg.webApp != null) "${cfg.webApp}";
          # Screenshots of the desktop session (laptop actions, #154).
          IVALI_API_GRIM = "${pkgs.grim}/bin/grim";
          # Routines the phone may run (issue #170); desktop automation and
          # the repository's fetch, pull and checks run in the user session
          # through systemd-run --user, outside this unit's sandbox.
          IVALI_API_ROUTINES_FILE = "${pkgs.writeText "ivali-api-routines.json" (builtins.toJSON cfg.routines)}";
          # Focus modes; the active one is focus.json in the state directory,
          # shared with `ivali focus` (Settings -> Focus).
          IVALI_API_FOCUS_MODES_FILE = "/etc/ivali/focus-modes.json";
          # The public read-only status socket (issue #157).
          IVALI_API_PUBLIC_SOCKET = lib.mkIf publicOn publicSocket;
          # The app's origin on the tailnet (issue #151): browsers send it on
          # the app's module script, stylesheet and every POST.
          IVALI_API_ALLOWED_ORIGINS = lib.mkIf (cfg.tailscaleServe && config.ivali.tailscale.tailnetDomain != null)
            "https://${config.networking.hostName}.${config.ivali.tailscale.tailnetDomain}";
          # Finished jobs are pushed to the phone through ntfy, as
          # notify.sh's alerts are; a tap opens the app's Jobs section.
          IVALI_API_NTFY_FILE = lib.mkIf config.ivali.services.ntfy.enable "/etc/ivali/ntfy";
          IVALI_API_NTFY_TOKEN_FILE = lib.mkIf config.ivali.services.ntfy.enable config.sops.secrets.ntfy_publish_token.path;
          IVALI_API_APP_URL = lib.mkIf (cfg.tailscaleServe && config.ivali.tailscale.tailnetDomain != null)
            "https://${config.networking.hostName}.${config.ivali.tailscale.tailnetDomain}/";
        };

        serviceConfig = {
          Type = "simple";
          User = "ivali";
          ExecStart = "${pkgs.bash}/bin/sh -c '${pkgs.coreutils}/bin/env PATH=/run/current-system/sw/bin ivali api --addr ${cfg.address}:${toString cfg.port}'";
          Restart = "on-failure";
          RestartSec = "5s";

          # Graceful shutdown
          TimeoutStopSec = "30s";
          KillMode = "control-group";
          KillSignal = "SIGTERM";

          # Logging
          SyslogIdentifier = "operations-web-ui";
          StandardOutput = "journal";
          StandardError = "journal";

          # Hardening
          NoNewPrivileges = true;
          PrivateTmp = true;
          ProtectSystem = "strict";
          ProtectHome = "read-only";
          # Entries without "-" must exist at start, or systemd fails the
          # unit at NAMESPACE before it runs (issue #126; the api-on-prague
          # check enforces it). /var/lib/deployment (and its audit/) is a
          # StateDirectory below; the others belong to units that may not
          # run on this host.
          ReadWritePaths = [
            "/var/lib/deployment"
            "-/var/lib/observability"
            "/run/deploy.lock"
            "/tmp"
            # Rollback writes its activation request here (gitops-activate).
            "-/var/lib/gitops-activate"
          ] ++ lib.optionals cfg.tailscaleServe [
            "-/var/lib/tailscale-metrics"
          ];

          # ivali-api: durable job records (issue #121).
          StateDirectory = [ "deployment" "ivali-api" ];
          # The Tailscale Serve socket's directory (issue #145): private, so
          # only the API's user and root (tailscaled) reach the socket.
          RuntimeDirectory = "operations-web-ui";
          RuntimeDirectoryMode = "0700";

          # Restrict system calls
          SystemCallFilter = [ "@system-service" "~@privileged" "~@resources" ];
          SystemCallArchitectures = "native";

          # Restrict socket address families to inet (TCP/UDP) and unix (systemd/D-Bus)
          RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];

          # No AppArmor profile (issue #127, operator decision 2026-12-24): under

          # NoNewPrivileges AppArmor refuses every exec transition, and the

          # ivali-api profile ran each tool it needs (systemctl, journalctl, git,

          # nix, rollback.sh) through `ux`, so the unit could not exec anything

          # ("Operation not permitted"). NoNewPrivileges and the sandbox above

          # stay; the profile's one protection beyond them is kept here. A working

          # (ix-based) profile is follow-up work, tested under NoNewPrivileges.

          InaccessiblePaths = [ "-/home/ivali/.ssh" "-/home/ivali/.gnupg" ];
        };

        # Health check for systemd
        unitConfig = {
          StartLimitIntervalSec = "5min";
          StartLimitBurst = 5;
        };
      };

      # Configure Tailscale Serve for the Web UI
      ivali.tailscale.serve = lib.mkIf cfg.tailscaleServe {
        enable = true;
        services = {
          "web-ui" = {
            path = "/";
            # The tailnet socket, where Serve's identity header is trusted
            # (issue #145); the TCP port stays loopback-only for local tools.
            target = "unix:${tailnetSocket}";
            port = 443;
            healthCheck = "/api/v1/health";
            after = [ "operations-web-ui.service" ];
          };
        } // lib.optionalAttrs publicOn {
          # Issue #157: only the public socket is on the internet. New-repo
          # #8: published by the separate prague-status node, not by this
          # host's own identity.
          "public-status-node" = {
            path = "/";
            target = "unix:${publicSocket}";
            port = 10000;
            funnel = true;
            socket = statusSocket;
            healthCheck = "/status";
            after = [ "operations-web-ui.service" "tailscale-status-up.service" ];
          };
        };
      };

      # The Funnel-only node (new-repo #8): a second tailscaled with its own
      # state and socket, in userspace networking (no TUN, no routes), joined
      # once with a tag:public-status auth key. The tag has no ACL rules: it
      # reaches nothing on the tailnet; it only serves Funnel.
      systemd.services.tailscaled-status = lib.mkIf publicOn {
        description = "Tailscale for ${cfg.publicStatus.nodeName} (public status Funnel node)";
        after = [ "network-online.target" ];
        wants = [ "network-online.target" ];
        wantedBy = [ "multi-user.target" ];
        serviceConfig = {
          ExecStart = "${pkgs.tailscale}/bin/tailscaled --statedir=/var/lib/tailscale-status --socket=${statusSocket} --tun=userspace-networking --port=0";
          StateDirectory = "tailscale-status";
          StateDirectoryMode = "0700";
          RuntimeDirectory = "tailscale-status";
          RuntimeDirectoryMode = "0755";
          Restart = "on-failure";
          RestartSec = "5s";
        };
      };

      systemd.services.tailscale-status-up = lib.mkIf publicOn {
        description = "Join ${cfg.publicStatus.nodeName} to the tailnet (once)";
        after = [ "tailscaled-status.service" ];
        requires = [ "tailscaled-status.service" ];
        wantedBy = [ "multi-user.target" ];
        path = [ pkgs.jq pkgs.coreutils ];
        serviceConfig = {
          Type = "oneshot";
          RemainAfterExit = true;
        };
        script = ''
          for i in $(seq 1 30); do
            ${tsStatus} status --json >/dev/null 2>&1 && break
            sleep 1
          done
          state="$(${tsStatus} status --json 2>/dev/null | jq -r '.BackendState // ""')"
          if [ "$state" = "Running" ]; then
            echo "${cfg.publicStatus.nodeName} already joined"
            exit 0
          fi
          ${tsStatus} up --auth-key=file:${config.sops.secrets.${cfg.publicStatus.authKeySecret}.path} --hostname=${cfg.publicStatus.nodeName} --advertise-tags=tag:public-status --accept-dns=false --accept-routes=false
        '';
      };

      # Open firewall port if requested
      networking.firewall = lib.mkIf (cfg.openFirewall && !cfg.tailscaleServe) {
        allowedTCPPorts = [ cfg.port ];
      };
    };
}
