# Atlas Phase 1–2 Deployment and Testing Manual

This is the operator runbook for the code delivered from:

- `docs/stages/phase-01-foundations.md`
- `docs/stages/phase-02-infrastructure-as-code.md`

Run commands from the repository root unless a section says otherwise.

```bash
cd /Users/s/Developer/personal/atlas
```

## 1. Current delivery boundary

| Capability | Status | How it is deployed |
|---|---|---|
| Full application stack | Ready | Docker Compose on the local machine |
| GCP foundation | Ready to plan/apply | Terraform |
| Linux VM configuration | Ready for a separately created VM | Ansible |
| Application workloads on GKE | Not in Phase 1–2 | Requires Phase 3 Kubernetes manifests |
| Public TLS ingress and DNS | Not in Phase 1–2 | Requires Phase 3 |
| Cloud Armor attachment | Policy exists in Phase 2 | Attached to the GKE backend in Phase 3 |

Do not run `make deploy-gcp` yet. That target now stops with an explanatory error until `kubernetes/overlays/gcp-dev` exists. Phase 2 creates the cluster and supporting services; it does not create the Kubernetes Deployments, Services, RabbitMQ workload, Ingress, or certificate.

The Terraform apply is intentionally not automatic. It creates billable GKE, Cloud SQL, Memorystore, NAT, logging, and storage resources.

## 2. What was implemented

### Phase 1: local platform

- MySQL 8, Redis 7, RabbitMQ 3.13, Prometheus, the Go API, Python worker, and Nginx frontend in one health-ordered Compose stack.
- Named data volumes, a dedicated Docker network, CPU/memory limits, container health checks, and restart policies.
- Go orders API with create/get/list endpoints, RFC 7807 errors, request IDs, rate limiting, graceful shutdown, embedded migrations, cache-aside Redis access, confirmed RabbitMQ publishing, structured logs, Prometheus metrics, and OpenTelemetry instrumentation.
- Python worker with bounded RabbitMQ consumption, retries, dead-letter routing, idempotency claims, transactional state updates, processed-order cache invalidation, graceful draining, structured logs, and metrics.
- Nginx dashboard and reverse proxy with security headers, JSON access logs, rate limiting, and links to Prometheus and RabbitMQ.
- Unit, race, coverage, integration, lint, image-build, deep-health, and end-to-end test paths.

### Phase 2: GCP infrastructure

- Versioned GCS Terraform backend with uniform bucket access and cleanup of non-current state versions after 30 days.
- Custom VPC, private GKE nodes, secondary Pod/Service ranges, private service access, explicit egress, Cloud NAT, firewall rules, and Cloud Armor policy.
- GKE Standard cluster with Workload Identity, master authorized networks, shielded autoscaling nodes, network policy, logging, monitoring, auto-repair, and maintenance policy.
- Private-IP-only Cloud SQL for MySQL with backups, point-in-time recovery, maintenance settings, and generated users/passwords.
- Private Memorystore for Redis with AUTH, server-authenticated TLS, and environment-dependent availability tier.
- Artifact Registry cleanup policies and GKE pull access.
- Secret Manager secrets and repository-scoped, keyless GitHub Workload Identity Federation.
- Ansible dynamic GCE inventory and reusable roles for Linux baseline hardening, Docker, the Cloud Ops Agent, and Nginx.

## 3. Prerequisites

Install and start:

- Docker Desktop or another Docker engine with Compose v2.
- `mise`.
- Google Cloud CLI for GCP work.
- A GCP project with billing enabled for a cloud deployment.
- A real public domain name for the future Phase 3 ingress value.

Install the pinned project tools:

```bash
mise install
mise current
docker info
docker compose version
```

The pinned tools include Go 1.26.5, Python 3.12, Terraform 1.9.8, kubectl 1.31, Helm 3.16, Kustomize 5.5, Trivy 0.72.0, golangci-lint 2.12.2, ShellCheck 0.10, and Hadolint 2.14.0.

Install Python worker development dependencies once:

```bash
make deps
```

If `mise` is not activated in the shell, prefix commands with `mise exec --`, for example `mise exec -- make test`.

