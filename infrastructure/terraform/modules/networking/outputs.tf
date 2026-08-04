output "nat_name" { value = google_compute_router_nat.this.name }
output "cloud_armor_policy_name" { value = google_compute_security_policy.atlas.name }
output "cloud_armor_policy_id" { value = google_compute_security_policy.atlas.id }
