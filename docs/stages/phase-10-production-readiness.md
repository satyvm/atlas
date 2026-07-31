# Phase 10 — Production Readiness Review (Week 24)

> **AI Agent Task Brief** — Final validation: chaos engineering, runbooks, security audit, and comprehensive documentation for a portfolio-ready platform.

---

## Context

Phases 1–9 built the complete Atlas platform. Phase 10 is the production readiness review: systematically test failure scenarios, write operational runbooks, perform a security audit, and produce the final documentation package that transforms this from a collection of config files into a Solutions Architect portfolio.

## Prerequisites

- All phases 1–9 complete and operational
- Full platform running on GKE with all services, monitoring, policies, Backstage, and Slurm
- Access to all infrastructure components for failure injection

---

## Deliverables

### 1. Chaos Engineering — Failure Scenarios

Execute each scenario, document the observation, and write a runbook for recovery:

#### Scenario 1: Kubernetes Node Failure
```bash
# Cordon and drain a node
kubectl cordon <node-name>
kubectl drain <node-name> --ignore-daemonsets --delete-emptydir-data
```
**Verify:** Pods reschedule to remaining nodes. PDB prevents service disruption. HPA scales up if needed. Alerts fire for node unavailability.

#### Scenario 2: Database Unavailable
```bash
# Stop Cloud SQL proxy sidecar (simulate DB outage)
kubectl exec -n atlas deployment/orders-api -c cloud-sql-proxy -- kill 1
```
**Verify:** Readiness probe fails → pod removed from Service endpoints. Circuit breaker opens on DB calls. Error rate alert fires. Other pods serve traffic (degraded: cache-only reads). Recovery: proxy restarts, readiness probe passes, pod re-added.

#### Scenario 3: Redis Unavailable
```bash
# Simulate Memorystore outage by blocking Redis port via NetworkPolicy
kubectl apply -f - <<EOF
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: block-redis-test
  namespace: atlas
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: orders-api
  policyTypes: [Egress]
  egress:
    - to:
        - ipBlock:
            cidr: 0.0.0.0/0
            except: [REDIS_IP/32]
EOF
```
**Verify:** Circuit breaker opens. API continues serving from DB (slower). Cache hit rate drops to 0%. Alert fires. Cleanup: remove NetworkPolicy, circuit breaker closes.

#### Scenario 4: Kafka Consumer Stopped
```bash
kubectl scale deployment event-processor -n atlas --replicas=0
```
**Verify:** Consumer lag increases. Kafka lag alert fires within 5 minutes. Messages are retained (not lost). Restart: scale back up, consumer catches up from last committed offset.

#### Scenario 5: RabbitMQ Queue Overload
```bash
# Flood the queue with 10,000 messages while worker is scaled to 0
kubectl scale deployment worker -n atlas --replicas=0
# Run load generator against POST /api/v1/orders
```
**Verify:** Queue depth alarm fires. RabbitMQ memory alarm triggers at threshold. API publishes slow (backpressure). Restart worker: processes backlog, DLQ captures any failures.

#### Scenario 6: Invalid Deployment (Bad Image)
```bash
# Push a broken image tag
kubectl set image deployment/orders-api orders-api=invalid:image -n atlas
```
**Verify:** New pods fail to start (ImagePullBackOff). Old pods continue serving (RollingUpdate `maxUnavailable: 0`). Argo CD detects drift, reverts to Git state. Alert fires for deployment degraded.

#### Scenario 7: Certificate Expiry Warning
**Verify:** cert-manager has renewal configured (30 days before expiry). Document how to manually force renewal: `kubectl delete certificate atlas-cert -n atlas` → cert-manager re-issues.

#### Scenario 8: Slurm Compute Node Failure
```bash
# Stop slurmd on compute-1
sudo systemctl stop slurmd
```
**Verify:** Node transitions to DOWN. Running jobs on that node are requeued. Pending jobs route to remaining compute nodes. Alert fires for node down.

#### Scenario 9: Disk Space Exhaustion
```bash
# Fill disk on a test pod
kubectl exec -n atlas deployment/orders-api -- dd if=/dev/zero of=/tmp/fill bs=1M count=500
```
**Verify:** readOnlyRootFilesystem prevents this (on production). If on emptyDir: eviction threshold triggers pod eviction. Alert fires for disk usage.

