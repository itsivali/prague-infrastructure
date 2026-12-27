# Platform
#
# ivali, the control-plane CLI built from this repository.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, self, ... }:
{
  ivali.apps.cli = [ self.packages.${pkgs.stdenv.hostPlatform.system}.ivali ];
}
