# Communication
#
# Zoom (the Microsoft 365 web apps are desktop entries in home/desktop).
# Part of the app catalog (packages/default.nix, issue #146).
{ pkgs, ... }:
let
  # Zoom's CDN refuses curl's default user agent.
  zoom-us = pkgs.zoom-us.override {
    fetchurl = args: pkgs.fetchurl (args // {
      curlOptsList = [
        "-A"
        "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
      ];
    });
  };
in
{
  ivali.apps.gui = [ zoom-us ];
}
