# Atlas — Master Implementation Plan

> Production-grade, GCP-native self-service hybrid platform.
> Every component follows industrial-standard patterns. No shortcuts, no toy implementations.

---

## Resolved Configuration

| Item | Decision |
|---|---|
| **Cloud Provider** | Google Cloud Platform (existing project) |
| **Domain** | Custom domain — TLS via cert-manager + Let's Encrypt |
| **Git Hosting** | Personal GitHub account |
| **CI/CD Auth** | Workload Identity Federation (keyless GitHub → GCP) |
| **Local Tooling** | `mise` for Go, Python, Terraform, kubectl, Helm, etc. |
| **Container Registry** | GCP Artifact Registry |
| **Kubernetes** | GKE Standard (private cluster, Workload Identity) |
| **Database** | Cloud SQL for MySQL 8.0 (private IP, HA, automated backup) |
| **Cache** | Memorystore for Redis 7 (AUTH + TLS, private IP) |
| **Secrets** | GCP Secret Manager + External Secrets Operator |

---

## Production Standards (Enforced Everywhere)

These are non-negotiable across all phases:

### Containers
- Multi-stage builds → `gcr.io/distroless/static:nonroot` or `python:3.12-slim` with custom non-root user
- `.dockerignore` in every application directory
- No `latest` tag — always `git SHA` or semver
- Trivy scan on every build — fail on CRITICAL/HIGH

### Code
- Go: `golangci-lint`, standard project layout (`cmd/`, `internal/`), `slog` JSON logging, graceful shutdown
- Python: `pyproject.toml` (PEP 621), Ruff lint+format, Pydantic Settings, structured logging
- Bash: `set -euo pipefail`, shellcheck, used only for glue/bootstrap
- All: pre-commit hooks, conventional commits, semantic versioning

### Kubernetes
- Resource requests AND limits on every container
- Readiness, liveness, and startup probes
- Pod Disruption Budgets on stateful and critical workloads
- `runAsNonRoot: true`, `readOnlyRootFilesystem: true`, drop all capabilities
- NetworkPolicy default-deny per namespace
- Dedicated ServiceAccounts with Workload Identity bindings

### Networking & Security
- Private GKE cluster — no public node IPs
- Cloud NAT for egress, Cloud Armor WAF on ingress
- Zero secrets in Git, ConfigMaps, or environment variables
- All inter-service communication authenticated

### Observability
- OpenTelemetry SDK for distributed traces (OTLP exporter)
- Prometheus metrics with proper label cardinality
- Structured JSON logs with trace/span ID correlation
- RED method (Rate, Errors, Duration) for services
- USE method (Utilization, Saturation, Errors) for infrastructure

### CI/CD
- GitHub Actions: lint → test → scan → build → push → deploy
- Workload Identity Federation for keyless GCP auth
- Kustomize overlays for environment promotion
- Automated rollback on failed smoke tests

---

## Architecture

