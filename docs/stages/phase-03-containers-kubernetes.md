# Phase 3 — Containers & Kubernetes (Weeks 7–9)

> **AI Agent Task Brief** — Deploy all Atlas services to GKE with production-grade Kubernetes manifests.

---

## Context

Phase 1 built Go `orders-api`, Python `worker`, and Nginx `frontend` running in Docker Compose. Phase 2 provisioned GKE, Cloud SQL, Memorystore, and Artifact Registry via Terraform. Phase 3 migrates all workloads to Kubernetes on GKE with proper resource management, security contexts, probes, autoscaling, and network policies.

## Prerequisites

- Phase 1 & 2 complete
- GKE cluster running, `kubectl` authenticated
- Artifact Registry accessible, images pushed via `make push`
- Cloud SQL and Memorystore provisioned with private IPs
- Secrets stored in GCP Secret Manager

---

## Deliverables

### 1. Namespace & RBAC

#### [NEW] `kubernetes/base/namespace.yaml`
```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: atlas
  labels:
    app.kubernetes.io/part-of: atlas
    pod-security.kubernetes.io/enforce: restricted
    pod-security.kubernetes.io/warn: restricted
```

#### [NEW] `kubernetes/base/service-accounts/`
Dedicated ServiceAccounts per workload with Workload Identity annotation:
- `orders-api-sa` → bound to GCP SA with Cloud SQL Client, Secret Manager Accessor
- `worker-sa` → bound to GCP SA with Cloud SQL Client, Secret Manager Accessor
- `frontend-sa` → no GCP bindings needed

### 2. Orders API Kubernetes Manifests

#### [NEW] `kubernetes/base/orders-api/deployment.yaml`

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: orders-api
  namespace: atlas
  labels:
    app.kubernetes.io/name: orders-api
    app.kubernetes.io/component: api
    app.kubernetes.io/part-of: atlas
    app.kubernetes.io/managed-by: kustomize
spec:
  replicas: 2
  revisionHistoryLimit: 5
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxUnavailable: 0
      maxSurge: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: orders-api
  template:
    metadata:
      labels:
        app.kubernetes.io/name: orders-api
      annotations:
        prometheus.io/scrape: "true"
        prometheus.io/port: "8080"
        prometheus.io/path: "/metrics"
    spec:
      serviceAccountName: orders-api-sa
      terminationGracePeriodSeconds: 45
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: orders-api
          image: orders-api  # Replaced by Kustomize overlay
          ports:
            - containerPort: 8080
              name: http
              protocol: TCP
          env:
            - name: PORT
              value: "8080"
            # Secrets injected via External Secrets Operator (Phase 5+)
            # or mounted from Secret Manager sidecar
          resources:
            requests:
              cpu: 100m
              memory: 128Mi
            limits:
              cpu: 500m
              memory: 256Mi
          startupProbe:
            httpGet:
              path: /healthz
              port: http
            initialDelaySeconds: 5
            periodSeconds: 5
            failureThreshold: 12  # 60s max startup
          readinessProbe:
            httpGet:
              path: /readyz
              port: http
            periodSeconds: 10
            failureThreshold: 3
            successThreshold: 1
          livenessProbe:
            httpGet:
              path: /healthz
              port: http
            periodSeconds: 15
            failureThreshold: 3
          securityContext:
            runAsNonRoot: true
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities:
              drop: [ALL]
        - name: cloud-sql-proxy
          image: gcr.io/cloud-sql-connectors/cloud-sql-proxy:2.14.1
          args:
            - "--structured-logs"
            - "--auto-iam-authn"
            - "PROJECT_ID:REGION:INSTANCE_NAME"  # Patched by overlay
          securityContext:
            runAsNonRoot: true
            allowPrivilegeEscalation: false
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              cpu: 100m
              memory: 128Mi
      topologySpreadConstraints:
        - maxSkew: 1
          topologyKey: kubernetes.io/hostname
          whenUnsatisfiable: DoNotSchedule
          labelSelector:
            matchLabels:
              app.kubernetes.io/name: orders-api
```

#### [NEW] `kubernetes/base/orders-api/service.yaml`
ClusterIP service exposing port 80 → target 8080.

#### [NEW] `kubernetes/base/orders-api/hpa.yaml`
```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: orders-api
  namespace: atlas
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: orders-api
  minReplicas: 2
  maxReplicas: 10
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: 70
  behavior:
    scaleDown:
      stabilizationWindowSeconds: 300
      policies:
        - type: Pods
          value: 1
          periodSeconds: 60
    scaleUp:
      stabilizationWindowSeconds: 30
      policies:
        - type: Pods
          value: 2
          periodSeconds: 60
```

#### [NEW] `kubernetes/base/orders-api/pdb.yaml`
```yaml
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: orders-api
  namespace: atlas
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: orders-api
```

### 3. Worker, Frontend, RabbitMQ Manifests

Follow the same patterns as orders-api for:
- **Worker**: Deployment (no Service needed unless metrics are scraped), HPA based on queue depth if custom metrics available, otherwise CPU.
- **Frontend**: Deployment + Service (type ClusterIP), no HPA needed (static content).
- **RabbitMQ**: StatefulSet with PersistentVolumeClaim (10Gi SSD), headless Service for clustering, ConfigMap for `rabbitmq.conf` with durable queues and DLQ configuration.

### 4. Ingress

#### [NEW] `kubernetes/base/ingress/ingress.yaml`

GKE Ingress with managed TLS certificate:
```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: atlas-ingress
  namespace: atlas
  annotations:
    kubernetes.io/ingress.class: "gce"
    networking.gke.io/managed-certificates: "atlas-cert"
    kubernetes.io/ingress.global-static-ip-name: "atlas-ip"
    networking.gke.io/v1beta1.FrontendConfig: "atlas-frontend-config"
