##############################################################################
#
# Editors Module
#
# Purpose
# -------
# Compose editor configuration modules.
#
# Ownership
# ---------
# Imports only — no configuration.
#
# Responsibilities
# ----------------
# - zed.nix  — Zed editor configuration
#
##############################################################################

{ ... }:

{
  imports = import ../../lib/auto-imports.nix ./.;
}
