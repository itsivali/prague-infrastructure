# Desktop helpers
#
# Clipboard, media keys, brightness, notifications, images and VA-API diagnostics.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ wl-clipboard xclip playerctl brightnessctl libnotify imagemagick libva-utils ];
}