## 4. Deploy locally

### 4.1 Configure local secrets

```bash
cp .env.example .env
```

Edit `.env` and replace every `change-me-*` value. In this phase the values are interpolated into DSNs and URLs, so use strong URL-safe strings containing letters, numbers, `_`, and `-`. Do not commit `.env`.

Validate the resolved Compose model without starting anything:

```bash
docker compose --env-file .env config --quiet
```

### 4.2 Start the stack

The guided path installs pinned tools and worker dependencies if necessary, builds images, starts containers, and waits for Nginx:

```bash
scripts/bootstrap-local.sh
```

For later starts:

```bash
make up
```

Watch startup and confirm all seven services become healthy:

```bash
docker compose ps
docker compose logs --tail=100 orders-api worker
```

Expected endpoints:

| Component | URL |
|---|---|
| Dashboard | `http://localhost` |
| API shallow health | `http://localhost/api/v1/healthz` |
| API dependency readiness | `http://localhost/api/v1/readyz` |
| API direct port | `http://localhost:8080` |
| Worker metrics | `http://localhost:8081/metrics` |
| Prometheus | `http://localhost:9090` |
| RabbitMQ management | `http://localhost:15672` |

RabbitMQ uses `RABBITMQ_DEFAULT_USER` and `RABBITMQ_DEFAULT_PASS` from `.env`.

### 4.3 Run the deep health check

The health script needs the RabbitMQ credentials in its process environment:

```bash
set -a
. ./.env
set +a
python3 scripts/health-check.py
```

Pass condition: Nginx, API shallow health, API readiness, Prometheus, RabbitMQ, MySQL TCP, and Redis TCP all show `healthy` and the command exits zero.

### 4.4 Run an order end to end

Create an order:

```bash
ORDER_RESPONSE="$(curl -fsS \
  -H 'Content-Type: application/json' \
  -d '{"user_id":"00000000-0000-0000-0000-000000000001","items":[{"product_id":"manual-test","quantity":2,"price":19.95}]}' \
  http://localhost/api/v1/orders)"

printf '%s\n' "${ORDER_RESPONSE}"
ORDER_ID="$(printf '%s' "${ORDER_RESPONSE}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')"
```

Poll the individual-order endpoint. This endpoint is important because it also verifies that the worker invalidates the earlier `PENDING` cache entry after processing:

```bash
ORDER_STATUS=""
for attempt in $(seq 1 30); do
  ORDER_JSON="$(curl -fsS "http://localhost/api/v1/orders/${ORDER_ID}")"
  ORDER_STATUS="$(printf '%s' "${ORDER_JSON}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"])')"
  printf 'attempt=%s status=%s\n' "${attempt}" "${ORDER_STATUS}"
  [ "${ORDER_STATUS}" = "PROCESSED" ] && break
  sleep 1
done
test "${ORDER_STATUS}" = "PROCESSED"
```

List orders:

```bash
curl -fsS 'http://localhost/api/v1/orders?page=1&per_page=20' | python3 -m json.tool
```

Confirm Prometheus scraped an API request series:

```bash
curl -fsS --get \
  --data-urlencode 'query=http_requests_total' \
  http://localhost:9090/api/v1/query \
  | python3 -c 'import json,sys; data=json.load(sys.stdin); assert data["status"] == "success" and data["data"]["result"], "no API request series found"; print("Prometheus API metrics: OK")'
```

## 5. Test the codebase

Keep the Compose stack running for integration and end-to-end tests.

### 5.1 Static analysis

```bash
make lint
terraform -chdir=infrastructure/terraform init -backend=false
terraform -chdir=infrastructure/terraform validate
```

`make lint` runs golangci-lint, Ruff, ShellCheck, Hadolint, and Terraform formatting checks. The backend-disabled initialization downloads providers for local validation without creating a state bucket or contacting a configured backend.

### 5.2 Unit, race, and coverage tests

```bash
make test
```

Pass conditions:

- Every Go test passes under the race detector.
- Combined Go service/handler coverage is at least 80%.
- Every Python worker test passes.
- Python worker coverage is at least 80%.

Coverage details:

