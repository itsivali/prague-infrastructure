# Node toolchain
#
# Compilers, language servers and tools for node.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ bun nodejs_22 yarn pnpm typescript typescript-language-server tsx eslint prettier ];
}
