##############################################################################
#
# The app catalog (issue #146)
#
# Purpose
# -------
# The one place that decides which GUI and terminal apps prague installs,
# grouped by kind and category:
#
#   gui/   desktop apps: browsers, communication, productivity, media,
#          files, system, development
#   cli/   terminal apps: core, shell, monitoring, git, encryption, cloud,
#          desktop helpers, platform, ai/, developer/
#
# Each category adds packages to ivali.apps.gui or ivali.apps.cli, installed
# once, system-wide, here. Apps whose Home Manager module both configures
# and installs them (programs.bat, programs.firefox, ...) are named in
# ivali.apps.homeManaged instead, so every app is listed here and none is
# installed twice. Check `app-catalog` holds the installed set to
# tests/app-catalog-baseline.txt.
#
# Does NOT own
# ------------
# - App settings (home/*: programs.foot, starship, git config, ...)
# - Tools a service needs to work (restic, tailscale, valkey, security
#   scanners, observability agents, the audio stack, onedrive, caelestia):
#   they stay with that service
# - Fonts and themes
#
##############################################################################

{ config, lib, ... }:

{
  imports = [ ./gui ./cli ];

  options.ivali.apps = {
    gui = lib.mkOption {
      type = lib.types.listOf lib.types.package;
      default = [ ];
      description = "Desktop GUI apps, installed system-wide (packages/gui).";
    };
    cli = lib.mkOption {
      type = lib.types.listOf lib.types.package;
      default = [ ];
      description = "Terminal apps, installed system-wide (packages/cli).";
    };
    homeManaged = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = ''
        Apps installed by the Home Manager module that configures them, by
        package name; listed here so the catalog is complete. Check
        app-catalog verifies Home Manager installs each.
      '';
    };
  };

  config.environment.systemPackages = config.ivali.apps.gui ++ config.ivali.apps.cli;
}
