# Phase 6 — Data & Messaging (Weeks 15–17)

> **AI Agent Task Brief** — Production-grade data layer: MySQL schema migrations, Redis caching patterns, RabbitMQ work queues, and Kafka event streaming.

---

## Context

Phases 1–5 delivered a fully observable GitOps platform. Phase 6 hardens the data layer: versioned database migrations, advanced Redis caching patterns, RabbitMQ reliability features, and Kafka for durable event streaming with the Rust event-processor.

## Prerequisites

- Phase 5 complete: full observability stack operational
- Cloud SQL MySQL 8.0 running with private IP
- Memorystore Redis 7 running with AUTH + TLS
- RabbitMQ StatefulSet on GKE
- Rust toolchain available (install via mise: add `rust = "1.82"` to `.mise.toml`)

---

## Deliverables

### 1. Database Migrations (golang-migrate)

#### [MODIFY] `applications/orders-api/`

Replace `scripts/init-db.sql` with versioned migrations:

```text
applications/orders-api/migrations/
├── 000001_create_users.up.sql
├── 000001_create_users.down.sql
├── 000002_create_orders.up.sql
├── 000002_create_orders.down.sql
├── 000003_create_order_items.up.sql
├── 000003_create_order_items.down.sql
├── 000004_create_job_status.up.sql
├── 000004_create_job_status.down.sql
├── 000005_create_audit_events.up.sql
├── 000005_create_audit_events.down.sql
├── 000006_add_indexes.up.sql
└── 000006_add_indexes.down.sql
```

- Embed migrations in Go binary using `embed` package
- Run migrations at startup (before serving traffic) with advisory lock to prevent concurrent runs
- Log migration version applied
- Makefile target: `make db-migrate-up`, `make db-migrate-down`, `make db-migrate-create NAME=xxx`
- Kubernetes: run as init container or startup hook (not sidecar)

### 2. Database Hardening

#### [MODIFY] `applications/orders-api/internal/repository/`

- **Connection pooling tuning**: `MaxOpenConns=25`, `MaxIdleConns=5`, `ConnMaxLifetime=5m`, `ConnMaxIdleTime=1m`
- **Transactions**: wrap order creation (order + items) in a transaction with `SELECT ... FOR UPDATE` for idempotency
- **Prepared statements**: use `sqlx.NamedExec` with struct tags
- **Query timeout**: context with 5s deadline on all queries
- **Metrics**: instrument `db_pool_active_connections`, `db_pool_idle_connections`, `db_query_duration_seconds`
- **Health check**: `db.PingContext(ctx)` with 3s timeout in readiness probe

### 3. Backup & Recovery

#### [NEW] `scripts/db-backup.sh`
- Cloud SQL automated backups are configured via Terraform (Phase 2)
- This script triggers an on-demand backup: `gcloud sql backups create --instance=atlas-mysql`
- Verify backup: `gcloud sql backups list --instance=atlas-mysql`

#### [NEW] `scripts/db-restore-test.sh`
- Restore to a temporary Cloud SQL instance from backup
- Run migration verification queries
- Drop temporary instance
- Document recovery time objective (RTO) and recovery point objective (RPO)

#### [NEW] `docs/runbooks/database-recovery.md`
Document step-by-step:
1. Point-in-time recovery procedure
2. Backup restore procedure
3. Schema rollback via `migrate down`
4. Data corruption diagnosis queries
5. Connection pool exhaustion troubleshooting

### 4. Advanced Redis Patterns

#### [MODIFY] `applications/orders-api/internal/cache/redis.go`

Implement these patterns (each with circuit breaker protection):

**Cache-Aside (already implemented):**
```
GET order:{id} → cache hit → return
                → cache miss → query DB → SET order:{id} TTL 5m → return
```

**Distributed Locking (for order processing idempotency):**
```go
func (c *Cache) AcquireLock(ctx context.Context, key string, ttl time.Duration) (bool, error)
func (c *Cache) ReleaseLock(ctx context.Context, key string) error
// Use Lua script for atomic SET NX + EXPIRE
// Include owner ID (UUID) to prevent releasing someone else's lock
```

