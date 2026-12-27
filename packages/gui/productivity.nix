# Productivity
#
# Notes, documents and the text editor.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.gui = with pkgs; [ obsidian notion-app-enhanced gnome-text-editor ];
}