```bash
go tool cover -func=applications/orders-api/coverage.out
cd applications/worker
.venv/bin/python -m coverage report -m
cd ../..
```

### 5.3 MySQL integration test

This test is skipped unless its DSN is explicitly set. Exporting it ensures the test really runs rather than silently passing through a skip:

```bash
set -a
. ./.env
set +a
export ATLAS_INTEGRATION_MYSQL_DSN="${MYSQL_USER}:${MYSQL_PASSWORD}@tcp(127.0.0.1:3306)/${MYSQL_DATABASE}?parseTime=true&multiStatements=true"

cd applications/orders-api
go test -v -race -tags=integration ./tests/...
cd ../..
```

Pass condition: `TestMySQLOrderLifecycle` reports `PASS`, not `SKIP`.

### 5.4 Container build and vulnerability scan

```bash
make build
make scan
```

`make scan` pulls current copies of the pinned base images, rebuilds the applications, and fails if Trivy finds a HIGH or CRITICAL image vulnerability. Review and update the affected base image or dependency; do not suppress findings without a documented exception.

### 5.5 Recommended local release gate

```bash
docker compose --env-file .env config --quiet
make lint
terraform -chdir=infrastructure/terraform init -backend=false
terraform -chdir=infrastructure/terraform validate
make test
make build
make scan
make up
set -a
. ./.env
set +a
python3 scripts/health-check.py
```

Then run the order and Prometheus checks from section 4.4.

## 6. Stop or reset the local deployment

Preserve containers and volumes but stop processes:

```bash
docker compose stop
```

Remove containers and the network while retaining named data volumes:

```bash
docker compose down
```

Fully reset MySQL, Redis, and RabbitMQ data:

```bash
make down
```

`make down` runs `docker compose down -v`. The `-v` permanently removes the three named data volumes. Use it only when a clean local database and queue are intended.

## 7. Provision GCP infrastructure

### 7.1 Cost and environment safety

Use a dedicated GCP project for each Atlas environment. Several resource names are intentionally fixed within a project (`atlas-cluster`, the `atlas` registry, and the GitHub identity pool), so the current root module is not designed to install dev, staging, and production side by side in one project.

Before applying:

