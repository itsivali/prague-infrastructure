# Development
#
# Zed, installed and set up by its Home Manager module.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ ... }:
{
  ivali.apps.homeManaged = [ "zed-editor" ];
}
