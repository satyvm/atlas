# Phase 1–2 Implementation and Test Plan

This plan turns `phase-01-foundations.md` and `phase-02-infrastructure-as-code.md` into independently verifiable delivery gates. Local checks must pass before any GCP plan or apply is attempted.

Operator instructions: [Phase 1–2 Deployment and Testing Manual](../runbooks/phase-01-02-deployment-and-testing.md)

## Implementation plan

### Gate 1 — Local platform foundations

1. Keep all credentials in `.env`; Compose must fail fast when a required value is absent.
2. Run MySQL, Redis, RabbitMQ, the Go API, Python worker, Nginx, and Prometheus on the dedicated `atlas` network with health-based startup ordering and bounded resources.
3. Build the Go API around injected repository, cache, and publisher interfaces. Apply embedded SQL migrations before serving, expose shallow and deep health endpoints, use RFC 7807 errors, publish confirmed durable messages, and support graceful shutdown.
4. Process messages with bounded prefetch, publisher-confirmed retries, dead-letter routing, a renewable idempotency claim, transactional order state changes, structured logs, and Prometheus metrics.
5. Serve a non-root Nginx dashboard that creates, lists, and retrieves orders and links to Prometheus and RabbitMQ.

### Gate 2 — Infrastructure as code

1. Bootstrap a versioned, uniformly accessible GCS state bucket with non-current-version cleanup.
2. Enable required GCP APIs and provision a custom VPC, private service access, explicit egress route, Cloud NAT, firewall rules, and Cloud Armor.
3. Provision private GKE Standard with Workload Identity, authorized control-plane networks, shielded autoscaling nodes, maintenance policy, and Cloud Logging/Monitoring.
4. Provision private Cloud SQL and TLS/AUTH-enabled Memorystore, and publish generated credentials to dedicated Secret Manager secrets.
5. Provision Artifact Registry retention policies and keyless, repository-scoped GitHub Actions federation.
6. Configure VM baselines through idempotent Ansible roles for common hardening, Docker, the Cloud Ops Agent, and Nginx.

### Gate 3 — Environment-specific rollout

1. Copy `terraform.tfvars.example` to an ignored environment tfvars file.
2. Replace the documentation-only CIDR with the operator and CI public egress CIDRs.
3. Run a saved Terraform plan, review cost-bearing and IAM changes, then apply that exact plan.
4. Verify private connectivity from a temporary workload inside the VPC; never test Cloud SQL or Redis by opening public access.
5. Run Ansible first with `--check --diff`, then normally against a disposable VM.

## Testing plan

| Layer | Command | Pass condition |
|---|---|---|
| Go unit/race | `make test` | Race detector passes; service and handler coverage is at least 80%. |
| Python unit | `make test` | Tests pass; total worker coverage is at least 80%. |
| Static analysis | `make lint` | Go, Python, Shell, Dockerfile, and Terraform checks have no errors. |
| Compose schema | `docker compose --env-file .env.example config --quiet` | Compose resolves with no schema error. |
| Go/MySQL integration | `ATLAS_INTEGRATION_MYSQL_DSN='...' make test-int` | Migration plus create/get/list lifecycle passes. |
| Container build | `make build` | All three application images build as non-root images. |
| Local smoke | `make up && scripts/health-check.py` | Every shallow/deep dependency check is green. |
| Order E2E | POST an order, poll its ID | API returns 201 and worker advances status to `PROCESSED`. |
| Metrics E2E | Query Prometheus for `http_requests_total` | At least one API time series is returned. |
| Terraform static | `terraform -chdir=infrastructure/terraform fmt -check -recursive && terraform -chdir=infrastructure/terraform validate` | Formatting and provider-schema validation pass. |
| Terraform plan | `terraform -chdir=infrastructure/terraform plan -out=tfplan` | Saved plan succeeds with expected resources and no public node/SQL IP. |
| Ansible static/check | `ansible-playbook --syntax-check ...` then `--check --diff` | Syntax is valid and the second check-mode run is idempotent. |
| Cloud smoke | `gcloud container clusters get-credentials ...` and `kubectl get nodes` | Authorized client reaches a healthy private-node cluster. |
| Destruction drill | Apply in a disposable project, then destroy from a saved review | All billable resources are removed; the remote state bucket is intentionally retained. |

## Safety notes

- Terraform-generated passwords remain sensitive values in encrypted remote state even when Secret Manager is the runtime source of truth. Access to the state bucket therefore needs the same rigor as access to secrets.
- Cloud Armor is created in Phase 2 and attached to a GKE `BackendConfig` in Phase 3, when the ingress backend exists.
- The default GCP VPC is not imported or deleted by this configuration. Atlas does not use it, and deleting an unmanaged shared network from this stack would be unsafe.
- No `terraform apply`, `terraform destroy`, GCS bucket creation, or Ansible mutation is part of local verification.
