##############################################################################
#
# User Packages
#
# Purpose
# -------
# Shell completion data installed per user. The apps themselves are in the
# app catalog (packages/, installed system-wide once, issue #146); the CLI
# set used to be installed here a second time.
#
# Ownership
# ---------
# home.packages (zsh-completions)
#
# Does NOT Own
# ------------
# - Apps (packages/gui, packages/cli)
# - Shell tool configs (home/shell/tools/*.nix)
# - Git tool configs (home/git/*.nix)
# - Editor packages (home/editors/)
#
##############################################################################

{ pkgs, ... }:

{
  home.packages = [ pkgs.zsh-completions ];
}