```text
┌──────────────────────────────────────────────────────────────────────────┐
│                        Google Cloud Platform                             │
│                                                                          │
│  ┌────────────────────────────────────────────────────────────────────┐  │
│  │                    VPC (10.0.0.0/16) — Private                    │  │
│  │                                                                    │  │
│  │  ┌──────────┐  ┌──────────────────────────────────────────────┐   │  │
│  │  │Cloud NAT │  │  Private GKE Standard Cluster                │   │  │
│  │  │(egress)  │  │                                              │   │  │
│  │  └──────────┘  │  Namespace: atlas                            │   │  │
│  │                │  ┌──────────┐ ┌────────┐ ┌───────────────┐  │   │  │
│  │  ┌──────────┐  │  │orders-api│ │worker  │ │event-processor│  │   │  │
│  │  │Cloud     │  │  │(Go)     │ │(Python)│ │(Rust)         │  │   │  │
│  │  │Armor WAF │  │  └────┬────┘ └───┬────┘ └───────┬───────┘  │   │  │
│  │  └────┬─────┘  │       │          │               │          │   │  │
│  │       │        │  ┌────▼──┐  ┌────▼────┐  ┌──────▼──────┐   │   │  │
│  │  ┌────▼─────┐  │  │Rabbit │  │Prometheus│  │Kafka        │   │   │  │
│  │  │GKE       │  │  │MQ     │  │+OTel Coll│  │(Strimzi)   │   │   │  │
│  │  │Ingress   │  │  └───────┘  └──────────┘  └─────────────┘   │   │  │
│  │  │+ cert-mgr│  └──────────────────────────────────────────────┘   │  │
│  │  └──────────┘                                                      │  │
│  │                                                                    │  │
│  │  ┌────────────┐  ┌────────────┐  ┌──────────┐  ┌──────────────┐  │  │
│  │  │Cloud SQL   │  │Memorystore │  │Artifact  │  │Secret Manager│  │  │
│  │  │MySQL 8 (HA)│  │Redis 7     │  │Registry  │  │              │  │  │
│  │  │Private IP  │  │AUTH+TLS    │  │(Docker)  │  │              │  │  │
│  │  │Auto-backup │  │Private IP  │  └──────────┘  └──────────────┘  │  │
│  │  └────────────┘  └────────────┘                                   │  │
│  └────────────────────────────────────────────────────────────────────┘  │
│                                                                          │
│  GitHub Actions ──► Workload Identity Federation ──► Deploy to GKE      │
└──────────────────────────────────────────────────────────────────────────┘
```

---

## Repository Structure

```text
atlas/
├── .github/
│   ├── workflows/
│   │   ├── ci.yml
│   │   └── deploy.yml
│   ├── CODEOWNERS
│   └── pull_request_template.md
├── .mise.toml                          # Local dev tool versions
├── .pre-commit-config.yaml
├── .editorconfig
├── .gitignore
├── Makefile
├── README.md
├── CHANGELOG.md
│
├── docs/
│   ├── architecture/
│   ├── api/
│   │   └── openapi.yaml
│   ├── adr/
│   ├── runbooks/
│   ├── security/
│   └── stages/                         # ← AI agent task briefs
│       ├── phase-01-foundations.md
│       ├── phase-02-infrastructure-as-code.md
│       ├── phase-03-containers-kubernetes.md
│       ├── phase-04-gitops-argocd.md
│       ├── phase-05-observability.md
│       ├── phase-06-data-messaging.md
│       ├── phase-07-policy-extensibility.md
│       ├── phase-08-self-service-platform.md
│       ├── phase-09-hpc-storage.md
│       └── phase-10-production-readiness.md
│
├── infrastructure/
│   ├── terraform/
│   │   ├── backend.tf
│   │   ├── main.tf
│   │   ├── variables.tf
│   │   ├── outputs.tf
│   │   ├── versions.tf
│   │   └── modules/
│   │       ├── vpc/
│   │       ├── gke/
│   │       ├── cloud-sql/
│   │       ├── memorystore/
│   │       ├── artifact-registry/
│   │       ├── secret-manager/
│   │       └── networking/
│   └── ansible/
│       ├── inventories/
│       ├── roles/
│       └── playbooks/
│
├── applications/
│   ├── orders-api/          (Go)
│   ├── worker/              (Python)
│   ├── event-processor/     (Rust)
│   ├── frontend/            (Nginx)
│   └── platform-cli/        (Python)
│
├── operator/                (Go — atlas-operator)
│
├── kubernetes/
│   ├── base/
│   └── overlays/
│       ├── local/
│       └── gcp-dev/
│
├── platform/
│   ├── argocd/
│   ├── backstage/
│   ├── policies/
│   ├── monitoring/
│   ├── logging/
│   └── external-secrets/
│
├── hpc/
│   ├── slurm/
│   ├── jobs/
│   └── storage/
│
├── scripts/
└── tests/
```

