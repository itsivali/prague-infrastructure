# Database clients
#
# The clients for ivali.dev.databases (developer/databases.nix starts the servers; valkey-cli comes with the valkey service).
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ config, lib, pkgs, ... }:
{
  ivali.apps.cli = lib.optionals config.ivali.dev.databases.enable (with pkgs; [ postgresql pgcli ]);
}
