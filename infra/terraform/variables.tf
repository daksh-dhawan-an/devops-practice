variable "aws_region" {
  description = "AWS region to deploy resources into."
  type        = string
  default     = "ap-southeast-2"
}

variable "project_name" {
  description = "Resource name prefix and App tag used by SSM deployment targeting."
  type        = string
  default     = "devops-portfolio"
}

variable "environment" {
  description = "Deployment environment tag."
  type        = string
  default     = "production"
}

variable "instance_type" {
  description = "EC2 instance type (t3.micro is free-tier eligible in ap-south-1)."
  type        = string
  default     = "t3.micro"
}

variable "domain_name" {
  description = "Optional custom domain name. When set, Caddy automatically provisions Let's Encrypt HTTPS."
  type        = string
  default     = ""
}

variable "acme_email" {
  description = "Email used for Let's Encrypt TLS notifications when domain_name is set."
  type        = string
  default     = ""
}

variable "github_repo" {
  description = "GitHub repository (owner/repo) allowed to assume the OIDC deployment role."
  type        = string
  default     = "daksh-dhawan-an/devops-practice"
}

variable "github_immutable_repo" {
  description = "Optional immutable GitHub OIDC repository prefix (owner@id/repo@id) when GitHub immutable OIDC subjects are enabled."
  type        = string
  default     = "daksh-dhawan-an@292085545/devops-practice@1492872057"
}

variable "initial_image" {
  description = "Initial container image pulled during EC2 bootstrap before ECR pushes."
  type        = string
  default     = "ghcr.io/daksh-dhawan-an/devops-practice:latest"
}

variable "enable_probe_test" {
  description = "Whether POST /api/v1/probe-test is enabled on the deployed instance."
  type        = string
  default     = "false"
}

variable "create_github_oidc" {
  description = "Create the GitHub Actions OIDC provider and deployment IAM role."
  type        = bool
  default     = true
}

variable "ssh_cidr" {
  description = "Optional CIDR block allowed for SSH (port 22). Leave empty to rely solely on AWS SSM Session Manager."
  type        = string
  default     = ""
}
