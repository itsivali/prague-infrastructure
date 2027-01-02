##############################################################################
#
# Firefox — uBlock Origin's filter lists
#
# Purpose
# -------
# uBlock Origin's lists as the operator chose them (every built-in, ads,
# privacy, malware, multipurpose, cookie-notice, social-widget and
# annoyance list), set by Firefox's system-wide policy file, so Firefox
# applies them at every start and they survive new generations and
# profile resets. uBlock Origin itself is kept installed.
#
# Firefox stays stock: this is /etc/firefox/policies/policies.json, which
# any Firefox on Linux reads, not Home Manager's programs.firefox.policies
# (that wraps the package and replaces the Sync profile; see the
# stock-closure check). Everything else in Firefox still comes from Sync.
#
# Ownership
# ---------
# ivali.desktop.ublockOrigin, environment.etc."firefox/policies/policies.json"
#
##############################################################################
{ config, lib, ... }:
let
  cfg = config.ivali.desktop.ublockOrigin;
  id = "uBlock0@raymondhill.net";
in
{
  options.ivali.desktop.ublockOrigin = {
    enable = lib.mkEnableOption "uBlock Origin's filter lists in Firefox, by policy" // { default = true; };

    filterLists = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      # uBlock Origin's own keys for the lists (its assets.json), in the
      # order its dashboard shows them.
      default = [
        "user-filters"
        # Built-in
        "ublock-filters"
        "ublock-badware"
        "ublock-privacy"
        "ublock-quick-fixes"
        "ublock-unbreak"
        "ublock-experimental"
        # Ads
        "easylist"
        "adguard-generic"
        "adguard-mobile"
        # Privacy
        "easyprivacy"
        "adguard-spyware-url"
        "block-lan"
        # Malware protection, security
        "urlhaus-1"
        "curben-phishing"
        # Multipurpose
        "plowe-0"
        "dpollock-0"
        # Cookie notices
        "fanboy-cookiemonster"
        "ublock-cookies-easylist"
        "adguard-cookies"
        "ublock-cookies-adguard"
        # Social widgets
        "fanboy-social"
        "adguard-social"
        "fanboy-thirdparty_social"
        # Annoyances
        "fanboy-ai-suggestions"
        "easylist-chat"
        "easylist-newsletters"
        "easylist-notifications"
        "easylist-annoyances"
        "adguard-mobile-app-banners"
        "adguard-other-annoyances"
        "adguard-popup-overlays"
        "adguard-widgets"
        "ublock-annoyances"
      ];
      description = "uBlock Origin filter lists, by key (uBlock's assets.json); user-filters keeps the operator's own filters.";
    };
  };

  config = lib.mkIf cfg.enable {
    environment.etc."firefox/policies/policies.json".text = builtins.toJSON {
      policies = {
        ExtensionSettings.${id} = {
          installation_mode = "force_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/ublock-origin/latest.xpi";
        };
        # uBlock Origin's managed settings: the enabled lists, replaced
        # with these at every start.
        "3rdparty".Extensions.${id}.toOverwrite.filterLists = cfg.filterLists;
      };
    };
  };
}
