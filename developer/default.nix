##############################################################################
#
# Developer Module
#
# Purpose
# -------
# Developer configuration: local database servers, shell aliases, the login
# shell, and the OpenHands launcher. The developer apps themselves (the
# language toolchains, DevOps CLIs, database clients, AI assistants) are in
# the app catalog: packages/cli/developer and packages/cli/ai (issue #146).
#
# Ownership
# ---------
# Imports only — all configuration is in sub-modules.
#
# Sub-modules (auto-imported via lib/auto-imports.nix):
#   - databases.nix  — ivali.dev.databases: starts PostgreSQL and Valkey
#                      (clients: packages/cli/developer/databases.nix)
#   - aliases.nix    — Shell aliases (k8s, helm, tf, docker, go, db)
#   - shell.nix      — Default login shell (zsh)
#   - openhands.nix  — OpenHands in Docker
#
##############################################################################

{ ... }:

{
  imports = import ../lib/auto-imports.nix ./.;
}
