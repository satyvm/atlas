locals {
  secret_names = toset([
    "atlas-mysql-root-password",
    "atlas-mysql-app-password",
    "atlas-redis-password",
    "atlas-rabbitmq-password",
  ])
  workload_identity_member = "serviceAccount:${var.project_id}.svc.id.goog[${var.workload_identity_namespace}/${var.workload_identity_service_account}]"
}

resource "google_secret_manager_secret" "this" {
  for_each = local.secret_names

  project   = var.project_id
  secret_id = each.value
  labels    = var.labels

  replication {
    auto {}
  }
}

resource "google_secret_manager_secret_iam_member" "workload_accessor" {
  for_each = local.secret_names

  project   = var.project_id
  secret_id = google_secret_manager_secret.this[each.value].secret_id
  role      = "roles/secretmanager.secretAccessor"
  member    = local.workload_identity_member
}

resource "google_secret_manager_secret_iam_member" "terraform_admin" {
  for_each = var.terraform_service_account_email == null ? toset([]) : local.secret_names

  project   = var.project_id
  secret_id = google_secret_manager_secret.this[each.value].secret_id
  role      = "roles/secretmanager.admin"
  member    = "serviceAccount:${var.terraform_service_account_email}"
}
