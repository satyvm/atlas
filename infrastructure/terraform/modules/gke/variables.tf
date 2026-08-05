variable "project_id" { type = string }
variable "region" { type = string }
variable "node_locations" { type = list(string) }
variable "name" { type = string }
variable "network_id" { type = string }
variable "subnet_id" { type = string }
variable "pods_range_name" { type = string }
variable "services_range_name" { type = string }
variable "labels" { type = map(string) }
variable "master_authorized_networks" {
  type = list(object({
    cidr_block   = string
    display_name = string
  }))
}