---

## Phase Summary & Stage Documents

Each phase has a dedicated task brief at `docs/stages/phase-NN-*.md` designed to be handed to an AI agent as a self-contained task. Every brief includes: context, prerequisites, exact deliverables with file paths, production patterns, verification criteria, and anti-patterns to avoid.

| Phase | Weeks | Focus | Stage Doc |
|---|---|---|---|
| 1 | 1–3 | Foundations: local lab, Docker Compose, core services | `phase-01-foundations.md` |
| 2 | 4–6 | Infrastructure as Code: Terraform GCP modules, Ansible | `phase-02-infrastructure-as-code.md` |
| 3 | 7–9 | Containers & Kubernetes: GKE deployment, probes, HPA | `phase-03-containers-kubernetes.md` |
| 4 | 10–11 | GitOps: Argo CD, environment promotion, drift detection | `phase-04-gitops-argocd.md` |
| 5 | 12–14 | Observability: Prometheus, Grafana, Loki, OTel, alerts | `phase-05-observability.md` |
| 6 | 15–17 | Data & Messaging: MySQL migrations, Redis, RabbitMQ, Kafka | `phase-06-data-messaging.md` |
| 7 | 18–19 | Policy & Extensibility: Kyverno, CRD, Go operator | `phase-07-policy-extensibility.md` |
| 8 | 20–21 | Self-Service: Backstage portal, software templates | `phase-08-self-service-platform.md` |
| 9 | 22–23 | HPC: Slurm cluster, Lustre storage, job submission | `phase-09-hpc-storage.md` |
| 10 | 24 | Production Readiness: chaos testing, runbooks, docs | `phase-10-production-readiness.md` |

---

## First Milestone (Phase 1, Weeks 1–2)

Build and verify this flow locally, then deploy to GKE:

```text
Nginx (frontend)
    ↓ /api/*
Go orders-api
    ├──→ MySQL (persist order)
    ├──→ Redis (cache order)
    └──→ RabbitMQ (publish order.created)
              ↓
      Python worker (consume, process, update status)

Prometheus ←── scrape /metrics from orders-api + worker
```

**Local:** `docker-compose up --build`
**Cloud:** `make deploy-gcp` → GKE with Cloud SQL + Memorystore

---

## Verification Plan

### Per-Phase Verification
Each stage doc contains its own verification section. At minimum every phase must pass:
1. All linters green (`make lint`)
2. All unit tests pass with ≥80% coverage (`make test`)
3. Integration tests pass (`make test-int`)
4. Container images build and scan clean (`make build`, `make scan`)
5. Deployment succeeds on GKE (`make deploy-gcp`)
6. Smoke tests pass against live endpoint

### End-to-End Final Verification (Phase 10)
The complete flow from the Definition of Done section:
1. Developer opens Backstage → generates new service
2. CI builds, scans, pushes container
3. Argo CD deploys to GKE
4. Kyverno validates the deployment
5. Nginx + cert-manager expose it with TLS
6. App uses Cloud SQL and Memorystore
7. Publishes to RabbitMQ and Kafka
8. Prometheus collects metrics, Grafana shows dashboards
9. Alerts fire during simulated failure
10. Batch job submitted to Slurm
11. Terraform reproduces all infrastructure
12. Runbooks document diagnosis and recovery

# Recommended capstone: **Atlas — Self-Service Hybrid Platform**

Build a production-style platform that lets developers:

1. Create an application or batch workload from Backstage.
2. Provision infrastructure using Terraform and Ansible.
3. Deploy automatically through Argo CD.
4. Run container workloads on Kubernetes.
5. Run HPC workloads on Slurm.
6. Use databases, Redis, Kafka, and RabbitMQ.
7. Enforce security policies with Kyverno or OPA.
8. Monitor everything with Prometheus, Grafana, and centralized logging.
9. Recover from failures using documented operational procedures.

