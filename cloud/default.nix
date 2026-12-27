##############################################################################
#
# Cloud — Google Cloud Platform
#
# Purpose
# -------
# Google Cloud SDK, GKE tooling, and GCP project configuration for
# cloud-native development and SRE workflows.
#
# Ownership
# ---------
# options.ivali.cloud
#
# Responsibilities
# ----------------
# - Google Cloud SDK (gcloud CLI) for GCP API access, IAM, compute
# - Kubernetes tooling for GKE (kubectl, helm, kubectx, kubens)
# - Default project/region/zone configuration
# - Shell aliases for common GCP operations
#
##############################################################################

{ config, lib, pkgs, ... }:

let
  cfg = config.ivali.cloud;
in
{
  imports = [ ./options.nix ];
  config = lib.mkIf cfg.enable {
    # The CLIs are in the app catalog (packages/cli/cloud.nix, issue #146).

    # Default GCP project/region/zone
    environment.sessionVariables = lib.mkMerge [
      (lib.mkIf (cfg.projectId != null) {
        GOOGLE_PROJECT = cfg.projectId;
        GCLOUD_PROJECT = cfg.projectId;
        CLOUDSDK_CORE_PROJECT = cfg.projectId;
      })
      {
        CLOUDSDK_COMPUTE_REGION = cfg.region;
        CLOUDSDK_COMPUTE_ZONE = cfg.zone;
      }
    ];
  };
}
