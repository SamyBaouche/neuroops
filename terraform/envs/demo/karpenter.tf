# Karpenter adds Spot nodes when pods do not fit, and removes them when they are
# no longer needed. Terraform owns the AWS side; the controller and its NodePool
# come from Git (argocd/apps/karpenter.yaml, argocd/platform/karpenter).

# Its nodes use the role of the managed node group, which may already join the
# cluster. The instance profile is ours, so Karpenter needs no right to create one.
resource "aws_iam_instance_profile" "karpenter_node" {
  name = "${local.name}-karpenter-node"
  role = module.eks.node_role_name
}

# AWS announces a Spot interruption two minutes ahead: Karpenter reads it here
# and starts a replacement.
resource "aws_sqs_queue" "karpenter" {
  name                      = "${local.name}-karpenter"
  message_retention_seconds = 300
  sqs_managed_sse_enabled   = true
}

data "aws_iam_policy_document" "karpenter_queue" {
  statement {
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.karpenter.arn]
    principals {
      type        = "Service"
      identifiers = ["events.amazonaws.com"]
    }
  }
}

resource "aws_sqs_queue_policy" "karpenter" {
  queue_url = aws_sqs_queue.karpenter.id
  policy    = data.aws_iam_policy_document.karpenter_queue.json
}

resource "aws_cloudwatch_event_rule" "karpenter" {
  name        = "${local.name}-karpenter-interruption"
  description = "Spot interruptions and instance state changes, for Karpenter"

  event_pattern = jsonencode({
    source = ["aws.ec2"]
    detail-type = [
      "EC2 Spot Instance Interruption Warning",
      "EC2 Instance Rebalance Recommendation",
      "EC2 Instance State-change Notification",
    ]
  })
}

resource "aws_cloudwatch_event_target" "karpenter" {
  rule = aws_cloudwatch_event_rule.karpenter.name
  arn  = aws_sqs_queue.karpenter.arn
}

# The official policy of Karpenter 1.16, without the instance profile rights:
# it can only launch, tag and delete instances of this cluster.
resource "aws_iam_role" "karpenter" {
  name               = "${local.name}-karpenter"
  assume_role_policy = data.aws_iam_policy_document.pod_identity_trust.json
}

resource "aws_iam_role_policy" "karpenter" {
  name = "karpenter-controller"
  role = aws_iam_role.karpenter.id

  policy = templatefile("${path.module}/karpenter-policy.json.tftpl", {
    region        = var.aws_region
    account       = data.aws_caller_identity.current.account_id
    cluster       = local.name
    node_role_arn = module.eks.node_role_arn
    queue_arn     = aws_sqs_queue.karpenter.arn
  })
}

resource "aws_eks_pod_identity_association" "karpenter" {
  cluster_name    = module.eks.cluster_name
  namespace       = "kube-system"
  service_account = "karpenter"
  role_arn        = aws_iam_role.karpenter.arn
}
