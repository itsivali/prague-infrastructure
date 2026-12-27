# Git
#
# Forge CLIs and git UIs; git and git-lfs (programs.git.lfs) are installed and set up by home/git.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ gh glab gitui lazygit ];
  ivali.apps.homeManaged = [ "git" "git-lfs" ];
}