**Rate Limiting (sliding window):**
```go
func (c *Cache) CheckRateLimit(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
// Use Redis sorted set with timestamp scores
// ZRANGEBYSCORE to count requests in window
// ZADD to add current request
// ZREMRANGEBYSCORE to clean old entries
```

**Idempotency Keys:**
```go
func (c *Cache) SetIdempotencyKey(ctx context.Context, key string, response []byte, ttl time.Duration) error
func (c *Cache) GetIdempotencyKey(ctx context.Context, key string) ([]byte, bool, error)
// Client sends X-Idempotency-Key header
// If key exists in Redis, return cached response (no processing)
// If not, process request, store response, return
```

**Metrics to add:**
- `redis_cache_hits_total`, `redis_cache_misses_total`
- `redis_lock_acquired_total`, `redis_lock_failed_total`
- `redis_rate_limit_exceeded_total`
- `redis_operation_duration_seconds` (histogram by operation type)

### 5. RabbitMQ Production Hardening

#### [MODIFY] RabbitMQ StatefulSet configuration

```text
Exchanges:
  - atlas.direct (direct exchange, durable)
  - atlas.dlx (dead-letter exchange, fanout)

Queues:
  - order-created (durable, x-dead-letter-exchange: atlas.dlx, x-message-ttl: 86400000)
  - order-created.dlq (durable, bound to atlas.dlx)
  - order-created.retry (durable, x-dead-letter-exchange: atlas.direct, x-message-ttl: 30000)

Bindings:
  - atlas.direct → order-created (routing key: order.created)
  - atlas.dlx → order-created.dlq
```

**Retry pattern (exponential backoff via TTL queues):**
```text
Publish → order-created queue
  → consumer NACK (transient failure)
  → message routes to order-created.retry (TTL 30s)
  → TTL expires → message routes back to order-created
  → retry up to 3 times
  → after 3 retries → message routes to order-created.dlq
```

#### [MODIFY] Python Worker

- Implement retry count tracking via `x-death` header
- Add DLQ consumer for manual inspection / replay
- Prometheus metrics for retry count distribution

### 6. Kafka Event Streaming

#### [NEW] `platform/kafka/`

Deploy Kafka on GKE via Strimzi Operator:
- Strimzi Operator installed in `kafka` namespace
- Kafka cluster: 3 brokers, 3 ZooKeeper (or KRaft mode)
- Topics:
  - `orders` — 6 partitions, replication factor 3, retention 7 days
  - `orders.dlq` — 3 partitions
- Storage: 50Gi PVC per broker

```yaml
apiVersion: kafka.strimzi.io/v1beta2
kind: Kafka
metadata:
  name: atlas-kafka
  namespace: kafka
spec:
  kafka:
    version: 3.8.0
    replicas: 3
    listeners:
      - name: plain
        port: 9092
        type: internal
        tls: false
      - name: tls
        port: 9093
        type: internal
        tls: true
    config:
      offsets.topic.replication.factor: 3
      transaction.state.log.replication.factor: 3
      transaction.state.log.min.isr: 2
      default.replication.factor: 3
      min.insync.replicas: 2
      log.retention.hours: 168
    storage:
      type: persistent-claim
      size: 50Gi
      class: premium-rwo
    resources:
      requests:
        cpu: 500m
        memory: 1Gi
      limits:
        cpu: "1"
        memory: 2Gi
```

### 7. Rust Event Processor

#### [NEW] `applications/event-processor/`

```text
applications/event-processor/
├── Dockerfile
├── .dockerignore
├── Cargo.toml
├── Cargo.lock
├── src/
│   ├── main.rs
│   ├── config.rs
│   ├── consumer.rs
│   ├── processor.rs
│   ├── metrics.rs
│   └── telemetry.rs
└── tests/
    └── integration_test.rs
```

