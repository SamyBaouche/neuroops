# EKS on the newest version in standard support, with a Spot ARM node group.
# Standard support only: a version in extended support costs 0.60 USD/h for
# the control plane instead of 0.10 USD/h.

variable "name" {
  type = string
}

variable "kubernetes_version" {
  description = "EKS version. Empty: the newest version in standard support."
  type        = string
  default     = ""
}

variable "subnet_ids" {
  description = "Subnets for the control plane ENIs and the nodes"
  type        = list(string)
}

variable "admin_cidrs" {
  description = "CIDRs allowed to reach the public API endpoint (your IP /32)"
  type        = list(string)
}

variable "instance_types" {
  description = <<-EOT
    Spot instance types, ARM (Graviton). Several types make Spot capacity
    easier to get, but keep them the same size: EKS applies the lowest
    pod limit of the list to every node (m6g.medium allows 8 pods).
  EOT
  type        = list(string)
  default     = ["t4g.large", "m6g.large", "m7g.large"]
}

variable "node_count" {
  type    = number
  default = 2
}

data "aws_eks_cluster_versions" "standard" {
  version_status = "STANDARD_SUPPORT"
}

locals {
  # Versions are 1.xx, so a string sort orders them correctly.
  newest_standard = reverse(sort([
    for v in data.aws_eks_cluster_versions.standard.cluster_versions : v.cluster_version
  ]))[0]
  version = var.kubernetes_version != "" ? var.kubernetes_version : local.newest_standard
}

data "aws_iam_policy_document" "cluster_trust" {
  statement {
    actions = ["sts:AssumeRole", "sts:TagSession"]
    principals {
      type        = "Service"
      identifiers = ["eks.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "cluster" {
  name               = "${var.name}-cluster"
  assume_role_policy = data.aws_iam_policy_document.cluster_trust.json
}

resource "aws_iam_role_policy_attachment" "cluster" {
  role       = aws_iam_role.cluster.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonEKSClusterPolicy"
}

resource "aws_eks_cluster" "this" {
  name     = var.name
  version  = local.version
  role_arn = aws_iam_role.cluster.arn

  vpc_config {
    subnet_ids              = var.subnet_ids
    endpoint_public_access  = true
    endpoint_private_access = true
    public_access_cidrs     = var.admin_cidrs
  }

  # Access entries (API) instead of the aws-auth ConfigMap. Whoever runs
  # terraform apply becomes cluster admin.
  access_config {
    authentication_mode                         = "API"
    bootstrap_cluster_creator_admin_permissions = true
  }

  # Refuse extended support: the cluster must be upgraded instead.
  upgrade_policy {
    support_type = "STANDARD"
  }

  depends_on = [aws_iam_role_policy_attachment.cluster]
}

data "aws_iam_policy_document" "node_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "node" {
  name               = "${var.name}-node"
  assume_role_policy = data.aws_iam_policy_document.node_trust.json
}

resource "aws_iam_role_policy_attachment" "node" {
  for_each = toset([
    "arn:aws:iam::aws:policy/AmazonEKSWorkerNodePolicy",
    "arn:aws:iam::aws:policy/AmazonEKS_CNI_Policy",
    # Nodes pull images from ECR: no imagePullSecret needed.
    "arn:aws:iam::aws:policy/AmazonEC2ContainerRegistryReadOnly",
  ])
  role       = aws_iam_role.node.name
  policy_arn = each.value
}

# Installed before the nodes: prefix delegation gives each node /28 blocks of
# pod IPs, and EKS reads this setting when it computes the nodes' pod limit.
resource "aws_eks_addon" "vpc_cni" {
  cluster_name                = aws_eks_cluster.this.name
  addon_name                  = "vpc-cni"
  resolve_conflicts_on_create = "OVERWRITE"
  resolve_conflicts_on_update = "OVERWRITE"

  configuration_values = jsonencode({
    env = {
      ENABLE_PREFIX_DELEGATION = "true"
      WARM_PREFIX_TARGET       = "1"
    }
  })
}

resource "aws_eks_node_group" "spot" {
  cluster_name    = aws_eks_cluster.this.name
  node_group_name = "spot-arm"
  node_role_arn   = aws_iam_role.node.arn
  subnet_ids      = var.subnet_ids
  capacity_type   = "SPOT"
  ami_type        = "AL2023_ARM_64_STANDARD"
  instance_types  = var.instance_types
  disk_size       = 20

  scaling_config {
    desired_size = var.node_count
    min_size     = 1
    max_size     = var.node_count + 1
  }

  update_config {
    max_unavailable = 1
  }

  depends_on = [aws_iam_role_policy_attachment.node, aws_eks_addon.vpc_cni]
}

output "cluster_name" {
  value = aws_eks_cluster.this.name
}

output "cluster_version" {
  value = aws_eks_cluster.this.version
}

output "cluster_endpoint" {
  value = aws_eks_cluster.this.endpoint
}

output "cluster_ca" {
  value = aws_eks_cluster.this.certificate_authority[0].data
}

output "node_group_id" {
  value = aws_eks_node_group.spot.id
}

output "node_role_name" {
  value = aws_iam_role.node.name
}

output "node_role_arn" {
  value = aws_iam_role.node.arn
}
