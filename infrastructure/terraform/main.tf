locals {
  name = "atlas-${var.environment}"
  labels = {
    application = "atlas"
    environment = var.environment
    managed_by  = "terraform"
  }
  required_apis = toset([
    "artifactregistry.googleapis.com",
    "compute.googleapis.com",
    "container.googleapis.com",
    "iam.googleapis.com",
    "iamcredentials.googleapis.com",
    "logging.googleapis.com",
    "monitoring.googleapis.com",
    "redis.googleapis.com",
    "secretmanager.googleapis.com",
    "servicenetworking.googleapis.com",
    "sqladmin.googleapis.com",
    "sts.googleapis.com",
  ])
}

resource "google_project_service" "required" {
  for_each = local.required_apis

  project            = var.project_id
  service            = each.value
  disable_on_destroy = false
}

module "vpc" {
  source = "./modules/vpc"

  project_id    = var.project_id
  region        = var.region
  name          = local.name
  network_cidr  = "10.0.0.0/20"
  pods_cidr     = "10.4.0.0/14"
  services_cidr = "10.8.0.0/20"

  depends_on = [google_project_service.required]
}

module "artifact_registry" {
  source = "./modules/artifact-registry"

  project_id = var.project_id
  region     = var.region
  name       = "atlas"
  labels     = local.labels

  depends_on = [google_project_service.required]
}

module "secret_manager" {
  source = "./modules/secret-manager"

  project_id                        = var.project_id
  labels                            = local.labels
  workload_identity_namespace       = "atlas"
  workload_identity_service_account = "orders-api"
  terraform_service_account_email   = var.terraform_service_account_email

  depends_on = [google_project_service.required]
}

module "cloud_sql" {
  source = "./modules/cloud-sql"

  project_id          = var.project_id
  region              = var.region
  name                = local.name
  environment         = var.environment
  network_id          = module.vpc.network_id
  tier                = var.cloud_sql_tier
  deletion_protection = var.deletion_protection

  depends_on = [module.vpc]
}

module "memorystore" {
  source = "./modules/memorystore"

  project_id        = var.project_id
  region            = var.region
  name              = local.name
  environment       = var.environment
  network_id        = module.vpc.network_id
  reserved_ip_range = module.vpc.redis_range_name

  depends_on = [module.vpc]
}

module "networking" {
  source = "./modules/networking"

  project_id          = var.project_id
  region              = var.region
  name                = local.name
  network_id          = module.vpc.network_id
  network_name        = module.vpc.network_name
  subnet_name         = module.vpc.subnet_name
  subnet_cidr         = module.vpc.subnet_cidr
  geo_blocked_regions = var.geo_blocked_regions

  depends_on = [module.vpc]
}

module "gke" {
  source = "./modules/gke"

  project_id                 = var.project_id
  region                     = var.region
  node_locations             = var.gke_node_locations
  name                       = "atlas-cluster"
  network_id                 = module.vpc.network_id
  subnet_id                  = module.vpc.subnet_id
  pods_range_name            = module.vpc.pods_range_name
  services_range_name        = module.vpc.services_range_name
  master_authorized_networks = var.master_authorized_networks
  labels                     = local.labels

  depends_on = [module.vpc, module.networking]
}

resource "google_artifact_registry_repository_iam_member" "gke_reader" {
  project    = var.project_id
  location   = module.artifact_registry.location
  repository = module.artifact_registry.repository_id
  role       = "roles/artifactregistry.reader"
  member     = "serviceAccount:${module.gke.node_service_account_email}"
}

module "github_wif" {
  source = "./modules/github-wif"

  project_id  = var.project_id
  github_repo = var.github_repo

  depends_on = [google_project_service.required]
}

resource "random_password" "rabbitmq" {
  length  = 32
  special = true
}

resource "google_secret_manager_secret_version" "mysql_root" {
  secret      = module.secret_manager.secret_ids["atlas-mysql-root-password"]
  secret_data = module.cloud_sql.root_password
}

resource "google_secret_manager_secret_version" "mysql_app" {
  secret      = module.secret_manager.secret_ids["atlas-mysql-app-password"]
  secret_data = module.cloud_sql.app_password
}

resource "google_secret_manager_secret_version" "redis" {
  secret      = module.secret_manager.secret_ids["atlas-redis-password"]
  secret_data = module.memorystore.auth_string
}

resource "google_secret_manager_secret_version" "rabbitmq" {
  secret      = module.secret_manager.secret_ids["atlas-rabbitmq-password"]
  secret_data = random_password.rabbitmq.result
}
