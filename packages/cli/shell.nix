# Shell
#
# Task runners; the other shell tools are installed and set up by home/shell.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ just watchexec home-manager ];
  ivali.apps.homeManaged = [ "bat" "eza" "fzf" "zoxide" "starship" "direnv" ];
}
