# Encryption and passwords
#
# Encryption, SOPS, GnuPG, Bitwarden (bw-tui is the repository TUI; home/shell/bitwarden sets it up) and Vault.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, self, ... }:
{
  ivali.apps.cli = (with pkgs; [ age sops gnupg bitwarden-cli vault ])
    ++ [ self.packages.${pkgs.stdenv.hostPlatform.system}.bw-tui ];
}
