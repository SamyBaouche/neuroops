variable "aws_region" {
  description = "Region of every resource"
  type        = string
  default     = "us-east-1"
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
  default     = [5, 15, 25]
}

variable "kill_threshold_usd" {
  description = "Actual spend (USD) that triggers the kill switch. Kept well below the credits because billing data lags."
  type        = number
  default     = 35
}

variable "github_repository" {
  description = "The only repository whose workflows may use the AWS roles"
  type        = string
  default     = "SamyBaouche/neuroops"
}
