# Phase 4 — GitOps with Argo CD (Weeks 10–11)

> **AI Agent Task Brief** — Implement continuous delivery via Argo CD with automated image promotion and drift detection.

---

## Context

Phases 1–3 delivered working containerized services deployed to GKE via `kubectl apply`. Phase 4 replaces manual deployments with GitOps: Argo CD watches the Git repository and automatically deploys changes. No human runs `kubectl apply` during normal releases.

## Prerequisites

- Phase 3 complete: all services running on GKE via Kustomize overlays
- GitHub Actions CI pipeline builds and pushes images to Artifact Registry
- Helm 3.16 available via `mise`

---

## Deliverables

### 1. Argo CD Installation

#### [NEW] `platform/argocd/install/`

Install Argo CD via Helm into dedicated `argocd` namespace:
- Chart: `argo/argo-cd` (version pinned in `Chart.yaml`)
- HA mode: enabled for production readiness (3 replicas of application-controller, repo-server, server)
- Redis HA: enabled
- Metrics: Prometheus ServiceMonitor enabled
- RBAC: admin role restricted, project-scoped access for atlas
- SSO: configure OIDC later (document the path)
- Ingress: expose Argo CD UI via GKE Ingress with TLS at `argocd.yourdomain.com`

#### [NEW] `platform/argocd/values.yaml`
Custom Helm values:
```yaml
server:
  ingress:
    enabled: true
    annotations:
      kubernetes.io/ingress.class: gce
    hosts:
      - argocd.yourdomain.com
    tls:
      - secretName: argocd-tls
        hosts:
          - argocd.yourdomain.com
  metrics:
    enabled: true
    serviceMonitor:
      enabled: true

controller:
  metrics:
    enabled: true
    serviceMonitor:
      enabled: true

repoServer:
  metrics:
    enabled: true
    serviceMonitor:
      enabled: true

configs:
  params:
    server.insecure: false
  repositories:
    atlas-repo:
      url: https://github.com/YOURUSERNAME/atlas.git
      type: git
```

### 2. Argo CD Application Definitions

#### [NEW] `platform/argocd/applications/atlas-app.yaml`

ApplicationSet for all Atlas services:
```yaml
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata:
  name: atlas-services
  namespace: argocd
spec:
  goTemplate: true
  generators:
    - list:
        elements:
          - name: orders-api
            path: kubernetes/overlays/gcp-dev
          - name: worker
            path: kubernetes/overlays/gcp-dev
          - name: frontend
            path: kubernetes/overlays/gcp-dev
  template:
    metadata:
      name: 'atlas-{{.name}}'
    spec:
      project: atlas
      source:
        repoURL: https://github.com/YOURUSERNAME/atlas.git
        targetRevision: main
        path: '{{.path}}'
      destination:
        server: https://kubernetes.default.svc
        namespace: atlas
      syncPolicy:
        automated:
          prune: true
          selfHeal: true
          allowEmpty: false
        syncOptions:
          - CreateNamespace=true
          - PrunePropagationPolicy=foreground
          - PruneLast=true
        retry:
          limit: 3
          backoff:
            duration: 5s
            factor: 2
            maxDuration: 3m
```

#### [NEW] `platform/argocd/projects/atlas-project.yaml`
```yaml
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
  name: atlas
  namespace: argocd
spec:
  description: Atlas Platform Services
  sourceRepos:
    - https://github.com/YOURUSERNAME/atlas.git
  destinations:
    - namespace: atlas
      server: https://kubernetes.default.svc
  clusterResourceWhitelist:
    - group: ''
      kind: Namespace
  namespaceResourceWhitelist:
    - group: '*'
      kind: '*'
  orphanedResources:
    warn: true
```

### 3. CI/CD Pipeline — Image Promotion

#### [NEW/MODIFY] `.github/workflows/ci.yml`

After image build + push, update the Kustomize overlay with the new image tag:

```yaml
  update-manifests:
    needs: [build-push]
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          token: ${{ secrets.GITHUB_TOKEN }}

      - name: Setup Kustomize
        uses: imranismail/setup-kustomize@v2

      - name: Update image tag
        run: |
          cd kubernetes/overlays/gcp-dev
          kustomize edit set image \
            orders-api=${{ env.REGISTRY }}/orders-api:${{ github.sha }} \
            worker=${{ env.REGISTRY }}/worker:${{ github.sha }} \
            frontend=${{ env.REGISTRY }}/frontend:${{ github.sha }}

      - name: Commit and push
        run: |
          git config user.name "github-actions[bot]"
          git config user.email "github-actions[bot]@users.noreply.github.com"
          git add kubernetes/overlays/gcp-dev/kustomization.yaml
          git commit -m "chore: update image tags to ${{ github.sha }}"
          git push
```

Argo CD detects the commit → syncs → deploys the new version.

### 4. Environment Promotion Strategy

```text
kubernetes/
├── base/                    # Shared base manifests
└── overlays/
    ├── local/               # Docker Desktop / Minikube
    ├── gcp-dev/             # Development (auto-deploy from main)
    ├── gcp-staging/         # Staging (manual promotion)
    └── gcp-production/      # Production (manual approval + promotion)
```

Promotion flow:
1. **Dev**: auto-synced from `main` branch
2. **Staging**: PR from dev overlay → staging overlay, manual merge triggers sync
3. **Production**: PR from staging → production, requires approval review + merge

### 5. Drift Detection & Self-Healing

Configure Argo CD sync policy:
- `selfHeal: true` — any manual `kubectl edit` or `kubectl apply` is reverted within sync interval
- `prune: true` — resources removed from Git are deleted from cluster
- Sync interval: 3 minutes (default)

Document a drift detection exercise:
1. Manually scale orders-api: `kubectl scale deployment orders-api -n atlas --replicas=5`
2. Wait for Argo CD sync (≤3 minutes)
3. Verify replicas revert to Git-declared value
4. Check Argo CD UI shows "OutOfSync → Synced" event

### 6. Rollback Procedure

Document in `docs/runbooks/argocd-rollback.md`:

```bash
# View deployment history
argocd app history atlas-orders-api

# Rollback to previous version
argocd app rollback atlas-orders-api <REVISION>

# Or revert the Git commit
git revert HEAD
git push origin main
# Argo CD auto-syncs the reverted state
```

---

## Success Criteria

1. Argo CD installed and accessible at `https://argocd.yourdomain.com`
2. All Atlas services show "Healthy" and "Synced" in Argo CD UI
3. A code change on `main` automatically flows: CI build → image push → kustomize update → Argo CD deploy
4. Manual `kubectl` changes are automatically reverted (drift correction)
5. Rollback via `argocd app rollback` restores previous version within 60s
6. No human runs `kubectl apply` during a normal release cycle
7. Argo CD metrics are scraped by Prometheus

## Anti-Patterns to Avoid

- ❌ CI pipeline applies manifests directly (`kubectl apply` in CI) — defeats GitOps
- ❌ Storing Argo CD admin password in plain text — use sealed secrets or SSO
- ❌ Single Application resource for entire platform — use ApplicationSet or per-service apps
- ❌ `selfHeal: false` — allows configuration drift
- ❌ No `prune: true` — orphaned resources accumulate
- ❌ Manual image tag edits — CI should be the only entity updating kustomization.yaml
- ❌ Same overlay for all environments — use separate overlays with distinct image tags and configs
