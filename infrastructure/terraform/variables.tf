variable "project_id" {
  description = "GCP project that hosts Atlas."
  type        = string
}

variable "region" {
  description = "Primary GCP region."
  type        = string
  default     = "us-central1"
}

variable "environment" {
  description = "Deployment environment name."
  type        = string
  default     = "dev"

  validation {
    condition     = contains(["dev", "staging", "prod"], var.environment)
    error_message = "environment must be dev, staging, or prod."
  }
}

variable "domain" {
  description = "Base domain for TLS ingress."
  type        = string
}

variable "github_repo" {
  description = "GitHub repository in owner/repo form for Workload Identity Federation."
  type        = string

  validation {
    condition     = can(regex("^[^/]+/[^/]+$", var.github_repo))
    error_message = "github_repo must use owner/repo format."
  }
}

variable "master_authorized_networks" {
  description = "CIDR ranges allowed to reach the public GKE control-plane endpoint."
  type = list(object({
    cidr_block   = string
    display_name = string
  }))
  default = []
}

variable "cloud_sql_tier" {
  description = "Cloud SQL machine tier."
  type        = string
  default     = "db-f1-micro"
}

variable "terraform_service_account_email" {
  description = "Optional Terraform service account granted management access to Atlas secrets."
  type        = string
  default     = null
}

variable "geo_blocked_regions" {
  description = "Optional ISO 3166-2 country/region codes denied by Cloud Armor."
  type        = list(string)
  default     = []
}

variable "deletion_protection" {
  description = "Protect stateful production resources from accidental deletion."
  type        = bool
  default     = false
}
