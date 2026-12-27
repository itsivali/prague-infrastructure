# Cloud
#
# HashiCorp and GitOps CLIs; Google Cloud with ivali.cloud (its settings are in cloud/); the Kubernetes tools with ivali.cloud or ivali.devops.kubernetes.
# Part of the app catalog (packages/default.nix, issue #146): this file
# decides that these apps are installed; their settings live with the
# module that configures them.
{ config, lib, pkgs, ... }:
{
  ivali.apps.cli = (with pkgs; [ argocd consul packer ])
    ++ lib.optionals config.ivali.cloud.enable [ pkgs.google-cloud-sdk ]
    ++ lib.optionals (config.ivali.cloud.enable || (config.ivali.devops.enable && config.ivali.devops.kubernetes.enable))
    (with pkgs; [ kubectl kubernetes-helm kubectx kustomize ]);
}
