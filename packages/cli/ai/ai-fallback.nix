##############################################################################
#
# AI Coding Agent Fallback Wrapper
#
# Purpose
# -------
# Provides an `ai` command that cascades through the available AI coding
# agents in priority order:
#
#   1. opencode — primary agent
#   2. claude   — Claude Code, if opencode is not found on PATH
#
# (Kilo Code and Antigravity were removed, issue #146.)
#
# This ensures uninterrupted agentic development regardless of which tool
# is available on any given machine or environment.
#
# The wrapper prints the selected tool to stderr before delegating, making
# it always clear which agent is running.
#
# Ownership
# ---------
# ivali.apps.cli (the app catalog, packages/default.nix)
#
# Dependencies
# ------------
# The agents come from packages/cli/ai/assistants.nix. The wrapper degrades
# gracefully if either is absent.
#
##############################################################################

{ config, lib, pkgs, ... }:

let
  cfg = config.ivali.dev.aiFallback;

  ai-wrapper = pkgs.writeShellScriptBin "ai" ''
    # ai — AI coding agent fallback wrapper
    #
    # Priority order: opencode → claude
    # Passes all arguments through to the selected agent.

    _try_agent() {
      local name="$1"
      shift
      if command -v "$name" > /dev/null 2>&1; then
        echo "[ai] using $name" >&2
        exec "$name" "$@"
      fi
    }

    _try_agent opencode "$@"
    _try_agent claude   "$@"

    echo "[ai] ERROR: no AI coding agent found on PATH." >&2
    echo "[ai] Install at least one of: opencode, claude (Claude Code)" >&2
    exit 1
  '';
in
{
  options.ivali.dev.aiFallback = {
    enable = lib.mkEnableOption "AI coding agent fallback wrapper (ai command)";
  };

  config = lib.mkIf cfg.enable {
    ivali.apps.cli = [ ai-wrapper ];
  };
}
