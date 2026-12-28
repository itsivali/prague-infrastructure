# Monitoring
#
# Process, load and power monitors, and fastfetch (system-wide: notify.sh draws
# the alert panel with it, #148); btop is installed and set up by home/shell.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ pkgs, ... }:
{
  ivali.apps.cli = with pkgs; [ bottom htop sysstat powertop fastfetch ];
  ivali.apps.homeManaged = [ "btop" ];
}