This gives you one coherent system instead of unrelated demos.

---

## 1. Project scenario

Imagine your organization has three workload types:

- A web API used by customers.
- Event-driven services processing orders.
- HPC jobs performing large simulations.

Developers currently raise tickets for infrastructure and deployments. Atlas will give them a self-service portal where they can create and operate these workloads.

### Example applications

Build four small applications:

| Application | Technology | Purpose |
|---|---|---|
| `frontend` | Nginx | User-facing interface |
| `orders-api` | Go | REST API and database access |
| `worker` | Python | Processes messages from RabbitMQ |
| `event-processor` | Rust | High-throughput Kafka consumer |
| `platform-cli` | Python | Deployment and operational automation |
| `atlas-operator` | Go | Custom Kubernetes controller |

Bash can be used for bootstrapping, CI utilities, health checks, and administrative scripts.

---

## 2. Proposed architecture

```text
                          Developers
                              |
                         Backstage Portal
                              |
                    Application Template
                              |
                          Git Repository
                              |
                +-------------+-------------+
                |                           |
            Terraform                   App manifests
                |                           |
          AWS infrastructure                |
                |                        Argo CD
                |                           |
        +-------+--------+          Kubernetes / EKS
        |                |                  |
    Linux VMs       Windows VM       +------+------+---------+
        |                               |      |      |
     Ansible                         API    Worker  Event Processor
        |                               |      |      |
   Slurm cluster                      MySQL  RabbitMQ Kafka
        |                               |
  Lustre storage                     Redis
                                           
             Prometheus + Grafana + Logs + Alerts
                              |
                     OPA/Kyverno policies
```

Start locally using containers and virtual machines. Add AWS only after the local version works reliably.

---

# 3. Scope the project into three levels

## Level 1: Core platform

This is the minimum portfolio-ready version:

- Linux
- Networking
- Docker
- Kubernetes
- Terraform
- AWS
- Argo CD
- Prometheus and Grafana
- Nginx
- MySQL
- Redis
- Kafka or RabbitMQ
- Python, Bash, and Go

## Level 2: Platform engineering

Add:

- Backstage
- Kyverno or OPA
- Kubernetes custom resources and an operator
- Centralized logging
- SLOs and alerts
- Secrets management
- Backup and recovery
- Security and architecture documentation

## Level 3: Advanced infrastructure

Add:

- Slurm
- Lustre
- Windows Server
- Hypervisors
- A second cloud
- Kafka and RabbitMQ together
- Oracle or a NoSQL database
- Rust component
- Multi-cluster deployment

Do not start Level 3 until Level 1 is working end to end.

---

# 4. Twenty-four-week roadmap

## Phase 1 — Foundations: weeks 1–3

### Learn

- Linux processes, services, permissions, storage, networking, and systemd
- TCP/IP, DNS, routing, NAT, TLS, HTTP, and load balancing
- Git branching, pull requests, tags, and release workflows
- Bash and Python fundamentals

### Build

Create a local lab with:

- Two or three Linux virtual machines
- One Windows Server VM
- A private virtual network
- Internal DNS
- SSH key authentication
- Nginx as a reverse proxy

Automate initial machine setup using Bash and Python.

### Deliverables

- Network diagram
- VM build instructions
- Linux troubleshooting notes
- Bash bootstrap script
- Python inventory and health-check tool

---

## Phase 2 — Infrastructure as Code: weeks 4–6

### Learn

- Terraform state and providers
- Variables, outputs, modules, and data sources
- Remote state and state locking
- Terraform plan and apply lifecycle
- Ansible inventories, roles, templates, handlers, and variables

### Build

Create Terraform modules for:

- VPC
- Public and private subnets
- Routing
- Security groups
- Compute instances
- IAM roles
- Object storage
- Kubernetes cluster

Use Ansible to configure:

- Linux users
- Packages
- Nginx
- Docker
- Monitoring agents
- Slurm nodes later

