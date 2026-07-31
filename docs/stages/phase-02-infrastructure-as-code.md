# Phase 2 — Infrastructure as Code (Weeks 4–6)

> **AI Agent Task Brief** — Self-contained specification. Execute exactly as described with production-grade patterns.

---

## Context

Atlas is a production-grade platform on GCP. Phase 1 delivered a working Docker Compose environment with Go `orders-api`, Python `worker`, Nginx `frontend`, MySQL, Redis, RabbitMQ, and Prometheus. Phase 2 provisions all cloud infrastructure using Terraform and configures servers using Ansible.

## Prerequisites

- Phase 1 complete: all services running locally via `docker compose`
- GCP project exists and `gcloud` is authenticated
- `mise install` has provisioned Terraform 1.9, kubectl 1.31, Helm 3.16
- Billing enabled on GCP project
- A GCS bucket for Terraform state (create via `scripts/tf-init.sh`)

---

## Deliverables

### 1. Terraform Remote State Bootstrap

#### [NEW] `infrastructure/scripts/tf-init.sh`

Create a GCS bucket for Terraform remote state:
- Bucket name: `${PROJECT_ID}-atlas-tfstate`
- Location: `us-central1`
- Versioning: enabled
- Uniform bucket-level access: enabled
- Lifecycle rule: delete non-current versions after 30 days

### 2. Terraform Root Module

#### [NEW] `infrastructure/terraform/versions.tf`
```hcl
terraform {
  required_version = ">= 1.9.0"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 6.0"
    }
    google-beta = {
      source  = "hashicorp/google-beta"
      version = "~> 6.0"
    }
  }
}
```

#### [NEW] `infrastructure/terraform/backend.tf`
```hcl
terraform {
  backend "gcs" {
    bucket = "" # Set via -backend-config or TF_BACKEND_BUCKET env
    prefix = "atlas/terraform/state"
  }
}
```

#### [NEW] `infrastructure/terraform/variables.tf`

Required variables (no defaults for sensitive values):
```hcl
variable "project_id" { type = string }
variable "region" { type = string, default = "us-central1" }
variable "environment" { type = string, default = "dev" }
variable "domain" { type = string, description = "Base domain for TLS ingress" }
variable "github_repo" { type = string, description = "owner/repo for Workload Identity Federation" }
```

#### [NEW] `infrastructure/terraform/main.tf`
Module calls in dependency order:
1. `module.vpc`
2. `module.artifact_registry`
3. `module.secret_manager`
4. `module.cloud_sql` (depends on VPC)
5. `module.memorystore` (depends on VPC)
6. `module.networking` (Cloud NAT, Cloud Armor — depends on VPC)
7. `module.gke` (depends on VPC, networking)

### 3. Terraform Modules

#### [NEW] `infrastructure/terraform/modules/vpc/`

- Custom VPC (delete default network via separate resource)
- Private subnet: `10.0.0.0/20` for GKE nodes
- Secondary ranges:
  - Pods: `10.4.0.0/14` (262,144 IPs)
  - Services: `10.8.0.0/20` (4,096 IPs)
- Private Google Access: enabled
- Flow logs: enabled with 50% sampling
- No default routes — create explicit egress via Cloud NAT

#### [NEW] `infrastructure/terraform/modules/gke/`

Production-grade GKE Standard cluster:
- **Private cluster**: `enable_private_nodes = true`, `enable_private_endpoint = false` (need external access from CI/CD)
- **Master authorized networks**: CI/CD IP ranges + operator IP
- **Workload Identity**: `workload_metadata_config { mode = "GKE_METADATA" }`
- **Release channel**: `REGULAR`
- **Shielded nodes**: secure boot, integrity monitoring
- **Network policy**: Calico enabled
- **Logging**: system + workload logging to Cloud Logging
- **Monitoring**: system + workload metrics to Cloud Monitoring
- **Node pool**:
  - Machine type: `e2-standard-4` (4 vCPU, 16GB)
  - Min nodes: 1, Max nodes: 5 (autoscaling)
  - Auto-upgrade: enabled
  - Auto-repair: enabled
  - Disk: 100GB SSD
  - OAuth scopes: minimal (`logging.write`, `monitoring`, `devstorage.read_only`)
  - Service account: dedicated (not default compute SA)
- **Maintenance window**: Sunday 02:00–06:00 UTC

#### [NEW] `infrastructure/terraform/modules/cloud-sql/`

- MySQL 8.0
- **Tier**: `db-f1-micro` for dev (variable for production upgrade)
- **Private IP only** via private service access (no public IP)
- **Automated backups**: enabled, start time 03:00, retain 7 days
- **Point-in-time recovery**: enabled (binary logging)
- **High availability**: `REGIONAL` for production, `ZONAL` for dev
- **Maintenance window**: Sunday 04:00
- **Database flags**: `slow_query_log=on`, `long_query_time=1`
- **Root password**: generated via `random_password`, stored in Secret Manager
- **App database and user**: created via `google_sql_database` and `google_sql_user`

#### [NEW] `infrastructure/terraform/modules/memorystore/`

