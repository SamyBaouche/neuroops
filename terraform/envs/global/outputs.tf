output "ecr_repository_url" {
  description = "Where CI pushes the demo image"
  value       = aws_ecr_repository.neuroops.repository_url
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
  description = "Secrets to fill with make secrets"
  value       = keys(aws_secretsmanager_secret.app)
}

output "reports_bucket" {
  description = "Where the operator writes one report per incident"
  value       = aws_s3_bucket.reports.bucket
}
