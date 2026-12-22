variable "aws_region" {
  type    = string
  default = "us-east-1"
}

variable "budget_email" {
  description = "Where budget alerts go. AWS sends a confirmation email first."
  type        = string
}

variable "budget_usd" {
  description = "Monthly budget, sized to the AWS credits."
  type        = number
  default     = 60
}

variable "alert_thresholds_usd" {
  description = "Actual spend (USD) that triggers an email."
  type        = list(number)
  default     = [10, 30, 50]
}

variable "github_repository" {
  type    = string
  default = "SamyBaouche/neuroops"
}
