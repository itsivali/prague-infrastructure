# Python toolchain
#
# Compilers, language servers and tools for python.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ python313 python313Packages.ipython python313Packages.pytest uv ruff black mypy ];
}
