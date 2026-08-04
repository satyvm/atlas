output "gke_cluster_name" {
  value       = module.gke.cluster_name
  description = "GKE cluster name."
}

output "ingress_domain" {
  value       = var.domain
  description = "Domain reserved for the Phase 3 ingress and managed certificate."
}

output "gke_region" {
  value       = var.region
  description = "GKE cluster region."
}

output "cloud_sql_connection_name" {
  value       = module.cloud_sql.connection_name
  description = "Cloud SQL connection name for the Auth Proxy."
}

output "cloud_sql_private_ip" {
  value       = module.cloud_sql.private_ip
  description = "Private Cloud SQL address."
}

output "redis_host" {
  value       = module.memorystore.host
  description = "Private Memorystore address."
}

output "artifact_registry_repository" {
  value       = module.artifact_registry.repository_url
  description = "Docker repository base URL."
}

output "cloud_armor_policy_name" {
  value       = module.networking.cloud_armor_policy_name
  description = "Policy name to reference from the Phase 3 GKE BackendConfig."
}

output "github_workload_identity_provider" {
  value       = module.github_wif.provider_name
  description = "Provider resource name used by google-github-actions/auth."
}

output "github_deployer_service_account" {
  value       = module.github_wif.service_account_email
  description = "Keyless GitHub Actions deployer service account."
}
