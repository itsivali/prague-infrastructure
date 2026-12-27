# Nix toolchain
#
# Compilers, language servers and tools for nix.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ alejandra nixd nil ];
}
