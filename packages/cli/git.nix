# Git
#
# git (system-wide: root and services use it, #148), forge CLIs and git UIs;
# git-lfs comes with programs.git.lfs (home/git), which also sets git up.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ git gh glab gitui lazygit ];
  ivali.apps.homeManaged = [ "git-lfs" ];
}
