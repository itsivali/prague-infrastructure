# Core tools
#
# Download, archive, search, text and system basics.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ curl wget rsync zip unzip tree jq ripgrep fd iproute2 openssl gcc vim ];
}
