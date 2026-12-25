# Always-on, near-zero-cost resources: the budget guardrail, the ECR
# repository and the GitHub OIDC roles. Apply this before anything else.

terraform {
  required_version = ">= 1.10"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
    archive = {
      source  = "hashicorp/archive"
      version = "~> 2.7"
    }
  }
  # Bucket passed at init: make tf-global, or
  # terraform init -backend-config=bucket=neuroops-tfstate-<account-id>
  backend "s3" {
    key          = "global/terraform.tfstate"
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
      Environment = "global"
    }
  }
}

data "aws_caller_identity" "current" {}

# --- Budget (#19) -----------------------------------------------------------

# Credits excluded on purpose: with credits included, the budget would show
# about 0 USD while the 60 USD of credits burn. This tracks what the credits pay.
resource "aws_budgets_budget" "monthly" {
  name         = "neuroops-monthly"
  budget_type  = "COST"
  limit_amount = tostring(var.budget_usd)
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  cost_types {
    include_credit = false
    include_refund = false
  }

  dynamic "notification" {
    for_each = var.alert_thresholds_usd
    content {
      comparison_operator        = "GREATER_THAN"
      threshold                  = notification.value
      threshold_type             = "ABSOLUTE_VALUE"
      notification_type          = "ACTUAL"
      subscriber_email_addresses = [var.budget_email]
    }
  }

  # Kill switch: past this actual spend, delete the demo cluster. Billing data
  # lags by up to about a day, so this fires well below the credits.
  notification {
    comparison_operator       = "GREATER_THAN"
    threshold                 = var.kill_threshold_usd
    threshold_type            = "ABSOLUTE_VALUE"
    notification_type         = "ACTUAL"
    subscriber_sns_topic_arns = [module.killswitch.sns_topic_arn]
  }

  # Early warning: the forecast says the month will end above the budget.
  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = [var.budget_email]
  }
}

module "killswitch" {
  source = "../../modules/killswitch"
}

# --- ECR (#19, #20) ---------------------------------------------------------

resource "aws_ecr_repository" "neuroops" {
  name                 = "neuroops"
  image_tag_mutability = "MUTABLE"
  # Allows terraform destroy even with images left (it is a demo registry).
  force_delete = true

  image_scanning_configuration {
    scan_on_push = true
  }
}

# Storage is billed per GB: keep the 10 most recent images only. A multi-arch
# push creates an index plus one image per platform.
resource "aws_ecr_lifecycle_policy" "neuroops" {
  repository = aws_ecr_repository.neuroops.name

  policy = jsonencode({
    rules = [{
      rulePriority = 1
      # One build pushes 4 entries: the index, arm64, amd64 and the signature.
      # Keep about 25 builds, so prod and rollbacks still find their image.
      description = "Keep the 100 most recent images (about 25 builds)"

      selection = {
        tagStatus   = "any"
        countType   = "imageCountMoreThan"
        countNumber = 100
      }
      action = { type = "expire" }
    }]
  })
}

# --- GitHub OIDC (#23) ------------------------------------------------------

module "github_oidc" {
  source             = "../../modules/iam"
  github_repository  = var.github_repository
  ecr_repository_arn = aws_ecr_repository.neuroops.arn
  state_bucket       = "neuroops-tfstate-${data.aws_caller_identity.current.account_id}"
}

# --- Secrets (#25) ----------------------------------------------------------

# Containers only: the values are set with the AWS CLI (make secrets), so
# they never appear in Terraform code or state. External Secrets copies them
# into the cluster. 0.40 USD per secret per month.
resource "aws_secretsmanager_secret" "app" {
  for_each = {
    "neuroops/slack-webhook" = "Slack incoming webhook URL for NeuroOps and Alertmanager"
    "neuroops/github-token"  = "GitHub token NeuroOps uses to open pull requests (pr mode)"
  }
  name                    = each.key
  description             = each.value
  recovery_window_in_days = 7
}

# --- Incident reports --------------------------------------------------------
# One JSON file per incident, written by the operator. Lives here and not with
# the cluster, so that the history survives make down.

resource "aws_s3_bucket" "reports" {
  bucket = "neuroops-reports-${data.aws_caller_identity.current.account_id}"
}

resource "aws_s3_bucket_public_access_block" "reports" {
  bucket                  = aws_s3_bucket.reports.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "reports" {
  bucket = aws_s3_bucket.reports.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "reports" {
  bucket = aws_s3_bucket.reports.id
  rule {
    id     = "expire"
    status = "Enabled"
    filter {}
    expiration {
      days = 30
    }
  }
}

data "aws_iam_policy_document" "reports_tls" {
  statement {
    sid       = "TLSOnly"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.reports.arn, "${aws_s3_bucket.reports.arn}/*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "reports" {
  bucket     = aws_s3_bucket.reports.id
  policy     = data.aws_iam_policy_document.reports_tls.json
  depends_on = [aws_s3_bucket_public_access_block.reports]
}
