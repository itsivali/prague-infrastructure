# Browsers
#
# Google Chrome system-wide; Firefox is installed and set up by home/firefox.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.gui = [ pkgs.google-chrome ];
  ivali.apps.homeManaged = [ "firefox" ];
}
