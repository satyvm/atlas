output "connection_name" { value = google_sql_database_instance.this.connection_name }
output "private_ip" { value = google_sql_database_instance.this.private_ip_address }
output "root_password" {
  value     = random_password.root.result
  sensitive = true
}
output "app_password" {
  value     = random_password.app.result
  sensitive = true
}
