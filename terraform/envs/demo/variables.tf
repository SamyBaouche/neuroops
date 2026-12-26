variable "aws_region" {
  description = "Region of every resource"
  type        = string
  default     = "us-east-1"
}

variable "kubernetes_version" {
  description = "Empty: the newest EKS version in standard support"
  type        = string
  default     = ""
}

variable "admin_cidrs" {
  description = "Who may reach the Kubernetes API. make up passes your public IP /32."
  type        = list(string)
  validation {
    condition     = length(var.admin_cidrs) > 0
    error_message = "Give at least one CIDR, e.g. your public IP with /32."
  }
}

variable "gitops_revision" {
  description = "Git branch or tag Argo CD follows"
  type        = string
  default     = "main"
}

variable "ai_model" {
  description = "Bedrock model the AI advisor may call (without the us. profile prefix)"
  type        = string
  default     = "amazon.nova-2-lite-v1:0"
}
