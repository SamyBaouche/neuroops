# Core EKS add-ons, managed by AWS (versions follow the cluster). The Pod
# Identity agent lets pods get AWS credentials from an IAM role without static
# keys; NeuroOps uses it for Bedrock in v0.9. The VPC CNI is in the eks module:
# it must be configured before the nodes start.

variable "cluster_name" {
  type = string
}

variable "node_group_id" {
  description = "Add-ons such as CoreDNS need nodes to become ready"
  type        = string
}

locals {
  addons = ["kube-proxy", "coredns", "eks-pod-identity-agent", "metrics-server"]
}

resource "aws_eks_addon" "this" {
  for_each = toset(local.addons)

  cluster_name                = var.cluster_name
  addon_name                  = each.value
  resolve_conflicts_on_create = "OVERWRITE"
  resolve_conflicts_on_update = "OVERWRITE"

  # Created after the node group, so CoreDNS and metrics-server can schedule.
  tags = { NodeGroup = var.node_group_id }
}