### Deliverables

```text
infra/
├── modules/
│   ├── network/
│   ├── compute/
│   ├── kubernetes/
│   └── database/
├── environments/
│   ├── dev/
│   └── staging/
└── ansible/
    ├── inventories/
    ├── roles/
    └── playbooks/
```

Success criterion: a new development environment can be recreated without manually configuring resources.

---

## Phase 3 — Containers and Kubernetes: weeks 7–9

### Learn

- Docker images, layers, networks, volumes, and registries
- Pods, Deployments, Services, ConfigMaps, and Secrets
- Ingress
- StatefulSets and persistent volumes
- Resource requests and limits
- Health probes
- RBAC
- Kubernetes scheduling

### Build

Containerize:

- Go orders API
- Python worker
- Rust event processor
- Nginx frontend

Deploy them to a local Kubernetes cluster first.

Add:

- Readiness and liveness probes
- Horizontal scaling
- Persistent storage
- Namespace isolation
- Network policies
- Ingress through Nginx

### Failure exercises

- Delete a pod and observe recovery.
- Break a readiness probe.
- Exhaust memory deliberately.
- Remove a ConfigMap.
- Block traffic using a NetworkPolicy.
- Drain a Kubernetes node.

Document what happens and how to diagnose it.

---

## Phase 4 — GitOps with Argo CD: weeks 10–11

### Learn

- Declarative deployment
- GitOps reconciliation
- Application health and synchronization
- Environment promotion
- Helm and Kustomize
- Rollback and drift detection

### Build

Use separate directories for environments:

```text
platform/
├── base/
│   ├── orders-api/
│   ├── worker/
│   └── event-processor/
└── overlays/
    ├── dev/
    ├── staging/
    └── production/
```

Configure Argo CD so that:

1. A code change builds an image.
2. CI updates the image version in Git.
3. Argo CD notices the Git change.
4. Argo CD deploys it.
5. Manual changes in Kubernetes are detected and corrected.

Success criterion: nobody needs to run `kubectl apply` during a normal release.

---

## Phase 5 — Observability: weeks 12–14

### Learn

- Metrics, logs, traces, and events
- Prometheus metric types
- Grafana dashboards
- Alert rules
- RED method: rate, errors, duration
- USE method: utilization, saturation, errors
- SLIs, SLOs, and error budgets

### Build

Instrument the applications with:

- Request count
- Request duration
- Error count
- Queue depth
- Kafka consumer lag
- Database connection usage
- Cache hit ratio
- Job-processing duration

Create Grafana dashboards for:

- Kubernetes cluster health
- Application performance
- Database health
- Messaging systems
- Infrastructure capacity

Add alerts for:

- API error rate
- High latency
- Unavailable replicas
- Disk exhaustion
- Kafka consumer lag
- RabbitMQ queue backlog
- Failed Slurm jobs

For logging, choose one stack initially:

- Loki and Grafana for a simpler Kubernetes-native setup, or
- Elasticsearch/OpenSearch with Logstash or Fluent Bit for a dedicated search-oriented logging system.

Do not implement Datadog, New Relic, Splunk, ELK, and Loki simultaneously.

---

## Phase 6 — Data and messaging: weeks 15–17

### Relational database

Use MySQL first. Model:

- Users
- Orders
- Order items
- Job status
- Audit events

Implement:

- Schema migrations
- Indexes
- Transactions
- Connection pooling
- Backups
- Restore testing
- Readiness checks

Oracle can be a later comparison exercise rather than part of the initial critical path.

### Cache

Use Redis for:

- API response caching
- Distributed locking
- Rate limiting
- Session storage
- Idempotency keys

Use ElastiCache when moving the AWS environment to managed infrastructure.

### Messaging

Use RabbitMQ for work queues:

```text
orders-api → order-created queue → Python worker
```

Use Kafka for durable event streams:

```text
orders-api → orders topic → Rust event processor
```

