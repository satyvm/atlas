resource "random_password" "root" {
  length  = 32
  special = true
}

resource "random_password" "app" {
  length  = 32
  special = true
}

resource "google_sql_database_instance" "this" {
  project             = var.project_id
  name                = "${var.name}-mysql"
  region              = var.region
  database_version    = "MYSQL_8_0"
  deletion_protection = var.deletion_protection

  settings {
    tier              = var.tier
    availability_type = var.environment == "prod" ? "REGIONAL" : "ZONAL"
    disk_type         = "PD_SSD"
    disk_autoresize   = true
    user_labels = {
      application = "atlas"
      environment = var.environment
      managed_by  = "terraform"
    }

    ip_configuration {
      ipv4_enabled                                  = false
      private_network                               = var.network_id
      enable_private_path_for_google_cloud_services = true
    }

    backup_configuration {
      enabled                        = true
      start_time                     = "03:00"
      binary_log_enabled             = true
      transaction_log_retention_days = 7

      backup_retention_settings {
        retained_backups = 7
        retention_unit   = "COUNT"
      }
    }

    maintenance_window {
      day          = 7
      hour         = 4
      update_track = "stable"
    }

    database_flags {
      name  = "slow_query_log"
      value = "on"
    }

    database_flags {
      name  = "long_query_time"
      value = "1"
    }
  }
}

resource "google_sql_database" "atlas" {
  project   = var.project_id
  name      = "atlas"
  instance  = google_sql_database_instance.this.name
  charset   = "utf8mb4"
  collation = "utf8mb4_unicode_ci"
}

resource "google_sql_user" "root" {
  project  = var.project_id
  name     = "root"
  instance = google_sql_database_instance.this.name
  host     = "%"
  password = random_password.root.result
}

resource "google_sql_user" "app" {
  project  = var.project_id
  name     = "atlas"
  instance = google_sql_database_instance.this.name
  password = random_password.app.result
}
