##############################################################################
#
# Locale Configuration
#
# Purpose
# -------
# Configure language, locale and regional preferences.
#
# Ownership
# ---------
# home.sessionVariables (LANG, LC_ALL)
#
# Does NOT own
# ------------
# - The time zone: time.timeZone (networking/time.nix) through /etc/localtime.
#   TZ=Africa/Nairobi here, without TZDIR, made glibc show UTC in shells
#   (issue #163).
#
##############################################################################

{ ... }:

{
  home.sessionVariables = {
    LANG = "en_US.UTF-8";
    LC_ALL = "en_US.UTF-8";
  };
}
