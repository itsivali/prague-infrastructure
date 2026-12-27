# AI assistants
#
# Claude Code and OpenCode (the ai fallback wrapper is ai-fallback.nix).
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ claude-code opencode ];
}
