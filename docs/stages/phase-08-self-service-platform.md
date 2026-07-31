# Phase 8 — Self-Service Platform with Backstage (Weeks 20–21)

> **AI Agent Task Brief** — Build a Backstage developer portal with software templates that generate deployable services end-to-end.

---

## Context

Phases 1–7 delivered a policy-governed, operator-managed platform on GKE. Phase 8 wraps it in a self-service developer portal using Backstage, so developers can create new services without manually writing infrastructure config.

## Prerequisites

- Phase 7 complete: Kyverno policies enforcing, Atlas operator reconciling Application CRs
- Node.js 22 available via `mise`
- Argo CD managing all deployments
- Artifact Registry, GKE, Cloud SQL all operational

---

## Deliverables

### 1. Backstage Installation

#### [NEW] `platform/backstage/`

Create Backstage app:
```bash
cd platform
npx -y @backstage/create-app@latest --path backstage
```

Configure:
- **App config**: `platform/backstage/app-config.yaml` and `app-config.production.yaml`
- **Catalog**: load from local `catalog-info.yaml` files in each application directory
- **Auth**: GitHub OAuth for login (configure GitHub App)
- **Database**: PostgreSQL (can use Cloud SQL PostgreSQL or in-cluster)
- **Plugins**: catalog, scaffolder, techdocs, kubernetes

### 2. Software Catalog

#### [NEW] `applications/orders-api/catalog-info.yaml`
```yaml
apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: orders-api
  description: Order management REST API
  annotations:
    backstage.io/techdocs-ref: dir:.
    github.com/project-slug: YOURUSERNAME/atlas
    argocd/app-name: atlas-orders-api
    prometheus.io/rule: atlas:orders_api:availability:5m
  tags:
    - go
    - rest-api
    - grpc
  links:
    - url: https://atlas.yourdomain.com/api/v1/orders
      title: API Endpoint
    - url: https://grafana.yourdomain.com/d/orders-api
      title: Grafana Dashboard
spec:
  type: service
  lifecycle: production
  owner: platform-team
  system: atlas
  providesApis:
    - orders-api
  dependsOn:
    - resource:atlas-mysql
    - resource:atlas-redis
    - resource:atlas-rabbitmq
```

Create similar `catalog-info.yaml` for: `worker`, `event-processor`, `frontend`.

#### [NEW] `catalog/resources/`
```yaml
# MySQL resource
apiVersion: backstage.io/v1alpha1
kind: Resource
metadata:
  name: atlas-mysql
  description: Cloud SQL MySQL 8.0 instance
spec:
  type: database
  owner: platform-team
  system: atlas

# Redis, RabbitMQ, Kafka as Resource kinds
```

#### [NEW] `catalog/apis/orders-api.yaml`
```yaml
apiVersion: backstage.io/v1alpha1
kind: API
metadata:
  name: orders-api
  description: Orders REST API
spec:
  type: openapi
  lifecycle: production
  owner: platform-team
  system: atlas
  definition:
    $text: ../../docs/api/openapi.yaml
```

### 3. Software Templates

#### Template 1: New REST API Service

#### [NEW] `platform/backstage/templates/rest-api/template.yaml`

```yaml
apiVersion: scaffolder.backstage.io/v1beta3
kind: Template
metadata:
  name: atlas-rest-api
  title: Atlas REST API Service
  description: Create a new Go REST API with database, cache, queue, CI/CD, and monitoring
  tags:
    - go
    - rest-api
    - recommended
spec:
  owner: platform-team
  type: service

  parameters:
    - title: Service Information
      required: [name, description, owner]
      properties:
        name:
          title: Service Name
          type: string
          pattern: '^[a-z][a-z0-9-]*$'
          ui:autofocus: true
        description:
          title: Description
          type: string
        owner:
          title: Owner
          type: string
          ui:field: OwnerPicker

    - title: Infrastructure
      properties:
        database:
          title: Enable MySQL Database
          type: boolean
          default: true
        cache:
          title: Enable Redis Cache
          type: boolean
          default: true
        queue:
          title: Enable RabbitMQ Queue
          type: boolean
          default: false
        kafka:
          title: Enable Kafka Topic
          type: boolean
          default: false

    - title: Deployment
      properties:
        replicas:
          title: Initial Replicas
          type: integer
          default: 2
          minimum: 1
          maximum: 10
        ingressHost:
          title: Ingress Hostname
          type: string
          description: "e.g., myservice.atlas.yourdomain.com"

  steps:
    - id: fetch
      name: Generate Source Code
      action: fetch:template
      input:
        url: ./skeleton
        values:
          name: ${{ parameters.name }}
          description: ${{ parameters.description }}
          owner: ${{ parameters.owner }}
          database: ${{ parameters.database }}
          cache: ${{ parameters.cache }}
          queue: ${{ parameters.queue }}
          kafka: ${{ parameters.kafka }}
          replicas: ${{ parameters.replicas }}
          ingressHost: ${{ parameters.ingressHost }}

    - id: publish
      name: Create GitHub Repository
      action: publish:github
      input:
        repoUrl: github.com?owner=YOURUSERNAME&repo=${{ parameters.name }}
        description: ${{ parameters.description }}
        defaultBranch: main

    - id: register
      name: Register in Catalog
      action: catalog:register
      input:
        repoContentsUrl: ${{ steps.publish.output.repoContentsUrl }}
        catalogInfoPath: /catalog-info.yaml

    - id: argocd
      name: Create Argo CD Application
      action: argocd:create-application
      input:
        appName: atlas-${{ parameters.name }}
        project: atlas
        repoUrl: ${{ steps.publish.output.remoteUrl }}
        path: kubernetes/overlays/gcp-dev
        namespace: atlas
        destination:
          server: https://kubernetes.default.svc

  output:
    links:
      - title: Repository
        url: ${{ steps.publish.output.remoteUrl }}
      - title: Catalog Entry
        icon: catalog
        entityRef: ${{ steps.register.output.entityRef }}
```

