# System
#
# The system monitor and desktop integration.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.gui = with pkgs; [ mission-center xdg-utils ];
}
