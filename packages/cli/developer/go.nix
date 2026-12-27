# Go toolchain
#
# Compilers, language servers and tools for go.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ go gopls gotools go-tools delve ];
}
