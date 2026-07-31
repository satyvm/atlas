# Phase 7 — Policy & Kubernetes Extensibility (Weeks 18–19)

> **AI Agent Task Brief** — Enforce security policies with Kyverno and build a custom Kubernetes operator with CRD using Go and controller-runtime.

---

## Context

Phases 1–6 delivered a fully functional, observable data platform on GKE. Phase 7 adds governance (policy-as-code with Kyverno) and platform abstraction (custom Application CRD with a Go operator that reconciles high-level specs into Kubernetes resources).

## Prerequisites

- Phase 6 complete: all services running with full data layer
- GKE cluster with Calico network policies enabled
- `kubebuilder` available (add to `.mise.toml`: `kubebuilder = "4.3"`)
- Go 1.23 with `controller-runtime` knowledge

---

## Deliverables

### 1. Kyverno Policy Engine

#### [NEW] `platform/policies/kyverno/`

Install Kyverno via Helm (`kyverno/kyverno`) into `kyverno` namespace:
- HA mode: 3 replicas
- Background scanning: enabled (audit existing resources)
- Metrics: Prometheus ServiceMonitor

#### [NEW] `platform/policies/kyverno/cluster-policies/`

**Policy 1: Disallow running as root**
```yaml
apiVersion: kyverno.io/v1
kind: ClusterPolicy
metadata:
  name: disallow-root-user
  annotations:
    policies.kyverno.io/title: Disallow Root User
    policies.kyverno.io/category: Pod Security
    policies.kyverno.io/severity: high
spec:
  validationFailureAction: Enforce
  background: true
  rules:
    - name: check-runAsNonRoot
      match:
        any:
          - resources:
              kinds: [Pod]
              namespaces: [atlas]
      validate:
        message: "Running as root is not allowed. Set securityContext.runAsNonRoot to true."
        pattern:
          spec:
            containers:
              - securityContext:
                  runAsNonRoot: true
```

**Policy 2: Require resource limits**
```yaml
# Enforce that all containers in atlas namespace have CPU and memory requests and limits
spec:
  rules:
    - name: check-resources
      validate:
        message: "CPU and memory requests/limits are required."
        pattern:
          spec:
            containers:
              - resources:
                  requests:
                    cpu: "?*"
                    memory: "?*"
                  limits:
                    cpu: "?*"
                    memory: "?*"
```

**Policy 3: Require approved container registries**
```yaml
# Only allow images from Artifact Registry and approved GCR paths
spec:
  rules:
    - name: check-image-registry
      validate:
        message: "Images must come from approved registries."
        pattern:
          spec:
            containers:
              - image: "us-central1-docker.pkg.dev/*/atlas/* | gcr.io/distroless/*"
```

**Policy 4: Require standard labels**
```yaml
# Enforce app.kubernetes.io/name, app.kubernetes.io/part-of, app.kubernetes.io/managed-by
```

**Policy 5: Disallow privileged containers**
```yaml
# Enforce securityContext.privileged != true, allowPrivilegeEscalation != true
```

**Policy 6: Require health probes**
```yaml
# Enforce readinessProbe and livenessProbe on all containers in atlas namespace
```

**Policy 7: Disallow latest image tag**
```yaml
# Reject any image reference ending in :latest or with no tag
```

**Policy 8: Mutating — inject standard labels**
```yaml
apiVersion: kyverno.io/v1
kind: ClusterPolicy
metadata:
  name: add-default-labels
spec:
  rules:
    - name: add-team-label
      match:
        any:
          - resources:
              kinds: [Deployment, StatefulSet]
              namespaces: [atlas]
      mutate:
        patchStrategicMerge:
          metadata:
            labels:
              platform.atlas.io/managed: "true"
              platform.atlas.io/team: "platform"
```

### 2. OPA/Rego Comparison (Documentation)

#### [NEW] `platform/policies/opa/`

Reproduce Policy 1 (disallow root) and Policy 3 (approved registries) in OPA/Rego for comparison:

```rego
# disallow_root.rego
package kubernetes.admission

deny[msg] {
  input.request.kind.kind == "Pod"
  container := input.request.object.spec.containers[_]
  not container.securityContext.runAsNonRoot
  msg := sprintf("Container %v must set runAsNonRoot to true", [container.name])
}
```

