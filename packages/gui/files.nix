# Files
#
# The file manager. LocalSend comes with programs.localsend (hosts/prague.nix, with its ports, issue #132).
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.gui = [ pkgs.nautilus ];
}