**Technology:**
- Kafka client: `rdkafka` (librdkafka wrapper)
- HTTP server for health/metrics: `axum`
- Metrics: `prometheus` crate
- Config: `config` crate with environment variable source
- Logging: `tracing` + `tracing-subscriber` with JSON formatter
- Serialization: `serde` + `serde_json`

**Consumer behavior:**
- Consumer group: `event-processor-group`
- Subscribe to `orders` topic
- Process each event: validate, enrich, aggregate (simulate analytics computation)
- Commit offsets manually after successful processing (at-least-once semantics)
- On failure: publish to `orders.dlq` topic, continue
- Graceful shutdown: stop consuming, process remaining in-flight, commit final offsets

**Metrics:**
- `kafka_messages_consumed_total` (Counter: topic, partition, status)
- `kafka_consumer_lag` (Gauge: topic, partition)
- `kafka_message_processing_seconds` (Histogram)
- `kafka_consumer_rebalances_total` (Counter)

**Dockerfile (multi-stage, static binary):**
```dockerfile
FROM rust:1.82-slim AS builder
RUN apt-get update && apt-get install -y pkg-config libssl-dev cmake build-essential
WORKDIR /app
COPY Cargo.toml Cargo.lock ./
RUN mkdir src && echo "fn main(){}" > src/main.rs && cargo build --release && rm -rf src
COPY src/ src/
RUN cargo build --release

FROM gcr.io/distroless/cc-debian12:nonroot
COPY --from=builder /app/target/release/event-processor /event-processor
USER nonroot:nonroot
EXPOSE 8082
ENTRYPOINT ["/event-processor"]
```

### 8. Orders API Kafka Integration

#### [MODIFY] `applications/orders-api/internal/queue/`

Add Kafka producer alongside RabbitMQ publisher:
- Use `github.com/segmentio/kafka-go`
- Publish to `orders` topic on every order creation (in addition to RabbitMQ)
- Message key: order ID (ensures ordering per order)
- Acks: `RequireAll` (wait for all ISR replicas)

This creates the architectural comparison:

| Pattern | RabbitMQ | Kafka |
|---|---|---|
| Use case | Task distribution to worker | Durable event log for analytics |
| Delivery | At-most-once per consumer | At-least-once, replayable |
| Ordering | Per-queue | Per-partition (keyed by order ID) |
| Consumer | Python worker (process + ack) | Rust event-processor (consume + commit) |

---

## Success Criteria

1. Database migrations run cleanly: `make db-migrate-up` applies all versions
2. `make db-migrate-down` rolls back one version without data loss
3. Backup script creates Cloud SQL backup; restore test validates data integrity
4. Redis distributed lock prevents duplicate order processing (test with concurrent requests)
5. Rate limiting returns `429 Too Many Requests` when threshold exceeded
6. Idempotency key returns cached response on duplicate `X-Idempotency-Key`
7. RabbitMQ retry flow works: transient failure → retry queue → re-delivery → eventual DLQ after 3 attempts
8. Kafka cluster healthy: 3 brokers, `orders` topic with 6 partitions
9. Rust event-processor consumes from Kafka, processes events, exposes metrics
10. Consumer lag metric is visible in Grafana
11. Full flow: `POST /api/v1/orders` → MySQL + Redis + RabbitMQ (worker processes) + Kafka (event-processor consumes)

## Anti-Patterns to Avoid

- ❌ Running migrations in a sidecar (runs on every pod restart) — use init container or Job
- ❌ Cache stampede: no locking on cache miss — use singleflight or distributed lock on hot keys
- ❌ Unbounded retry loops — always have max retry count + DLQ
- ❌ Kafka consumer with `enable.auto.commit=true` — use manual commit for at-least-once guarantee
- ❌ Single Kafka partition — defeats parallelism, use ≥ number of consumer instances
- ❌ Storing large payloads in Kafka messages — store reference (ID), fetch from DB
- ❌ Missing consumer lag monitoring — silent data loss without alerting