#### [NEW] `docs/adr/005-kyverno-over-opa.md`

Document the comparison:
| Aspect | Kyverno | OPA/Gatekeeper |
|---|---|---|
| Policy language | YAML (Kubernetes-native) | Rego (custom DSL) |
| Learning curve | Low | High |
| Mutation support | Yes (built-in) | Limited |
| Generation | Yes (can generate resources) | No |
| Audit | Background scan | Audit constraint |
| Best for | Platform teams familiar with K8s | Teams needing complex logic |

### 3. Atlas Operator — Custom Resource Definition

#### [NEW] `operator/`

Bootstrap with kubebuilder:
```bash
cd operator
kubebuilder init --domain atlas.io --repo github.com/YOURUSERNAME/atlas/operator
kubebuilder create api --group platform --version v1alpha1 --kind Application --resource --controller
```

#### [NEW] `operator/api/v1alpha1/application_types.go`

```go
type ApplicationSpec struct {
    // Image is the container image including registry and tag
    Image string `json:"image"`

    // Replicas is the desired number of pod replicas
    // +kubebuilder:default=1
    // +kubebuilder:validation:Minimum=1
    // +kubebuilder:validation:Maximum=20
    Replicas int32 `json:"replicas,omitempty"`

    // Port is the container port to expose
    // +kubebuilder:default=8080
    Port int32 `json:"port,omitempty"`

    // Database enables Cloud SQL proxy sidecar
    Database DatabaseSpec `json:"database,omitempty"`

    // Cache enables Redis connection configuration
    Cache CacheSpec `json:"cache,omitempty"`

    // Queue enables RabbitMQ connection configuration
    Queue QueueSpec `json:"queue,omitempty"`

    // Ingress configures external access
    Ingress *IngressSpec `json:"ingress,omitempty"`

    // Resources defines CPU/memory requests and limits
    Resources corev1.ResourceRequirements `json:"resources,omitempty"`

    // Monitoring configures Prometheus scraping
    Monitoring MonitoringSpec `json:"monitoring,omitempty"`
}

type DatabaseSpec struct {
    Enabled      bool   `json:"enabled,omitempty"`
    InstanceName string `json:"instanceName,omitempty"`
}

type CacheSpec struct {
    Enabled bool `json:"enabled,omitempty"`
}

type QueueSpec struct {
    Enabled   bool   `json:"enabled,omitempty"`
    QueueName string `json:"queueName,omitempty"`
}

type IngressSpec struct {
    Host string `json:"host"`
    TLS  bool   `json:"tls,omitempty"`
}

type MonitoringSpec struct {
    // +kubebuilder:default=true
    Enabled bool   `json:"enabled,omitempty"`
    Path    string `json:"path,omitempty"`
    Port    int32  `json:"port,omitempty"`
}

type ApplicationStatus struct {
    // Ready indicates all managed resources are healthy
    Ready bool `json:"ready"`

    // Conditions track the state of each managed resource
    Conditions []metav1.Condition `json:"conditions,omitempty"`

    // ManagedResources lists all resources created by this Application
    ManagedResources []string `json:"managedResources,omitempty"`

    // ObservedGeneration is the last generation reconciled
    ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}
```

#### [NEW] `operator/internal/controller/application_controller.go`

Reconciliation loop:

```go
func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    log := log.FromContext(ctx)

    // 1. Fetch the Application CR
    var app platformv1alpha1.Application
    if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
        return ctrl.Result{}, client.IgnoreNotFound(err)
    }

    // 2. Reconcile Deployment
    deployment := r.buildDeployment(&app)
    if err := r.createOrUpdate(ctx, &app, deployment); err != nil {
        return ctrl.Result{}, err
    }

    // 3. Reconcile Service
    service := r.buildService(&app)
    if err := r.createOrUpdate(ctx, &app, service); err != nil {
        return ctrl.Result{}, err
    }

    // 4. Reconcile ConfigMap (connection strings, feature flags)
    configMap := r.buildConfigMap(&app)
    if err := r.createOrUpdate(ctx, &app, configMap); err != nil {
        return ctrl.Result{}, err
    }

    // 5. Reconcile Ingress (if spec.ingress is set)
    if app.Spec.Ingress != nil {
        ingress := r.buildIngress(&app)
        if err := r.createOrUpdate(ctx, &app, ingress); err != nil {
            return ctrl.Result{}, err
        }
    }

    // 6. Reconcile ServiceMonitor (if monitoring enabled)
    if app.Spec.Monitoring.Enabled {
        sm := r.buildServiceMonitor(&app)
        if err := r.createOrUpdate(ctx, &app, sm); err != nil {
            return ctrl.Result{}, err
        }
    }

    // 7. Reconcile HPA
    hpa := r.buildHPA(&app)
    if err := r.createOrUpdate(ctx, &app, hpa); err != nil {
        return ctrl.Result{}, err
    }

    // 8. Update status
    app.Status.Ready = r.checkAllReady(ctx, &app)
    app.Status.ObservedGeneration = app.Generation
    if err := r.Status().Update(ctx, &app); err != nil {
        return ctrl.Result{}, err
    }

    return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}
```

