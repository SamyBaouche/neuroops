output "ecr_repository_url" {
  value = aws_ecr_repository.neuroops.repository_url
}

output "ecr_push_role_arn" {
  description = "Set as the GitHub variable AWS_ROLE_ARN"
  value       = module.github_oidc.ecr_push_role_arn
}

output "plan_role_arn" {
  description = "Set as the GitHub variable AWS_PLAN_ROLE_ARN"
  value       = module.github_oidc.plan_role_arn
}

output "secret_names" {
  value = keys(aws_secretsmanager_secret.app)
}

output "reports_bucket" {
  value = aws_s3_bucket.reports.bucket
}