- Redis 7.x
- **Tier**: `BASIC` for dev, `STANDARD_HA` for production
- **Memory**: 1GB
- **AUTH enabled**: password stored in Secret Manager
- **Transit encryption**: enabled (TLS)
- **Private service access**: same VPC as GKE
- **Maxmemory policy**: `allkeys-lru`
- **Redis version**: `REDIS_7_2`

#### [NEW] `infrastructure/terraform/modules/artifact-registry/`

- Docker format repository
- Location: same region as GKE
- Cleanup policy: keep last 10 tagged versions, delete untagged after 7 days
- IAM: GKE node service account gets `artifactregistry.reader`

#### [NEW] `infrastructure/terraform/modules/secret-manager/`

Create secrets:
- `atlas-mysql-root-password`
- `atlas-mysql-app-password`
- `atlas-redis-password`
- `atlas-rabbitmq-password`

IAM bindings:
- GKE Workload Identity SA → `secretmanager.secretAccessor` for app secrets
- Terraform SA → `secretmanager.admin` for management

#### [NEW] `infrastructure/terraform/modules/networking/`

- **Cloud NAT**: for private GKE node egress
  - NAT IP allocation: auto
  - Source subnet: `PRIMARY_IP_RANGE`
  - Min ports per VM: 64
  - Logging: errors only
- **Cloud Armor**: security policy
  - Rule 1: OWASP ModSecurity Core Rule Set (preconfigured WAF rules)
  - Rule 2: Rate limiting (1000 req/min per IP)
  - Rule 3: Geo-blocking (optional, configurable)
  - Attach to GKE Ingress backend service
- **Firewall rules**:
  - Allow internal VPC traffic
  - Allow GKE master to nodes (443, 10250)
  - Allow health check ranges (`130.211.0.0/22`, `35.191.0.0/16`)
  - Deny all other ingress (implicit)

### 4. Workload Identity Federation for GitHub Actions

#### [NEW] `infrastructure/terraform/modules/github-wif/`

Keyless authentication from GitHub Actions to GCP:
- Workload Identity Pool: `atlas-github-pool`
- Workload Identity Provider: OIDC with `token.actions.githubusercontent.com`
- Attribute mapping: `google.subject` = `assertion.sub`, `attribute.repository` = `assertion.repository`
- Service Account: `atlas-github-deployer@${project}.iam.gserviceaccount.com`
- Roles: `roles/container.developer`, `roles/artifactregistry.writer`, `roles/secretmanager.secretAccessor`
- Condition: `attribute.repository == "${github_repo}"`

### 5. Ansible Configuration (for VM-based workloads)

#### [NEW] `infrastructure/ansible/inventories/gcp-dev.yml`
Dynamic GCP inventory using `google.cloud.gcp_compute` plugin.

#### [NEW] `infrastructure/ansible/playbooks/common.yml`
Base configuration for all Linux VMs:
- System packages (curl, jq, htop, net-tools)
- NTP configuration
- SSH hardening (disable password auth, root login)
- Firewall (ufw) baseline rules
- Log rotation
- Monitoring agent (Cloud Ops Agent)

#### [NEW] `infrastructure/ansible/playbooks/docker-host.yml`
Docker installation and configuration:
- Install Docker CE from official repo
- Configure daemon.json (log driver: json-file, storage driver: overlay2)
- Add deploy user to docker group
- Enable and start Docker service

#### [NEW] `infrastructure/ansible/roles/`
Roles following Ansible Galaxy structure:
- `common/` — base OS configuration
- `docker/` — Docker CE installation
- `monitoring-agent/` — Cloud Ops Agent
- `nginx/` — Nginx reverse proxy (for non-K8s VMs)

### 6. Terraform Validation

#### [NEW] `infrastructure/terraform/terraform.tfvars.example`
```hcl
project_id  = "your-gcp-project-id"
region      = "us-central1"
environment = "dev"
domain      = "atlas.yourdomain.com"
github_repo = "yourusername/atlas"
```

---

## Success Criteria

1. `terraform validate` passes
2. `terraform plan` shows all resources to be created with no errors
3. `terraform apply` completes — GKE cluster, Cloud SQL, Memorystore, Artifact Registry, Secret Manager all provisioned
4. `gcloud container clusters get-credentials atlas-cluster --region us-central1` succeeds
5. `kubectl get nodes` shows healthy nodes
6. Cloud SQL is reachable from within VPC only (private IP)
7. Memorystore Redis is reachable from within VPC only
8. Secrets exist in Secret Manager
9. `terraform destroy` cleanly removes all resources (cost control)
10. Ansible playbook `common.yml` runs against a test VM without errors

## Anti-Patterns to Avoid

- ❌ Using default VPC or default compute service account
- ❌ Public IPs on GKE nodes or Cloud SQL
- ❌ Storing secrets in Terraform state — use `random_password` + Secret Manager
- ❌ Hardcoded project IDs or regions — use variables everywhere
- ❌ Missing `versions.tf` — always pin provider versions
- ❌ Single monolithic `main.tf` — use modules for every resource group
- ❌ Ignoring `terraform.lock.hcl` — commit it for reproducibility
- ❌ Using `terraform apply` without a saved plan file
- ❌ Missing lifecycle rules on Artifact Registry — images accumulate cost
- ❌ Using JSON service account keys for CI/CD — use Workload Identity Federation
