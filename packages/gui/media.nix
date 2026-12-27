# Media
#
# Video, images and documents.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.gui = with pkgs; [ mpv eog evince ];
}