#### Scenario 10: Configuration Drift
```bash
# Manually edit a ConfigMap
kubectl edit configmap orders-api-config -n atlas
```
**Verify:** Argo CD detects OutOfSync within 3 minutes. Self-heal reverts the change. Drift event logged in Argo CD history.

### 2. Runbooks

#### [NEW] `docs/runbooks/`

Create detailed operational runbooks:

**`incident-response.md`** — General incident framework:
1. Detection (how the alert triggers)
2. Triage (severity classification)
3. Diagnosis (commands to run, logs to check)
4. Mitigation (immediate actions)
5. Resolution (root cause fix)
6. Post-mortem (template)

**`api-high-error-rate.md`** — Orders API error rate > 1%:
- Check: `kubectl logs -n atlas -l app.kubernetes.io/name=orders-api --tail=100 | jq 'select(.level=="ERROR")'`
- Check: Grafana dashboard for error breakdown (4xx vs 5xx)
- Check: DB connectivity, Redis status, RabbitMQ connectivity
- Mitigation: scale up replicas, check recent deployments in Argo CD
- Rollback: `argocd app rollback atlas-orders-api`

**`database-recovery.md`** — Cloud SQL failure/recovery:
- Point-in-time recovery procedure
- Backup restore to new instance
- Migration rollback: `migrate -database "..." down 1`
- Connection pool exhaustion diagnosis
- Slow query investigation

**`kafka-consumer-lag.md`** — Consumer lag growing:
- Check consumer group status: `kafka-consumer-groups.sh --describe --group event-processor-group`
- Check event-processor logs for errors
- Scale consumer: adjust replicas or partitions
- Reset offset (emergency): `kafka-consumer-groups.sh --reset-offsets --to-latest`

**`node-failure.md`** — GKE node failure:
- Check node status: `kubectl get nodes`
- Check events: `kubectl get events --field-selector reason=NodeNotReady`
- Verify PDB held: `kubectl get pdb -n atlas`
- Check autoscaler: `kubectl get events -n kube-system | grep cluster-autoscaler`

**`slurm-operations.md`** — HPC operations:
- Drain node for maintenance: `scontrol update NodeName=compute-0 State=DRAIN Reason="maintenance"`
- Resume node: `scontrol update NodeName=compute-0 State=RESUME`
- Cancel all pending jobs: `scancel --state=PENDING`
- Check job accounting: `sacct --starttime=2024-01-01 --format=JobID,JobName,State,Elapsed,MaxRSS`

### 3. Architecture Documentation

#### [NEW] `docs/architecture/system-context.md`
C4 Level 1: System context showing Atlas, external users, GCP services, GitHub.

#### [NEW] `docs/architecture/container-diagram.md`
C4 Level 2: Containers within Atlas — each service, database, queue, cache.

#### [NEW] `docs/architecture/deployment-diagram.md`
GKE cluster topology, namespaces, node pools, Cloud SQL, Memorystore, Slurm VMs.

#### [NEW] `docs/architecture/data-flow.md`
End-to-end request flows:
1. Order creation: User → Nginx → orders-api → MySQL + Redis + RabbitMQ → worker → MySQL update
2. Event processing: orders-api → Kafka → event-processor → analytics
3. HPC job: User → Backstage → platform-cli → Slurm → shared storage → Kafka event

Use Mermaid diagrams for each flow.

#### [NEW] `docs/architecture/network-diagram.md`
VPC layout, subnets, Cloud NAT, Cloud Armor, firewall rules, private service access.

### 4. Security Documentation

#### [NEW] `docs/security/threat-model.md`
STRIDE analysis for Atlas:
- **Spoofing**: Workload Identity (no keys), OIDC authentication
- **Tampering**: RBAC, read-only filesystem, image signing
- **Repudiation**: Audit events table, structured logging, Cloud Audit Logs
- **Information Disclosure**: Private cluster, encrypted secrets, TLS everywhere
- **Denial of Service**: Rate limiting, Cloud Armor, HPA, resource limits
- **Elevation of Privilege**: Non-root containers, Kyverno policies, least-privilege SA

