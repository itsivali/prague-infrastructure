##############################################################################
#
# Services Module
#
# Purpose
# -------
# Compose Home Manager user service modules.
#
# Ownership
# ---------
# Imports only — no configuration.
#
# Responsibilities
# ----------------
# - auto-format.nix — format changed files of every type on save
# - autoship.nix    — saved changes go to GitLab (MR, auto-merge) and deploy
#
##############################################################################

{ ... }:

{
  imports = [
    ./auto-format.nix
    ./autoship.nix
  ];
}
