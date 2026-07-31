# Phase 5 — Observability (Weeks 12–14)

> **AI Agent Task Brief** — Implement production-grade monitoring, logging, tracing, and alerting using Prometheus, Grafana, Loki, and OpenTelemetry.

---

## Context

Phases 1–4 delivered a GitOps-deployed platform on GKE. Phase 5 adds full observability: metrics (Prometheus), dashboards (Grafana), logs (Loki), traces (OpenTelemetry), and alerts following RED/USE methodology with defined SLIs and SLOs.

## Prerequisites

- Phase 4 complete: Argo CD deploying all services
- GKE cluster with Prometheus metrics endpoint on all application pods
- OpenTelemetry SDK integrated in orders-api and worker (from Phase 1 telemetry code)

---

## Deliverables

### 1. Prometheus Stack (kube-prometheus-stack)

#### [NEW] `platform/monitoring/prometheus/`

Install via Helm chart `prometheus-community/kube-prometheus-stack` into `monitoring` namespace:
- Prometheus Operator with CRD management
- Grafana with persistent storage (10Gi PVC)
- Alertmanager (3 replicas)
- Node Exporter on all nodes
- kube-state-metrics
- ServiceMonitor CRDs for auto-discovery

Custom values:
- Retention: 15 days (local), 90 days via Thanos sidecar (future)
- Storage: 50Gi PVC for Prometheus
- Resource limits on all components
- Grafana admin password from Secret Manager
- Grafana ingress at `grafana.yourdomain.com` with TLS

### 2. ServiceMonitors

#### [NEW] `platform/monitoring/prometheus/servicemonitors/`

```yaml
# orders-api ServiceMonitor
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: orders-api
  namespace: monitoring
  labels:
    release: kube-prometheus-stack
spec:
  namespaceSelector:
    matchNames: [atlas]
  selector:
    matchLabels:
      app.kubernetes.io/name: orders-api
  endpoints:
    - port: http
      path: /metrics
      interval: 15s
      scrapeTimeout: 10s
```

Create ServiceMonitors for: `orders-api`, `worker`, `rabbitmq`, `argocd`.

### 3. Recording Rules (SLI Pre-computation)

#### [NEW] `platform/monitoring/prometheus/recording-rules.yml`

```yaml
groups:
  - name: atlas.sli.rules
    interval: 30s
    rules:
      # Availability: successful requests / total requests
      - record: atlas:orders_api:availability:5m
        expr: |
          sum(rate(http_requests_total{service="orders-api",status_code!~"5.."}[5m]))
          /
          sum(rate(http_requests_total{service="orders-api"}[5m]))

      # Latency: P99 request duration
      - record: atlas:orders_api:latency_p99:5m
        expr: |
          histogram_quantile(0.99, sum(rate(http_request_duration_seconds_bucket{service="orders-api"}[5m])) by (le))

      # Throughput: requests per second
      - record: atlas:orders_api:throughput:5m
        expr: |
          sum(rate(http_requests_total{service="orders-api"}[5m]))

      # Worker: messages processed per second
      - record: atlas:worker:throughput:5m
        expr: |
          sum(rate(messages_consumed_total{service="worker",status="success"}[5m]))

      # Worker: error rate
      - record: atlas:worker:error_rate:5m
        expr: |
          sum(rate(messages_consumed_total{service="worker",status="error"}[5m]))
          /
          sum(rate(messages_consumed_total{service="worker"}[5m]))
```

### 4. Alert Rules

#### [NEW] `platform/monitoring/prometheus/alert-rules.yml`

Following RED method (Rate, Errors, Duration) for services and USE method (Utilization, Saturation, Errors) for infrastructure:

```yaml
groups:
  - name: atlas.api.alerts
    rules:
      # RED: Error rate > 1% for 5 minutes
      - alert: OrdersAPIHighErrorRate
        expr: (1 - atlas:orders_api:availability:5m) > 0.01
        for: 5m
        labels:
          severity: critical
          service: orders-api
        annotations:
          summary: "Orders API error rate above 1%"
          description: "Error rate is {{ $value | humanizePercentage }} over the last 5 minutes."
          runbook_url: "https://github.com/YOURUSERNAME/atlas/blob/main/docs/runbooks/api-high-error-rate.md"

      # RED: P99 latency > 500ms for 5 minutes
      - alert: OrdersAPIHighLatency
        expr: atlas:orders_api:latency_p99:5m > 0.5
        for: 5m
        labels:
          severity: warning
          service: orders-api
        annotations:
          summary: "Orders API P99 latency above 500ms"

      # Zero ready replicas
      - alert: OrdersAPIDown
        expr: kube_deployment_status_replicas_available{deployment="orders-api",namespace="atlas"} == 0
        for: 1m
        labels:
          severity: critical
        annotations:
          summary: "Orders API has zero available replicas"

  - name: atlas.worker.alerts
    rules:
      # DLQ depth growing
      - alert: WorkerDLQBacklog
        expr: rabbitmq_queue_messages{queue="order-created.dlq"} > 100
        for: 10m
        labels:
          severity: warning

      # Worker processing too slow
      - alert: WorkerSlowProcessing
        expr: histogram_quantile(0.95, rate(message_processing_seconds_bucket[5m])) > 30
        for: 5m
        labels:
          severity: warning

  - name: atlas.infrastructure.alerts
    rules:
      # USE: Node CPU high
      - alert: NodeHighCPU
        expr: 100 - (avg by(instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])) * 100) > 80
        for: 15m
        labels:
          severity: warning

      # USE: Disk space low
      - alert: DiskSpaceLow
        expr: (node_filesystem_avail_bytes{mountpoint="/"} / node_filesystem_size_bytes{mountpoint="/"}) < 0.15
        for: 10m
        labels:
          severity: critical

      # Pod restart loop
      - alert: PodCrashLooping
        expr: rate(kube_pod_container_status_restarts_total{namespace="atlas"}[10m]) > 0
        for: 5m
        labels:
          severity: warning

  - name: atlas.database.alerts
    rules:
      # Connection pool exhaustion
      - alert: MySQLConnectionPoolExhausted
        expr: db_pool_active_connections / db_pool_max_connections > 0.9
        for: 5m
        labels:
          severity: critical

      # Slow queries
      - alert: MySQLSlowQueries
        expr: rate(db_query_duration_seconds_count{quantile="0.99"}[5m]) > 1
        for: 5m
        labels:
          severity: warning
```