This gives you a useful architectural comparison:

| RabbitMQ | Kafka |
|---|---|
| Task distribution | Event streaming |
| Work queues | Replayable event log |
| Routing and acknowledgements | Partitions and consumer groups |
| Worker-oriented processing | Event-oriented processing |

### Important taxonomy cleanup

MyBatis is not a database; it is a persistence and SQL-mapping framework. 

Redisson is a Java client and abstraction layer for Redis or Valkey, rather than the cache server itself. 

“Druid” needs clarification:

- **Apache Druid** is an analytics database designed for real-time OLAP workloads. 
- **Alibaba Druid** is database middleware that includes JDBC connection pooling, SQL analysis, monitoring, and related features. 

Because you grouped it with MyBatis, you may have meant Alibaba Druid.

---

## Phase 7 — Policy and Kubernetes extensibility: weeks 18–19

### Policy as code

Choose Kyverno first because its policies are expressed as Kubernetes resources. Add policies that:

- Reject containers running as root
- Require CPU and memory requests
- Require approved container registries
- Require standard labels
- Reject privileged containers
- Require health probes
- Prevent use of the `latest` image tag

Later, reproduce one or two policies in OPA/Rego to compare approaches.

### Kubernetes CRD and operator

Create a custom resource:

```yaml
apiVersion: platform.atlas.io/v1alpha1
kind: Application
metadata:
  name: orders-api
spec:
  image: registry.example.com/orders-api:v1.2.0
  replicas: 3
  database:
    enabled: true
  cache:
    enabled: true
  ingress:
    host: orders.example.com
```

Write a small Go controller that converts this resource into:

- Deployment
- Service
- ConfigMap
- Ingress
- Monitoring configuration

This demonstrates why CRDs, controllers, and operators are different from Helm:

- Helm renders resources when invoked.
- Your controller continuously watches the custom resource.
- The controller reconciles the real state with the desired state.
- The custom resource provides a domain-specific platform API.

---

## Phase 8 — Self-service platform: weeks 20–21

### Backstage

Create templates for:

- New REST API
- New background worker
- New Kafka consumer
- New scheduled job
- New Slurm batch application

A template should:

1. Generate source code.
2. Generate a Dockerfile.
3. Generate Kubernetes manifests.
4. Create CI configuration.
5. Register the service in Backstage.
6. Create an Argo CD application.
7. Add monitoring and ownership metadata.

Success criterion: a developer can create a deployable service without manually copying infrastructure files.

---

## Phase 9 — HPC and storage: weeks 22–23

### Slurm

Build a small Slurm cluster:

- One controller node
- Two compute nodes
- Shared storage
- Accounting or job history
- Example CPU workload

Create a service that submits jobs:

```text
API request
    ↓
Job submission service
    ↓
Slurm queue
    ↓
Compute node
    ↓
Result written to shared storage
    ↓
Status event published to Kafka
```

### Fast storage

Use Lustre as the hands-on storage component where feasible.

Treat Weka as an architecture and integration study unless you already have access to its software, licensing, and suitable infrastructure. Your design document can explain where it would replace or complement the shared-storage layer.

### Demonstrations

- Submit a job.
- Cancel a job.
- Apply job priorities.
- Simulate a compute-node failure.
- Monitor queue wait time.
- Measure storage throughput.
- Publish job-completion events.

---

## Phase 10 — Final architecture review: week 24

Run a production-readiness exercise.

### Test scenarios

- Kubernetes node failure
- Database unavailable
- Redis unavailable
- Kafka consumer stopped
- RabbitMQ queue overload
- Invalid production deployment
- Certificate expiry warning
- Slurm compute-node failure
- Disk-space exhaustion
- Accidental configuration drift

### Final documentation

Produce:

- System context diagram
- Container/component diagram
- Network diagram
- Deployment diagram
- Data-flow diagram
- Threat model
- Disaster-recovery plan
- SLO document
- Capacity plan
- Cost model
- Operations runbook
- Architecture decision records
- Security controls
- Known limitations