spec:
  rules:
    - host: "atlas.yourdomain.com"  # Patched by overlay
      http:
        paths:
          - path: /api/*
            pathType: ImplementationSpecific
            backend:
              service:
                name: orders-api
                port:
                  number: 80
          - path: /*
            pathType: ImplementationSpecific
            backend:
              service:
                name: frontend
                port:
                  number: 80
```

#### [NEW] `kubernetes/base/ingress/managed-certificate.yaml`
GKE ManagedCertificate for automatic Let's Encrypt TLS.

#### [NEW] `kubernetes/base/ingress/frontend-config.yaml`
HTTPS redirect, Cloud Armor security policy attachment.

### 5. Network Policies

#### [NEW] `kubernetes/base/network-policies/default-deny.yaml`
```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: default-deny-all
  namespace: atlas
spec:
  podSelector: {}
  policyTypes:
    - Ingress
    - Egress
```

#### [NEW] `kubernetes/base/network-policies/allow-orders-api.yaml`
Allow:
- Ingress from GKE Ingress controller → orders-api on port 8080
- Egress to Cloud SQL proxy (localhost:5432), Redis (Memorystore IP:6379), RabbitMQ (5672), DNS (kube-dns:53)

#### [NEW] `kubernetes/base/network-policies/allow-worker.yaml`
Allow:
- Egress to Cloud SQL, Redis, RabbitMQ, DNS
- No ingress (worker does not receive traffic, only consumes from queue)

### 6. Kustomize Structure

#### [NEW] `kubernetes/base/kustomization.yaml`
```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: atlas
commonLabels:
  app.kubernetes.io/part-of: atlas
resources:
  - namespace.yaml
  - service-accounts/
  - orders-api/deployment.yaml
  - orders-api/service.yaml
  - orders-api/hpa.yaml
  - orders-api/pdb.yaml
  - worker/deployment.yaml
  - frontend/deployment.yaml
  - frontend/service.yaml
  - rabbitmq/statefulset.yaml
  - rabbitmq/service.yaml
  - ingress/ingress.yaml
  - ingress/managed-certificate.yaml
  - ingress/frontend-config.yaml
  - network-policies/
```

#### [NEW] `kubernetes/overlays/gcp-dev/kustomization.yaml`
```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../../base
images:
  - name: orders-api
    newName: us-central1-docker.pkg.dev/PROJECT/atlas/orders-api
    newTag: latest  # Replaced by CI
  - name: worker
    newName: us-central1-docker.pkg.dev/PROJECT/atlas/worker
    newTag: latest
  - name: frontend
    newName: us-central1-docker.pkg.dev/PROJECT/atlas/frontend
    newTag: latest
patches:
  - path: patches/cloud-sql-instance.yaml
  - path: patches/ingress-domain.yaml
```

### 7. Failure Exercises

Create a runbook at `docs/runbooks/kubernetes-failure-exercises.md` documenting:

| Exercise | Command | Expected Behavior | Diagnosis Steps |
|---|---|---|---|
| Pod deletion | `kubectl delete pod orders-api-xxx -n atlas` | ReplicaSet recreates pod. Brief 503 until readiness probe passes. | `kubectl get events -n atlas`, check HPA. |
| Broken readiness | Patch env to wrong DB host | Pod marked NotReady, removed from Service endpoints. Traffic stops. | `kubectl describe pod`, check readiness probe logs. |
| Memory exhaustion | Set `limits.memory=16Mi` | OOMKilled, CrashLoopBackOff. | `kubectl describe pod` → `Last State: OOMKilled`. |
| ConfigMap removal | Delete orders-api ConfigMap | Pod restart fails if mounted as volume. | `kubectl get events`, check pod spec. |
| NetworkPolicy block | Apply deny-all with no allow rules | All traffic blocked. 503 from ingress. | `kubectl get networkpolicy`, test with `kubectl exec` curl. |
| Node drain | `kubectl drain <node> --ignore-daemonsets` | Pods rescheduled to other nodes. PDB prevents all-at-once eviction. | `kubectl get pods -o wide`, check PDB status. |

---

## Success Criteria

1. `kustomize build kubernetes/overlays/gcp-dev | kubectl apply -f -` deploys all resources
2. All pods in `atlas` namespace are `Running` and `Ready`
3. `kubectl get hpa -n atlas` shows orders-api autoscaler active
4. Ingress has external IP, HTTPS with valid certificate works
5. `curl https://atlas.yourdomain.com/api/v1/orders` returns data
6. NetworkPolicies block unauthorized traffic (verified with test pod)
7. All 6 failure exercises documented with observations
8. `kubectl get pdb -n atlas` shows orders-api PDB enforced
9. Cloud SQL Proxy sidecar connects without service account keys

## Anti-Patterns to Avoid

- ❌ Missing resource limits — causes noisy-neighbor and OOMKill surprises
- ❌ Using default ServiceAccount — violates least-privilege
- ❌ `imagePullPolicy: Always` without digest pinning — non-deterministic deploys
- ❌ Single replica with no PDB — zero availability during upgrades
- ❌ Missing `topologySpreadConstraints` — all replicas on same node
- ❌ `type: LoadBalancer` per service — use Ingress for cost and management
- ❌ Storing DB credentials in ConfigMap — use Secret + External Secrets Operator
- ❌ No startup probe — liveness kills slow-starting containers
