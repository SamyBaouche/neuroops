# Kill switch: a Lambda that deletes the ephemeral demo cluster. It runs when
# the budget passes the kill threshold (SNS) and every night (EventBridge), so
# a forgotten `make down` costs at most one evening.

terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
    archive = {
      source = "hashicorp/archive"
    }
  }
}

variable "nightly_schedule" {
  description = "When the nightly cleanup runs (EventBridge Scheduler cron, in schedule_timezone)"
  type        = string
  default     = "cron(0 3 * * ? *)"
}

variable "schedule_timezone" {
  type    = string
  default = "America/Toronto"
}

data "archive_file" "lambda" {
  type        = "zip"
  source_file = "${path.module}/lambda/killswitch.py"
  output_path = "${path.module}/.build/killswitch.zip"
}

# --- Lambda -----------------------------------------------------------------

data "aws_iam_policy_document" "lambda_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "lambda" {
  name               = "neuroops-killswitch"
  assume_role_policy = data.aws_iam_policy_document.lambda_trust.json
}

data "aws_iam_policy_document" "lambda" {
  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["*"]
  }
  statement {
    sid = "FindClusters"

    actions = [
      "eks:ListClusters",
      "eks:DescribeCluster",
      "eks:ListNodegroups",
      "eks:DescribeNodegroup",
      "ec2:DescribeInstances",
    ]
    resources = ["*"]
  }
  # Deletes only resources tagged Lifecycle=ephemeral.
  statement {
    sid       = "DeleteEphemeralOnly"
    actions   = ["eks:DeleteNodegroup", "eks:DeleteCluster", "ec2:TerminateInstances"]
    resources = ["*"]
    condition {
      test     = "StringEquals"
      variable = "aws:ResourceTag/Lifecycle"
      values   = ["ephemeral"]
    }
  }
}

resource "aws_iam_role_policy" "lambda" {
  name   = "killswitch"
  role   = aws_iam_role.lambda.id
  policy = data.aws_iam_policy_document.lambda.json
}

resource "aws_cloudwatch_log_group" "lambda" {
  name              = "/aws/lambda/neuroops-killswitch"
  retention_in_days = 14
}

resource "aws_lambda_function" "killswitch" {
  function_name    = "neuroops-killswitch"
  description      = "Deletes the ephemeral demo cluster (budget or nightly)"
  role             = aws_iam_role.lambda.arn
  runtime          = "python3.13"
  architectures    = ["arm64"]
  handler          = "killswitch.handler"
  filename         = data.archive_file.lambda.output_path
  source_code_hash = data.archive_file.lambda.output_base64sha256
  timeout          = 900
  memory_size      = 128

  depends_on = [aws_cloudwatch_log_group.lambda]
}

# --- Trigger 1: budget (SNS) ------------------------------------------------

resource "aws_sns_topic" "kill" {
  name = "neuroops-budget-kill"
}

data "aws_iam_policy_document" "sns" {
  statement {
    sid       = "AllowBudgets"
    actions   = ["SNS:Publish"]
    resources = [aws_sns_topic.kill.arn]
    principals {
      type        = "Service"
      identifiers = ["budgets.amazonaws.com"]
    }
  }
}

resource "aws_sns_topic_policy" "kill" {
  arn    = aws_sns_topic.kill.arn
  policy = data.aws_iam_policy_document.sns.json
}

resource "aws_sns_topic_subscription" "lambda" {
  topic_arn = aws_sns_topic.kill.arn
  protocol  = "lambda"
  endpoint  = aws_lambda_function.killswitch.arn
}

resource "aws_lambda_permission" "sns" {
  statement_id  = "AllowSNS"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.killswitch.function_name
  principal     = "sns.amazonaws.com"
  source_arn    = aws_sns_topic.kill.arn
}

# --- Trigger 2: nightly (EventBridge Scheduler) -----------------------------

data "aws_iam_policy_document" "scheduler_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["scheduler.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "scheduler" {
  name               = "neuroops-killswitch-scheduler"
  assume_role_policy = data.aws_iam_policy_document.scheduler_trust.json
}

resource "aws_iam_role_policy" "scheduler" {
  name = "invoke-killswitch"
  role = aws_iam_role.scheduler.id

  policy = jsonencode({
    Version = "2012-10-17"

    Statement = [{
      Effect   = "Allow"
      Action   = "lambda:InvokeFunction"
      Resource = aws_lambda_function.killswitch.arn
    }]
  })
}

resource "aws_scheduler_schedule" "nightly" {
  name                         = "neuroops-nightly-reaper"
  schedule_expression          = var.nightly_schedule
  schedule_expression_timezone = var.schedule_timezone

  flexible_time_window {
    mode = "OFF"
  }

  target {
    arn      = aws_lambda_function.killswitch.arn
    role_arn = aws_iam_role.scheduler.arn
    input    = jsonencode({ source = "nightly-reaper" })
  }
}

output "sns_topic_arn" {
  value = aws_sns_topic.kill.arn
}

output "function_name" {
  value = aws_lambda_function.killswitch.function_name
}