Key patterns:
- **Owner references** on all created resources (garbage collection on CR deletion)
- **createOrUpdate** using `controllerutil.CreateOrUpdate` for idempotent reconciliation
- **Finalizers** for cleanup of external resources (e.g., DNS entries)
- **Status conditions** following Kubernetes convention (type, status, reason, message, lastTransitionTime)
- **Metrics**: reconciliation duration, reconciliation errors, managed resource count

#### Example Application CR

```yaml
apiVersion: platform.atlas.io/v1alpha1
kind: Application
metadata:
  name: orders-api
  namespace: atlas
spec:
  image: us-central1-docker.pkg.dev/PROJECT/atlas/orders-api:abc1234
  replicas: 3
  port: 8080
  database:
    enabled: true
    instanceName: "PROJECT:us-central1:atlas-mysql"
  cache:
    enabled: true
  queue:
    enabled: true
    queueName: "order-created"
  ingress:
    host: orders.atlas.yourdomain.com
    tls: true
  resources:
    requests:
      cpu: 100m
      memory: 128Mi
    limits:
      cpu: 500m
      memory: 256Mi
  monitoring:
    enabled: true
    path: /metrics
    port: 8080
```

Applying this single resource should create: Deployment, Service, ConfigMap, Ingress, HPA, ServiceMonitor — all with correct labels, security contexts, and owner references.

### 4. Operator Dockerfile & Deployment

#### [NEW] `operator/Dockerfile`
Multi-stage build using distroless base (same pattern as orders-api).

#### [NEW] `operator/config/`
Kubebuilder-generated manifests:
- CRD definition
- RBAC (ClusterRole, ClusterRoleBinding)
- Deployment for the operator
- Leader election ConfigMap

### 5. Operator Tests

#### [NEW] `operator/internal/controller/application_controller_test.go`
- Use envtest (controller-runtime test framework) with real API server
- Test: creating Application CR produces correct Deployment spec
- Test: updating Application image triggers Deployment rollout
- Test: deleting Application CR cleans up all owned resources
- Test: status reflects actual Deployment readiness

---

## Success Criteria

1. Kyverno installed, all 8 policies active (`kubectl get cpol`)
2. Deploying a pod without resource limits is **rejected** by Kyverno
3. Deploying a pod with `:latest` tag is **rejected**
4. Mutating policy automatically adds standard labels to new Deployments
5. OPA comparison document published with code examples
6. `kubectl apply -f` an Application CR → Deployment, Service, ConfigMap, Ingress, HPA, ServiceMonitor all created
7. Changing `spec.replicas` on the CR → Deployment replicas updated within 30s
8. Deleting the Application CR → all owned resources garbage collected
9. Operator metrics visible in Prometheus
10. `make test` in `operator/` passes with envtest

## Anti-Patterns to Avoid

- ❌ Kyverno `validationFailureAction: Audit` on critical policies — use `Enforce` for security-critical rules
- ❌ Operator without owner references — orphaned resources on CR deletion
- ❌ Operator without status updates — users can't tell if reconciliation succeeded
- ❌ Reconcile loop without `RequeueAfter` — miss external state changes
- ❌ Hardcoded namespace in operator — use the CR's namespace
- ❌ Missing RBAC — operator should have minimal required permissions
- ❌ No leader election — multiple operator replicas cause conflicts