- Confirm the active project and billing account.
- Use a real operator public egress CIDR, normally a single IPv4 address with `/32`.
- Never leave the documentation CIDR `203.0.113.10/32` in the variable file.
- Do not add the whole internet (`0.0.0.0/0`) to GKE master authorized networks.
- Ensure no other person or pipeline is applying the same state concurrently.
- Review expected cost in the [Google Cloud pricing calculator](https://cloud.google.com/products/calculator).

### 7.2 Authenticate and select the project

Set shell variables explicitly:

```bash
export GCP_PROJECT_ID="your-real-project-id"
export ATLAS_REGION="us-central1"

gcloud auth login
gcloud auth application-default login
gcloud config set project "${GCP_PROJECT_ID}"
gcloud auth list --filter=status:ACTIVE
gcloud config get-value project
gcloud beta billing projects describe "${GCP_PROJECT_ID}"
```

The final command must show `billingEnabled: true`. The Google provider and GCS backend use Application Default Credentials on a workstation; logging in to `gcloud` alone is not the same credential path. See Google Cloud's [ADC setup](https://cloud.google.com/docs/authentication/provide-credentials-adc) and [billing verification](https://cloud.google.com/billing/docs/how-to/verify-billing-enabled).

The operator identity must be allowed to enable project services and create the networking, IAM, GKE, SQL, Redis, Secret Manager, Artifact Registry, storage, and security-policy resources declared by Terraform.

### 7.3 Create the environment variable file

```bash
cp infrastructure/terraform/terraform.tfvars.example \
  infrastructure/terraform/terraform.tfvars
```

Edit `infrastructure/terraform/terraform.tfvars`:

```hcl
project_id  = "your-real-project-id"
region      = "us-central1"
environment = "dev"
domain      = "atlas.example.com"
github_repo = "your-github-user/atlas"

gke_node_locations = [
  "us-central1-a",
  "us-central1-b",
]

master_authorized_networks = [
  { cidr_block = "YOUR.PUBLIC.EGRESS.IP/32", display_name = "operator" },
]
```

`terraform.tfvars`, generated plans, `.terraform`, and state files are ignored by Git. The example and `.terraform.lock.hcl` remain commit-worthy.

Every `gke_node_locations` value must be a zone in `region`. The list controls the temporary GKE bootstrap pool as well as the managed primary pool; the example deliberately uses `us-central1-a` and `us-central1-b` to avoid the prior capacity stockout in `us-central1-c`.

GitHub-hosted runner addresses are broad and can change. Workload Identity Federation authenticates the runner but does not bypass GKE's network allowlist. A future CI deployment needs a deliberately designed network path such as a runner with controlled egress, a self-hosted runner in the VPC, or a revised control-plane endpoint strategy.

### 7.4 Bootstrap remote state

This is the first cloud-mutating command:

```bash
infrastructure/scripts/tf-init.sh "${GCP_PROJECT_ID}"
```

It creates or reuses `gs://${GCP_PROJECT_ID}-atlas-tfstate`, enables uniform bucket-level access and versioning, installs the 30-day non-current-version lifecycle rule, and initializes the backend prefix `atlas/terraform/state`.

Verify it:

```bash
gcloud storage buckets describe \
  "gs://${GCP_PROJECT_ID}-atlas-tfstate" \
  --project "${GCP_PROJECT_ID}"
```

The GCS backend supports state locking, and HashiCorp recommends bucket versioning for recovery. See the [Terraform GCS backend reference](https://developer.hashicorp.com/terraform/language/backend/gcs).

Generated database and Redis credentials are sensitive values in Terraform state even though runtime copies are stored in Secret Manager. Restrict state-bucket IAM accordingly; never print, download, or commit the state for routine inspection.

### 7.5 Validate and create a saved plan

```bash
terraform -chdir=infrastructure/terraform fmt -check -recursive
terraform -chdir=infrastructure/terraform validate
terraform -chdir=infrastructure/terraform plan -out=tfplan
terraform -chdir=infrastructure/terraform show tfplan
```

Review all create/change/destroy actions, especially:

- Active project, region, environment, and domain.
- GKE authorized CIDRs and private-node configuration.
- Cloud SQL has no public IPv4 address.
- Redis uses private service access, AUTH, and TLS.
- IAM bindings are scoped to the intended GitHub repository.
- No unexpected deletion or replacement.

Saved Terraform plans can contain sensitive data and must not be committed. Applying a saved plan executes that reviewed plan without a second prompt; this is Terraform's documented saved-plan behavior. See [`terraform plan`](https://developer.hashicorp.com/terraform/cli/commands/plan) and [`terraform apply`](https://developer.hashicorp.com/terraform/cli/commands/apply).

### 7.6 Apply the reviewed plan

```bash
terraform -chdir=infrastructure/terraform apply tfplan
```

Do not recreate the plan between review and apply unless you review the replacement. After apply:

```bash
terraform -chdir=infrastructure/terraform output
terraform -chdir=infrastructure/terraform state list
```

### 7.7 Verify GKE access and nodes

```bash
CLUSTER_NAME="$(terraform -chdir=infrastructure/terraform output -raw gke_cluster_name)"
CLUSTER_REGION="$(terraform -chdir=infrastructure/terraform output -raw gke_region)"

gke-gcloud-auth-plugin --version
gcloud container clusters get-credentials "${CLUSTER_NAME}" \
  --region "${CLUSTER_REGION}" \
  --project "${GCP_PROJECT_ID}"

kubectl config current-context
kubectl get nodes -o wide
kubectl get namespaces
```

`get-credentials` changes the current kubectl context. Confirm it before every later cluster mutation. Google documents the authentication plugin and context behavior in [GKE cluster access](https://cloud.google.com/kubernetes-engine/docs/how-to/cluster-access-for-kubectl).

If access times out or is denied, confirm that the machine's current public egress IP still matches `master_authorized_networks`. GKE recommends restricting the external control-plane endpoint with authorized networks; see [GKE network isolation](https://cloud.google.com/kubernetes-engine/docs/how-to/latest/network-isolation).

### 7.8 Verify each managed service

For a `dev` environment, the generated instance names are `atlas-dev-mysql` and `atlas-dev-redis`:

```bash
gcloud artifacts repositories describe atlas \
  --location "${ATLAS_REGION}" \
  --project "${GCP_PROJECT_ID}"

gcloud sql instances describe atlas-dev-mysql \
  --project "${GCP_PROJECT_ID}" \
  --format='yaml(ipAddresses,settings.ipConfiguration,settings.backupConfiguration)'

gcloud redis instances describe atlas-dev-redis \
  --region "${ATLAS_REGION}" \
  --project "${GCP_PROJECT_ID}" \
  --format='yaml(host,port,connectMode,authEnabled,transitEncryptionMode,tier,redisVersion)'

gcloud secrets list \
  --project "${GCP_PROJECT_ID}" \
  --filter='name:atlas-'

gcloud compute security-policies describe atlas-dev-waf \
  --project "${GCP_PROJECT_ID}"

gcloud compute routers nats describe atlas-dev-nat \
  --router atlas-dev-router \
  --region "${ATLAS_REGION}" \
  --project "${GCP_PROJECT_ID}"
```

Pass conditions:

- The registry exists in the selected region.
- Cloud SQL reports private addressing and `ipv4Enabled: false`.
- Redis reports `PRIVATE_SERVICE_ACCESS`, AUTH enabled, and `SERVER_AUTHENTICATION`.
- The four `atlas-*password` secrets exist. Do not print their payloads just to prove existence.
- The Armor policy and NAT configuration exist.

Cloud SQL and Memorystore addresses are intentionally not reachable directly from a normal laptop. Google documents Cloud SQL private-IP access from a source in the connected VPC and Memorystore's internal-IP/private-service-access model in [Cloud SQL private IP](https://cloud.google.com/sql/docs/mysql/configure-private-ip) and [Memorystore networking](https://cloud.google.com/memorystore/docs/redis/networking).

Optional TCP-only validation from the GKE VPC:

```bash
SQL_PRIVATE_IP="$(terraform -chdir=infrastructure/terraform output -raw cloud_sql_private_ip)"
REDIS_PRIVATE_IP="$(terraform -chdir=infrastructure/terraform output -raw redis_host)"
REDIS_PORT="$(gcloud redis instances describe atlas-dev-redis \
  --region "${ATLAS_REGION}" \
  --project "${GCP_PROJECT_ID}" \
  --format='value(port)')"

kubectl run atlas-connectivity-check \
  --rm --attach --restart=Never \
  --image=busybox:1.36 \
  -- /bin/sh -c "nc -zvw5 ${SQL_PRIVATE_IP} 3306 && nc -zvw5 ${REDIS_PRIVATE_IP} ${REDIS_PORT}"
```

This proves routing and TCP reachability only. Configuration inspection proves AUTH/TLS is required; functional database/Redis authentication will be exercised by application workloads in Phase 3.

### 7.9 Prove Terraform idempotence

```bash
terraform -chdir=infrastructure/terraform plan
```

Pass condition: Terraform reports `No changes`. Any drift must be understood before continuing.

## 8. Build and push application images to GCP

The Artifact Registry repository must exist first, so apply Terraform before this section. Use a committed revision so the image tag is traceable:

```bash
export IMAGE_TAG="$(git rev-parse --short HEAD)"

make push \
  GIT_SHA="${IMAGE_TAG}" \
  GCP_PROJECT="${GCP_PROJECT_ID}" \
  REGION="${ATLAS_REGION}"
```

The target configures Docker's Google credential helper, then builds, tags, and pushes `orders-api`, `worker`, and `frontend`. Google recommends credential helpers or short-lived tokens over long-lived service-account keys; see [Artifact Registry Docker authentication](https://cloud.google.com/artifact-registry/docs/docker/authentication).

Verify tags:

```bash
gcloud artifacts docker images list \
  "${ATLAS_REGION}-docker.pkg.dev/${GCP_PROJECT_ID}/atlas" \
  --include-tags \
  --project "${GCP_PROJECT_ID}"
```

Stop here for Phases 1–2. The images are stored, but there are no application resources on GKE until Phase 3 is implemented.

## 9. Validate and use Ansible

The Terraform stack does not create general-purpose VMs. This section is only for an independently created disposable Debian/Ubuntu VM. The dynamic inventory selects instances labeled:

- `atlas_environment=dev`
- `atlas_role=docker-host` for the Docker playbook

Create an isolated controller environment and install the required collections:

```bash
python -m venv infrastructure/ansible/.venv
infrastructure/ansible/.venv/bin/pip install ansible-core google-auth requests
infrastructure/ansible/.venv/bin/ansible-galaxy collection install \
  -r infrastructure/ansible/requirements.yml
```

Run offline syntax validation first:

```bash
cd infrastructure/ansible
.venv/bin/ansible-playbook -i localhost, playbooks/common.yml --syntax-check
.venv/bin/ansible-playbook -i localhost, playbooks/docker-host.yml --syntax-check
cd ../..
```

Load the live GCP inventory:

```bash
export GCP_PROJECT="${GCP_PROJECT_ID}"
cd infrastructure/ansible
.venv/bin/ansible-inventory --graph
.venv/bin/ansible-inventory --host YOUR_VM_NAME
```

The inventory prefers a VM public NAT address and otherwise uses its private address. A private-only VM requires a real route from the controller, such as VPN, bastion, or an explicit IAP SSH setup; the current `ansible.cfg` does not automatically tunnel through IAP.

Verify SSH and sudo before hardening:

```bash
.venv/bin/ansible YOUR_VM_NAME \
  --module-name ping \
  --user YOUR_SSH_USER \
  --become
```

Preview one host at a time:

```bash
.venv/bin/ansible-playbook playbooks/common.yml \
  --check --diff \
  --limit YOUR_VM_NAME \
  --user YOUR_SSH_USER
```

Review the SSH and UFW changes carefully, then apply:

```bash
.venv/bin/ansible-playbook playbooks/common.yml \
  --limit YOUR_VM_NAME \
  --user YOUR_SSH_USER

.venv/bin/ansible-playbook playbooks/docker-host.yml \
  --limit YOUR_VM_NAME \
  --user YOUR_SSH_USER
```

Run the same playbook again. The idempotence pass condition is `changed=0` for stable resources. Check mode is a simulation and some modules cannot fully predict changes; see the [Ansible check/diff documentation](https://docs.ansible.com/projects/ansible/latest/playbook_guide/playbooks_checkmode.html). The dynamic inventory requires `requests` and `google-auth`, as documented by the [GCP compute inventory plugin](https://docs.ansible.com/projects/ansible/latest/collections/google/cloud/gcp_compute_inventory.html).

## 10. Destroy GCP resources safely

Destroy from a reviewed saved plan instead of using the convenience `make teardown` target:

```bash
terraform -chdir=infrastructure/terraform plan -destroy -out=destroy.tfplan
terraform -chdir=infrastructure/terraform show destroy.tfplan
```

Confirm the plan targets the expected project and contains only Atlas-managed resources, then apply that exact plan:

```bash
terraform -chdir=infrastructure/terraform apply destroy.tfplan
terraform -chdir=infrastructure/terraform state list
```

Pass condition: no managed resources remain in the Terraform state. APIs use `disable_on_destroy = false`, so destroying this stack does not disable shared project APIs.

If `deletion_protection = true`, Cloud SQL destruction is deliberately blocked. Change it to `false`, create and review a normal saved plan, apply that plan, and only then create the destroy plan.

The state bucket is bootstrapped outside Terraform and is intentionally retained for recovery/audit history. Delete it only after the state is empty, the environment will never be recovered, and retention is not required. The following command destroys every object version and the bucket itself:

```bash
gcloud storage rm --recursive \
  "gs://${GCP_PROJECT_ID}-atlas-tfstate/" \
  --project "${GCP_PROJECT_ID}"
```

That bucket deletion cannot be undone. Google documents the recursive, all-version behavior in [`gcloud storage rm`](https://cloud.google.com/sdk/gcloud/reference/storage/rm).

## 11. Troubleshooting

| Symptom | Checks and response |
|---|---|
| Compose reports an unset variable | Create `.env`, populate all seven values, and rerun `docker compose --env-file .env config --quiet`. |
| A container is unhealthy | Run `docker compose ps` and `docker compose logs --tail=200 SERVICE`. Check dependency health before restarting the application. |
| API readiness is `503` during startup | Wait for MySQL, Redis, and RabbitMQ health. The API retries startup dependencies for 30 seconds. Inspect `orders-api` logs if it remains unready. |
| Health script returns RabbitMQ `401` or says the password is missing | Export `.env` with `set -a; . ./.env; set +a` in the same shell before running it. |
| Order remains `PENDING` | Inspect `docker compose logs worker rabbitmq`; verify the `order-created` queue and that the worker is healthy. |
| Individual GET remains stale after worker processing | Confirm the worker is the current image and look for cache invalidation warnings; rebuild with `make up`. |
| Port 80, 3306, 6379, 8080, 8081, 9090, or 15672 is occupied | Stop the conflicting local process or adjust Compose host-port mappings. |
| Terraform cannot authenticate | Run both `gcloud auth login` and `gcloud auth application-default login`, then verify the selected project. |
| State backend returns an immediate `403` after IAM changes | Verify bucket IAM and retry after propagation; do not switch to local state. |
| Terraform rejects the GKE module before planning | Replace the example CIDR and provide at least one real `master_authorized_networks` entry. |
| GKE create reports `GCE_STOCKOUT` or Terraform times out | Check the live cluster and Terraform state before retrying. Do not reuse the failed plan; create and review a new plan that places bootstrap and primary nodes only in the configured `gke_node_locations`. |
| `kubectl` cannot reach the control plane | Confirm current context, plugin installation, selected project/region, and current egress CIDR. |
| `kubectl` can reach GKE but no Atlas app exists | Expected after Phase 2; implement and apply Phase 3 manifests. |
| Cloud SQL/Redis cannot be reached from the laptop | Expected for private addresses; test from GKE or another source in the VPC. |
| Ansible inventory is empty | Confirm `GCP_PROJECT`, ADC, VM labels, and Compute API permissions. |
| Ansible cannot SSH to a private VM | Establish VPN/bastion/IAP connectivity and configure SSH explicitly; inventory discovery alone does not create a route. |

## 12. Verification record for the delivered implementation

The full Phase 1 runtime was locally verified on 2026-07-31 with these results:

- All three application images built and all seven Compose services reached healthy state.
- The deep health check passed.
- An order was created and advanced to `PROCESSED` through RabbitMQ and the worker.
- The individual-order endpoint returned the processed state after cache invalidation.
- Prometheus returned `http_requests_total` data.
- Local test containers and volumes were removed after verification; built images were retained.

The code and infrastructure were revalidated on 2026-08-01:

- Go was moved from unsupported 1.23 to security-fixed 1.26.5, affected Go modules were upgraded, and the builder image was pinned to `golang:1.26.5-alpine3.24`.
- Worker and frontend bases were refreshed to `python:3.12.13-alpine3.24` and `nginx:1.29.8-alpine3.23`.
- Go race/unit tests passed with 91.4% service/handler coverage.
- Python worker tests passed: 20 tests with 86.46% coverage.
- golangci-lint, Ruff, ShellCheck, Hadolint, Terraform formatting, Compose resolution, and provider-aware Terraform validation passed.
- The GKE deploy target was confirmed to stop before changing kubectl context while Phase 3 manifests are absent.

An initial current-database Trivy run correctly failed the older cached images and caused the security refresh above. The execution environment exhausted its elevated-run allowance before the refreshed images could be pulled, rebuilt, and rescanned. Therefore `make scan` remains a mandatory release blocker: do not push or deploy until it exits zero on the operator machine.

No GCP state bucket, Terraform plan/apply/destroy, live GKE workload deployment, live Ansible VM mutation, or cloud billing change was performed during local verification. Those steps require the operator's project, CIDRs, domain, GitHub repository, cost review, and explicit cloud credentials.
