# Argo CD installed by Terraform, then one root Application (App of Apps).
# From there Git is the source of truth: Argo CD installs everything listed
# in argocd/apps/ (External Secrets, monitoring, the demo app...). Terraform
# never touches those apps, so infrastructure and workloads stay separate.

terraform {
  required_providers {
    helm = {
      source = "hashicorp/helm"
    }
  }
}

variable "chart_version" {
  description = "argo-cd Helm chart version. Empty: the latest (pin it once tested)."
  type        = string
  default     = ""
}

variable "repo_url" {
  type    = string
  default = "https://github.com/SamyBaouche/neuroops.git"
}

variable "revision" {
  description = "Git branch or tag the root app follows"
  type        = string
  default     = "main"
}

resource "helm_release" "argocd" {
  name             = "argocd"
  namespace        = "argocd"
  create_namespace = true
  repository       = "https://argoproj.github.io/argo-helm"
  chart            = "argo-cd"
  version          = var.chart_version != "" ? var.chart_version : null
  wait             = true
  timeout          = 600

  values = [file("${path.module}/values.yaml")]
}

resource "helm_release" "root" {
  name      = "argocd-root"
  namespace = "argocd"
  chart     = "${path.module}/root-app"
  wait      = false

  set = [
    { name = "repoURL", value = var.repo_url },
    { name = "revision", value = var.revision },
  ]

  depends_on = [helm_release.argocd]
}

output "namespace" {
  value = helm_release.argocd.namespace
}