#### [NEW] `docs/security/security-controls.md`
Matrix of all security controls:
| Control | Implementation | Status |
|---|---|---|
| Network segmentation | Private GKE + NetworkPolicies | ✅ |
| Secret management | GCP Secret Manager + ESO | ✅ |
| Container security | Distroless, non-root, Trivy scan | ✅ |
| Policy enforcement | Kyverno 8 policies | ✅ |
| Authentication | Workload Identity, GitHub OIDC | ✅ |
| TLS | cert-manager + Let's Encrypt | ✅ |
| WAF | Cloud Armor OWASP rules | ✅ |
| Audit logging | Cloud Audit Logs + app audit events | ✅ |

### 5. Operational Documents

#### [NEW] `docs/architecture/slo-document.md` (finalize from Phase 5)
Final SLO targets with actual measurements from 2+ weeks of operation.

#### [NEW] `docs/architecture/capacity-plan.md`
- Current resource usage vs. provisioned
- Growth projections
- Scaling triggers and limits
- Cost per service

#### [NEW] `docs/architecture/cost-model.md`
Monthly GCP cost breakdown:
- GKE cluster (nodes, control plane)
- Cloud SQL
- Memorystore
- Artifact Registry
- Cloud NAT
- Network egress
- Compute Engine (Slurm VMs)
- Total estimated monthly cost

#### [NEW] `docs/architecture/disaster-recovery.md`
- RPO and RTO targets per service
- Backup schedule and retention
- Recovery procedures (cross-reference runbooks)
- Multi-region considerations (future)

#### [NEW] `docs/adr/` (finalize)
Ensure all key decisions are recorded:
- 001: GCP over AWS
- 002: Private GKE cluster
- 003: External Secrets Operator
- 004: Distroless containers
- 005: Kyverno over OPA
- 006: Strimzi for Kafka
- 007: Monorepo strategy
- 008: RabbitMQ for tasks, Kafka for events
- 009: Go for API, Python for workers, Rust for streaming

#### [NEW] `docs/architecture/known-limitations.md`
Honest documentation of:
- Single-region deployment (no multi-region HA)
- Slurm cluster is small scale (2 compute nodes)
- No multi-tenancy isolation beyond namespace
- Backstage templates cover 4 service types only
- Kafka running on GKE (not managed Pub/Sub)
- No service mesh (Istio/Linkerd not implemented)

### 6. README Finalization

#### [MODIFY] `README.md`

Production-quality README with:
- Architecture diagram (embedded Mermaid)
- Quick start guide (3 commands to local dev environment)
- GCP deployment guide
- Technology stack table
- Link to all documentation
- Contributing guide
- License

---

## Success Criteria

1. All 10 chaos scenarios executed and documented with observations
2. All runbooks contain specific commands, not generic advice
3. C4 diagrams (system context, container, deployment) rendered and accurate
4. Data flow diagrams cover all 3 primary flows
5. Threat model covers all STRIDE categories
6. Security controls matrix is complete with status
7. Cost model has real GCP billing data
8. All ADRs (9+) are written and cross-referenced
9. Known limitations honestly documented
10. **Full end-to-end demo**: Backstage → generate service → CI builds → Argo CD deploys → Kyverno validates → Nginx serves → MySQL + Redis + RabbitMQ + Kafka → Prometheus + Grafana → alert fires on simulated failure → Slurm job submitted → runbook followed for recovery

## The Final Test

The Definition of Done from the original plan — verified live:

| # | Step | Verified |
|---|---|---|
| 1 | Developer opens Backstage | ☐ |
| 2 | Generates a new service | ☐ |
| 3 | Source code and config committed | ☐ |
| 4 | CI tests and builds container | ☐ |
| 5 | Argo CD deploys the application | ☐ |
| 6 | Kyverno validates the deployment | ☐ |
| 7 | Nginx exposes the application | ☐ |
| 8 | Application uses MySQL and Redis | ☐ |
| 9 | Publishes to RabbitMQ and Kafka | ☐ |
| 10 | Prometheus collects metrics | ☐ |
| 11 | Grafana shows service health | ☐ |
| 12 | Alert fires during simulated failure | ☐ |
| 13 | Batch request sent to Slurm | ☐ |
| 14 | Terraform reproduces infrastructure | ☐ |
| 15 | Runbook explains diagnosis and recovery | ☐ |

Every checkbox must be checked with evidence (screenshots, logs, or recording).