#### [NEW] `platform/backstage/templates/rest-api/skeleton/`

Template skeleton containing:
```text
skeleton/
├── catalog-info.yaml
├── Dockerfile
├── .dockerignore
├── go.mod
├── cmd/server/main.go
├── internal/
│   ├── config/config.go
│   ├── handler/
│   │   ├── health.go
│   │   └── ${{ values.name }}.go
│   ├── model/
│   ├── repository/
│   ├── service/
│   ├── cache/           # if values.cache
│   ├── queue/           # if values.queue
│   └── telemetry/
├── kubernetes/
│   ├── base/
│   │   ├── deployment.yaml   # Uses Application CRD from Phase 7
│   │   ├── service.yaml
│   │   └── kustomization.yaml
│   └── overlays/
│       └── gcp-dev/
├── .github/
│   └── workflows/
│       └── ci.yml
└── README.md
```

All files use Nunjucks templating (`${{ values.name }}`, `{% if values.database %}`) to conditionally include sections.

#### Template 2: New Background Worker

#### [NEW] `platform/backstage/templates/worker/template.yaml`
Similar to REST API but generates a Python worker skeleton with:
- RabbitMQ consumer
- No HTTP endpoints (metrics-only port)
- pyproject.toml
- Dockerfile with non-root user

#### Template 3: New Kafka Consumer

#### [NEW] `platform/backstage/templates/kafka-consumer/template.yaml`
Generates a Rust Kafka consumer skeleton with:
- `rdkafka` consumer setup
- Health/metrics HTTP server (axum)
- Dockerfile with static binary

#### Template 4: New Scheduled Job

#### [NEW] `platform/backstage/templates/cronjob/template.yaml`
Generates:
- Python script with `click` CLI
- Kubernetes CronJob manifest
- Dockerfile

### 4. Backstage Kubernetes Plugin

Configure the Kubernetes plugin to show:
- Pod status for each catalog component
- Recent deployments
- HPA status
- Pod logs (via proxy)

### 5. Backstage Dockerfile & GKE Deployment

#### [NEW] `platform/backstage/Dockerfile`
Multi-stage build following Backstage production deployment guide.

#### [NEW] `kubernetes/base/backstage/`
Deployment, Service, Ingress for Backstage at `backstage.yourdomain.com`.

---

## Success Criteria

1. Backstage accessible at `https://backstage.yourdomain.com`
2. Software catalog shows all Atlas components (orders-api, worker, event-processor, frontend)
3. Component pages show GitHub info, Argo CD sync status, Kubernetes pod status
4. **End-to-end template test**: use "Atlas REST API Service" template to create a new service
   - GitHub repo created with correct source code
   - CI pipeline triggers, builds image, pushes to Artifact Registry
   - Argo CD Application created and syncs
   - New service is running on GKE
   - Service appears in Backstage catalog
5. All 4 templates (REST API, Worker, Kafka Consumer, CronJob) are functional
6. API documentation rendered via TechDocs

## Anti-Patterns to Avoid

- ❌ Template generates files that don't pass lint — test template output through CI
- ❌ Backstage running as root or with default SQLite in production — use PostgreSQL + non-root
- ❌ Hardcoded GitHub org/user in templates — use template parameters
- ❌ Templates without Argo CD integration — manually applying manifests defeats the purpose
- ❌ Missing catalog-info.yaml in generated repos — services become invisible
- ❌ No Kubernetes plugin — developers can't see pod status without kubectl
