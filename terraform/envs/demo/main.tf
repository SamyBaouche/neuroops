# The ephemeral demo cluster: about 0.16 USD/hour while it runs, 0 USD once
# destroyed. Create it with make up, destroy it with make down.

terraform {
  required_version = ">= 1.10"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
    helm = {
      source  = "hashicorp/helm"
      version = "~> 3.0"
    }
  }
  backend "s3" {
    key          = "demo/terraform.tfstate"
    region       = "us-east-1"
    encrypt      = true
    use_lockfile = true
  }
}

provider "aws" {
  region = var.aws_region
  default_tags {
    tags = {
      Project     = "neuroops"
      ManagedBy   = "terraform"
      Environment = "demo"
      # The nightly reaper (v0.9) destroys anything still tagged ephemeral.
      Lifecycle = "ephemeral"
    }
  }
}

# Helm talks to the new cluster with a short-lived token from the AWS CLI.
provider "helm" {
  # Ignore the laptop's own Helm repos (~/.config/helm): a stale entry there
  # (e.g. bitnami without its cache) made the plan fail. Charts in this
  # configuration always name their repository URL.
  repository_config_path = "${path.root}/.helm/repositories.yaml"
  repository_cache       = "${path.root}/.helm/cache"

  kubernetes = {
    host                   = module.eks.cluster_endpoint
    cluster_ca_certificate = base64decode(module.eks.cluster_ca)

    exec = {
      api_version = "client.authentication.k8s.io/v1beta1"
      command     = "aws"
      args        = ["eks", "get-token", "--cluster-name", module.eks.cluster_name, "--region", var.aws_region]
    }
  }
}

locals {
  name = "neuroops-demo"
}

module "network" {
  source       = "../../modules/network"
  name         = local.name
  cluster_name = local.name
}

module "eks" {
  source             = "../../modules/eks"
  name               = local.name
  kubernetes_version = var.kubernetes_version
  subnet_ids         = module.network.public_subnet_ids
  admin_cidrs        = var.admin_cidrs
}

module "addons" {
  source        = "../../modules/addons"
  cluster_name  = module.eks.cluster_name
  node_group_id = module.eks.node_group_id
}

moved {
  from = module.addons.aws_eks_addon.this["vpc-cni"]
  to   = module.eks.aws_eks_addon.vpc_cni
}

# Argo CD and the root App of Apps. Everything else comes from Git.
module "argocd" {
  source   = "../../modules/argocd"
  revision = var.gitops_revision

  depends_on = [module.addons]
}