### 5. Grafana Dashboards

#### [NEW] `platform/monitoring/grafana/dashboards/`

Create JSON dashboard definitions (provisioned via ConfigMap):

**Dashboard 1: Cluster Health**
- Node CPU, memory, disk utilization (USE method)
- Pod count by namespace and status
- Container restart count
- Network I/O
- PVC usage

**Dashboard 2: Orders API Performance (RED)**
- Request rate (per endpoint)
- Error rate (4xx vs 5xx breakdown)
- P50, P90, P99 latency histograms
- Cache hit/miss ratio
- RabbitMQ publish success/error rate
- DB query duration by query name

**Dashboard 3: Worker Performance**
- Messages consumed per second
- Processing duration histogram
- DLQ depth over time
- In-flight message gauge
- Error breakdown by type

**Dashboard 4: Data Stores**
- MySQL: connections active/idle, query rate, slow queries, replication lag
- Redis: memory usage, hit rate, connected clients, evicted keys
- RabbitMQ: queue depth, publish rate, consumer count, unacked messages

### 6. Centralized Logging (Loki)

#### [NEW] `platform/logging/`

Install Grafana Loki via Helm (`grafana/loki-stack`):
- Loki: single-binary mode for dev, microservices mode documented for production
- Promtail: DaemonSet collecting logs from all pods
- Storage: GCS bucket for log chunks (configure via Terraform)
- Retention: 30 days
- Labels: namespace, pod, container, app, component

Add Loki as a Grafana data source. Create log exploration panels in dashboards.

Structured log queries:
```logql
# All errors from orders-api in last hour
{namespace="atlas", app="orders-api"} |= "level=ERROR" | json

# Slow requests (>500ms)
{namespace="atlas", app="orders-api"} | json | request_time > 500

# Worker processing failures with order ID
{namespace="atlas", app="worker"} |= "order.failed" | json | line_format "{{.order_id}}: {{.error}}"
```

### 7. OpenTelemetry Collector

#### [NEW] `platform/monitoring/otel-collector/`

Deploy OpenTelemetry Collector as a DaemonSet:
- Receivers: OTLP (gRPC 4317, HTTP 4318)
- Processors: batch, memory_limiter, resource (add cluster/namespace attributes)
- Exporters: Prometheus (for metrics), Loki (for logs), Jaeger/Tempo (for traces)

### 8. SLO Document

#### [NEW] `docs/architecture/slo-document.md`

| Service | SLI | SLO | Error Budget (30d) | Measurement |
|---|---|---|---|---|
| orders-api | Availability | 99.9% | 43.2 minutes | `atlas:orders_api:availability:5m` |
| orders-api | Latency (P99) | < 500ms | N/A | `atlas:orders_api:latency_p99:5m` |
| worker | Processing success rate | 99.5% | 3.6 hours | `1 - atlas:worker:error_rate:5m` |
| worker | Processing latency (P95) | < 30s | N/A | Histogram quantile |

---

## Success Criteria

1. Prometheus scraping all application and infrastructure metrics
2. Grafana dashboards rendering with real data (4 dashboards)
3. Alert rules configured and test-fired (manually trigger by breaking a service)
4. Loki collecting structured JSON logs from all pods
5. Log queries returning results in Grafana Explore
6. OpenTelemetry traces flowing from orders-api → worker with span correlation
7. SLO document published with measurable SLIs
8. Recording rules producing pre-computed metrics
9. Alertmanager routing configured (at minimum: webhook or email for critical alerts)

## Anti-Patterns to Avoid

- ❌ High-cardinality labels (user_id, order_id in Prometheus) — causes metric explosion
- ❌ Alert on symptoms without runbook links — alerts must be actionable
- ❌ Dashboard with 50+ panels — create focused, role-specific dashboards
- ❌ Logging unstructured text — always JSON with correlation IDs
- ❌ Missing recording rules — raw PromQL in dashboards is slow at scale
- ❌ Alert fatigue: too many warning-level alerts — be selective, start with critical SLIs
