# EKS Pod Identity: External Secrets gets AWS credentials from an IAM role,
# bound to its service account. No keys anywhere, nothing to rotate.

data "aws_caller_identity" "current" {}

data "aws_iam_policy_document" "pod_identity_trust" {
  statement {
    actions = ["sts:AssumeRole", "sts:TagSession"]
    principals {
      type        = "Service"
      identifiers = ["pods.eks.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "external_secrets" {
  name               = "${local.name}-external-secrets"
  assume_role_policy = data.aws_iam_policy_document.pod_identity_trust.json
}

# Read-only, and only the secrets under neuroops/.
data "aws_iam_policy_document" "external_secrets" {
  statement {
    actions = ["secretsmanager:GetSecretValue", "secretsmanager:DescribeSecret"]

    resources = [
      "arn:aws:secretsmanager:${var.aws_region}:${data.aws_caller_identity.current.account_id}:secret:neuroops/*",
    ]
  }
}

resource "aws_iam_role_policy" "external_secrets" {
  name   = "read-neuroops-secrets"
  role   = aws_iam_role.external_secrets.id
  policy = data.aws_iam_policy_document.external_secrets.json
}

resource "aws_eks_pod_identity_association" "external_secrets" {
  cluster_name    = module.eks.cluster_name
  namespace       = "external-secrets"
  service_account = "external-secrets"
  role_arn        = aws_iam_role.external_secrets.arn
}

# Kyverno checks the cosign signatures of demo-app images, which live in the
# private ECR repository: its admission controller gets ECR read-only access.
resource "aws_iam_role" "kyverno" {
  name               = "${local.name}-kyverno"
  assume_role_policy = data.aws_iam_policy_document.pod_identity_trust.json
}

resource "aws_iam_role_policy_attachment" "kyverno_ecr_read" {
  role       = aws_iam_role.kyverno.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonEC2ContainerRegistryReadOnly"
}

resource "aws_eks_pod_identity_association" "kyverno" {
  cluster_name    = module.eks.cluster_name
  namespace       = "kyverno"
  service_account = "kyverno-admission-controller"
  role_arn        = aws_iam_role.kyverno.arn
}

# The NeuroOps AI advisor calls one Bedrock model, and nothing else. The us.
# inference profile routes to several US regions, so the model ARN is allowed
# in all of them.
data "aws_iam_policy_document" "neuroops_bedrock" {
  statement {
    actions = ["bedrock:InvokeModel"]

    resources = [
      "arn:aws:bedrock:${var.aws_region}:${data.aws_caller_identity.current.account_id}:inference-profile/us.${var.ai_model}",
      "arn:aws:bedrock:us-*::foundation-model/${var.ai_model}",
    ]
  }
}

resource "aws_iam_role" "neuroops" {
  name               = "${local.name}-operator"
  assume_role_policy = data.aws_iam_policy_document.pod_identity_trust.json
}

resource "aws_iam_role_policy" "neuroops_bedrock" {
  name   = "invoke-one-model"
  role   = aws_iam_role.neuroops.id
  policy = data.aws_iam_policy_document.neuroops_bedrock.json
}

# Incident reports: write only. The operator cannot list, read or delete them.
data "aws_iam_policy_document" "neuroops_reports" {
  statement {
    actions   = ["s3:PutObject"]
    resources = ["arn:aws:s3:::neuroops-reports-${data.aws_caller_identity.current.account_id}/incidents/*"]
  }
}

resource "aws_iam_role_policy" "neuroops_reports" {
  name   = "write-incident-reports"
  role   = aws_iam_role.neuroops.id
  policy = data.aws_iam_policy_document.neuroops_reports.json
}

resource "aws_eks_pod_identity_association" "neuroops" {
  cluster_name    = module.eks.cluster_name
  namespace       = "neuroops-system"
  service_account = "neuroops-operator"
  role_arn        = aws_iam_role.neuroops.arn
}
