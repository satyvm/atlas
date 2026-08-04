output "host" { value = google_redis_instance.this.host }
output "port" { value = google_redis_instance.this.port }
output "server_ca_certificates" {
  value     = google_redis_instance.this.server_ca_certs
  sensitive = true
}
output "auth_string" {
  value     = google_redis_instance.this.auth_string
  sensitive = true
}
