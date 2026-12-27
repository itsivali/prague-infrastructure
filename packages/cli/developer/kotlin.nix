# Kotlin toolchain
#
# Compilers, language servers and tools for kotlin.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ kotlin kotlin-language-server gradle kotlin-native ];
}