This is where the project becomes a Solutions Architect and System Design portfolio, rather than only a collection of configuration files.

---

# 5. How to use each programming language

## Bash

Use for:

- Local lab bootstrap
- CI scripts
- System diagnostics
- Backup wrappers
- Container entrypoints
- Slurm job scripts

Avoid building large applications in Bash.

## Python

Use for:

- Automation CLI
- RabbitMQ worker
- Infrastructure validation
- Backup verification
- Operational scripts
- Report generation
- Slurm job-submission service

## Go

Use for:

- Orders API
- Kubernetes controller/operator
- Prometheus exporter
- Concurrent health-check service

Go should be your main cloud-native application language in this project.

## Rust

Use for one performance-sensitive component:

- Kafka consumer
- Log-processing service
- Load generator
- Storage benchmark tool
- High-performance agent

Do not put Rust on the project’s critical path until the basic system works.

---

# 6. Recommended repository structure

A monorepo will be easier initially:

```text
atlas-platform/
├── README.md
├── docs/
│   ├── architecture/
│   ├── adr/
│   ├── runbooks/
│   ├── security/
│   └── diagrams/
├── infrastructure/
│   ├── terraform/
│   ├── ansible/
│   └── packer/
├── platform/
│   ├── argocd/
│   ├── backstage/
│   ├── policies/
│   ├── monitoring/
│   └── logging/
├── kubernetes/
│   ├── base/
│   └── environments/
├── applications/
│   ├── frontend/
│   ├── orders-api/
│   ├── worker/
│   └── event-processor/
├── operator/
├── hpc/
│   ├── slurm/
│   ├── jobs/
│   └── storage/
├── scripts/
├── tests/
└── .github/
    └── workflows/
```

Split repositories later only when the monorepo becomes inconvenient.

---

# 7. What to deprioritize

Your list is too large to learn every tool at equal depth. Use this priority:

### Deep knowledge

- Linux
- Networking
- Python or Go
- Terraform
- AWS
- Docker
- Kubernetes
- Argo CD
- Prometheus and Grafana
- System design

### Working knowledge

- Ansible
- Nginx
- Redis
- MySQL
- Kafka
- RabbitMQ
- Kyverno or OPA
- Backstage
- Slurm

### Exposure or optional modules

- GCP
- Azure
- Oracle
- Netty
- MyBatis
- Alibaba Druid
- Redisson
- Weka
- Chef
- Salt
- Splunk
- Datadog
- New Relic

Remove AWS OpsWorks from the implementation plan. AWS documentation states that OpsWorks Stacks reached end of life on **May 26, 2024**, and was disabled for new and existing customers. 

You can mention OpsWorks in an architecture-history or migration exercise, but it should not be a technology you build a new portfolio project around.

---

# 8. Definition of done

The final project should demonstrate this complete flow:

1. A developer opens Backstage.
2. They generate a new service.
3. Source code and deployment configuration are committed.
4. CI tests and builds the container.
5. Argo CD deploys the application.
6. Kyverno or OPA validates the deployment.
7. Nginx exposes the application.
8. The application uses MySQL and Redis.
9. It publishes work to RabbitMQ and events to Kafka.
10. Prometheus collects metrics.
11. Grafana shows service health.
12. Alerts fire during a simulated failure.
13. A batch request can be sent to Slurm.
14. Terraform can reproduce the infrastructure.
15. Runbooks explain how to diagnose and recover from failures.

That single demonstration covers most of your learning list in a credible, interview-friendly way.

## Start with this first milestone

For the first two weeks, build only:

```text
Go API
  → MySQL
  → Redis
  → RabbitMQ
  → Python worker
```

Run it with Docker Compose, put Nginx in front of it, add basic Prometheus metrics, and document the request flow. Once that works, migrate it to Kubernetes and continue through the roadmap.
