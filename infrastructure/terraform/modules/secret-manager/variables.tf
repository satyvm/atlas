variable "project_id" { type = string }
variable "labels" { type = map(string) }
variable "workload_identity_namespace" { type = string }
variable "workload_identity_service_account" { type = string }
variable "terraform_service_account_email" {
  type    = string
  default = null
}
