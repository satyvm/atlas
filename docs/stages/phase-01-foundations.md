# Phase 1 — Foundations (Weeks 1–3)

> **AI Agent Task Brief** — This document is a self-contained specification for building the Atlas platform's foundational layer. Execute exactly as described. Do not simplify, skip production patterns, or use placeholder implementations.

---

## Context

Atlas is a production-grade self-service hybrid platform deployed to **Google Cloud Platform**. This is Phase 1 of a 10-phase, 24-week roadmap. You are building the core microservices architecture that every subsequent phase depends on.

The user has:
- An existing GCP project (use `gcloud config get-value project`)
- A custom domain for TLS
- A personal GitHub account
- `mise` for local tool management (`.mise.toml` already exists at repo root)

## Prerequisites

- macOS development machine
- Docker Desktop installed and running
- `mise` installed (`curl https://mise.run | sh`)
- `gcloud` CLI installed and authenticated (`gcloud auth login`, `gcloud auth application-default login`)
- Git repository initialized at `/Users/s/Developer/personal/atlas`

Run `mise install` to install pinned tool versions from `.mise.toml`.

---

## Deliverables

### 1. Docker Compose Local Environment

#### [NEW] `docker-compose.yml`

Orchestrate these services with proper dependency ordering, health checks, and named volumes:

| Service | Image | Ports | Notes |
|---|---|---|---|
| `mysql` | `mysql:8.0` | `3306` | Named volume for data persistence. Init script mounts `scripts/init-db.sql`. Health check: `mysqladmin ping`. |
| `redis` | `redis:7-alpine` | `6379` | `--requirepass` from `.env`. Health check: `redis-cli ping`. Append-only file persistence. |
| `rabbitmq` | `rabbitmq:3.13-management-alpine` | `5672`, `15672` | Management UI. Health check: `rabbitmq-diagnostics check_port_connectivity`. |
| `orders-api` | build from `./applications/orders-api` | `8080` | Depends on mysql, redis, rabbitmq (condition: service_healthy). Env vars from `.env`. |
| `worker` | build from `./applications/worker` | `8081` (metrics only) | Depends on mysql, redis, rabbitmq (condition: service_healthy). |
| `frontend` | build from `./applications/frontend` | `80` | Depends on orders-api. |
| `prometheus` | `prom/prometheus:v2.54.0` | `9090` | Mounts `platform/monitoring/prometheus/prometheus.yml`. |

**Production patterns in compose:**
- Use `restart: unless-stopped` on all services
- Use `mem_limit` and `cpus` to simulate resource constraints
- Use `.env` file for secrets (`.env` is in `.gitignore`, `.env.example` is committed)
- All custom services must declare `healthcheck` in their Dockerfile or compose definition
- Use a dedicated `atlas` Docker network (not default bridge)

#### [NEW] `.env.example`
```env
MYSQL_ROOT_PASSWORD=change-me-root
MYSQL_DATABASE=atlas
MYSQL_USER=atlas
MYSQL_PASSWORD=change-me-atlas
REDIS_PASSWORD=change-me-redis
RABBITMQ_DEFAULT_USER=atlas
RABBITMQ_DEFAULT_PASS=change-me-rabbit
```

---

### 2. Go Orders API (`applications/orders-api/`)

#### Project Layout

```text
applications/orders-api/
├── Dockerfile
├── .dockerignore
├── Makefile
├── go.mod
├── go.sum
├── cmd/
│   └── server/
│       └── main.go
├── internal/
│   ├── config/
│   │   └── config.go
│   ├── handler/
│   │   ├── health.go
│   │   ├── orders.go
│   │   └── middleware.go
│   ├── model/
│   │   └── order.go
│   ├── repository/
│   │   └── order_repo.go
│   ├── service/
│   │   └── order_service.go
│   ├── cache/
│   │   └── redis.go
│   ├── queue/
│   │   └── publisher.go
│   └── telemetry/
│       ├── metrics.go
│       ├── tracing.go
│       └── logging.go
└── tests/
    ├── handler_test.go
    ├── service_test.go
    └── integration_test.go
```

#### `cmd/server/main.go` — Requirements

```go
// Production patterns required:
// 1. Graceful shutdown with signal.NotifyContext (SIGINT, SIGTERM)
// 2. Configurable drain timeout (default 30s)
// 3. Dependency injection — pass dependencies via constructors, no globals
// 4. Structured logging via slog with JSON handler
// 5. Log "starting" with version, commit SHA, and listen address
// 6. Log "shutting down" with reason
// 7. Close all connections (DB, Redis, RabbitMQ) in defer
// 8. Use chi router (github.com/go-chi/chi/v5)
```

#### `internal/config/config.go`

Environment-variable-based configuration with sensible defaults:

```go
type Config struct {
    Port            int           `env:"PORT" default:"8080"`
    LogLevel        string        `env:"LOG_LEVEL" default:"info"`
    MySQLDSN        string        `env:"MYSQL_DSN" required:"true"`
    RedisAddr       string        `env:"REDIS_ADDR" default:"redis:6379"`
    RedisPassword   string        `env:"REDIS_PASSWORD" required:"true"`
    RabbitMQURL     string        `env:"RABBITMQ_URL" required:"true"`
    ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" default:"30s"`
}
```

Use `github.com/caarlos0/env/v11` for parsing.

#### `internal/handler/health.go`

Two health endpoints:

- `GET /healthz` — **Shallow** (for load balancer). Returns `200 OK` with `{"status": "ok"}` if the process is running. No dependency checks.
- `GET /readyz` — **Deep** (for Kubernetes readiness). Checks MySQL ping, Redis ping, RabbitMQ channel open. Returns `503` with details of what failed.

#### `internal/handler/orders.go`

| Method | Path | Description |
|---|---|---|
| `POST /api/v1/orders` | Create order | Validate request body, persist to MySQL, cache in Redis, publish `order.created` to RabbitMQ. Return `201 Created`. |
| `GET /api/v1/orders/{id}` | Get order | Check Redis cache first (cache-aside pattern). On miss, read from MySQL, populate cache with 5m TTL. |
| `GET /api/v1/orders` | List orders | Paginated with `?page=1&per_page=20`. No caching on list. |

**Request validation** with `go-playground/validator/v10`. Error responses follow RFC 7807:

```json
{
  "type": "https://atlas.example.com/errors/validation",
  "title": "Validation Error",
  "status": 422,
  "detail": "Field 'items' is required",
  "instance": "/api/v1/orders"
}
```

#### `internal/handler/middleware.go`

Middleware chain (order matters):

1. **Request ID** — inject `X-Request-ID` (UUID) into context and response header
2. **Structured logging** — log method, path, status, duration, request_id for every request
3. **Prometheus metrics** — `http_request_duration_seconds` histogram with labels: method, path, status_code
4. **Panic recovery** — catch panics, log stack trace, return 500
5. **Rate limiting** — `golang.org/x/time/rate` with configurable RPS (default 100)

#### `internal/cache/redis.go`

- Use `github.com/redis/go-redis/v9`
- Wrap with `github.com/sony/gobreaker` circuit breaker
- On circuit open: degrade gracefully to DB reads, log warning
- Connection pool: `PoolSize=10`, `MinIdleConns=5`, `DialTimeout=5s`, `ReadTimeout=3s`

#### `internal/queue/publisher.go`

- Use `github.com/rabbitmq/amqp091-go`
- Enable **publisher confirms** (`channel.Confirm(false)`)
- Declare durable queue `order-created` with dead-letter exchange `order-created.dlx`
- Messages: persistent delivery mode, content-type `application/json`, message ID = order UUID
- Automatic reconnect with exponential backoff (1s, 2s, 4s, 8s, max 30s)

#### `internal/telemetry/metrics.go`

Register these Prometheus metrics:

```go
http_requests_total         // Counter: method, path, status_code
http_request_duration_seconds // Histogram: method, path (buckets: 5ms, 10ms, 25ms, 50ms, 100ms, 250ms, 500ms, 1s, 2.5s, 5s)
orders_created_total        // Counter
orders_cache_hits_total     // Counter
orders_cache_misses_total   // Counter
rabbitmq_messages_published_total // Counter
rabbitmq_publish_errors_total     // Counter
db_query_duration_seconds   // Histogram: query_name
redis_operation_duration_seconds  // Histogram: operation
```

Expose via `promhttp.Handler()` at `GET /metrics`.

#### `internal/telemetry/logging.go`

Configure `slog.Logger` with:
- JSON handler for production, text handler if `LOG_LEVEL=debug`
- Default attributes: `service=orders-api`, `version=<build_var>`
- Context-aware: extract request_id, trace_id from context

#### `internal/telemetry/tracing.go`

OpenTelemetry setup:
- OTLP gRPC exporter (configurable endpoint, default `otel-collector:4317`)
- Service name: `orders-api`
- Span propagation: W3C TraceContext
- Auto-instrument: HTTP handler, SQL queries, Redis commands

#### `internal/model/order.go`

```go
type Order struct {
    ID        string      `json:"id" db:"id"`
    UserID    string      `json:"user_id" db:"user_id" validate:"required"`
    Status    OrderStatus `json:"status" db:"status"`
    Items     []OrderItem `json:"items" validate:"required,min=1,dive"`
    Total     float64     `json:"total" db:"total"`
    CreatedAt time.Time   `json:"created_at" db:"created_at"`
    UpdatedAt time.Time   `json:"updated_at" db:"updated_at"`
}

type OrderItem struct {
    ProductID string  `json:"product_id" validate:"required"`
    Quantity  int     `json:"quantity" validate:"required,min=1"`
    Price     float64 `json:"price" validate:"required,gt=0"`
}

type OrderStatus string
const (
    StatusPending    OrderStatus = "PENDING"
    StatusProcessing OrderStatus = "PROCESSING"
    StatusProcessed  OrderStatus = "PROCESSED"
    StatusFailed     OrderStatus = "FAILED"
)
```

#### `internal/repository/order_repo.go`

- Use `github.com/jmoiron/sqlx` for database access
- Parameterized queries only (no string concatenation)
- Connection pool: `SetMaxOpenConns(25)`, `SetMaxIdleConns(5)`, `SetConnMaxLifetime(5m)`
- Schema migration via `github.com/golang-migrate/migrate/v4` (embed migration files)

#### Dockerfile (Multi-stage, Distroless)

```dockerfile
FROM golang:1.23-alpine AS builder
RUN apk add --no-cache ca-certificates git
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /server ./cmd/server

FROM gcr.io/distroless/static:nonroot
COPY --from=builder /server /server
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/server"]
```

#### `.dockerignore`
```
.git
*.md
tests/
coverage.out
```

---

### 3. Python Worker (`applications/worker/`)

#### Project Layout

```text
applications/worker/
├── Dockerfile
├── .dockerignore
├── pyproject.toml
├── src/
│   └── worker/
│       ├── __init__.py
│       ├── __main__.py
│       ├── config.py
│       ├── consumer.py
│       ├── processor.py
│       ├── db.py
│       └── telemetry.py
└── tests/
    ├── conftest.py
    ├── test_consumer.py
    └── test_processor.py
```

#### `pyproject.toml`

```toml
[project]
name = "atlas-worker"
version = "0.1.0"
requires-python = ">=3.12"
dependencies = [
    "pika>=1.3.2",
    "pymysql>=1.1.1",
    "sqlalchemy>=2.0",
    "redis>=5.0",
    "prometheus-client>=0.21",
    "opentelemetry-api>=1.28",
    "opentelemetry-sdk>=1.28",
    "opentelemetry-exporter-otlp>=1.28",
    "pydantic-settings>=2.6",
    "structlog>=24.4",
]

[project.optional-dependencies]
dev = ["pytest>=8.3", "pytest-cov>=6.0", "ruff>=0.8"]

[tool.ruff]
target-version = "py312"
line-length = 120
[tool.ruff.lint]
select = ["E", "F", "I", "N", "UP", "B", "A", "SIM", "TCH"]

[tool.pytest.ini_options]
testpaths = ["tests"]
```

#### `src/worker/config.py`

```python
from pydantic_settings import BaseSettings

class Settings(BaseSettings):
    mysql_dsn: str
    redis_url: str = "redis://redis:6379/0"
    redis_password: str
    rabbitmq_url: str = "amqp://atlas:guest@rabbitmq:5672/"
    queue_name: str = "order-created"
    dlq_name: str = "order-created.dlq"
    prefetch_count: int = 10
    max_retries: int = 3
    metrics_port: int = 8081
    log_level: str = "INFO"

    model_config = {"env_prefix": "WORKER_"}
```

#### `src/worker/__main__.py`

- Register `SIGTERM` and `SIGINT` handlers for graceful shutdown
- Drain in-flight messages before exiting (wait up to 30s)
- Start Prometheus metrics HTTP server on `metrics_port`
- Initialize structured logging (structlog with JSON renderer)
- Log `worker.started` and `worker.stopped` lifecycle events

#### `src/worker/consumer.py`

- `basic_qos(prefetch_count=10)` for backpressure control
- On message failure:
  1. Increment `x-retry-count` header
  2. If retries < max_retries: `basic_nack(requeue=True)` with exponential delay
  3. If retries >= max_retries: publish to DLQ, `basic_ack` original
- **Idempotency**: before processing, check Redis `SETNX order:{id}:processed` with 24h TTL

#### `src/worker/processor.py`

- Parse order JSON from message body
- Update order status in MySQL: `PENDING` → `PROCESSING` → `PROCESSED`
- Wrap in database transaction
- On success: log `order.processed` with order_id, duration
- On failure: set status to `FAILED`, log `order.failed` with error details

#### `src/worker/telemetry.py`

Prometheus metrics:
```python
messages_consumed_total      # Counter: status (success, error, dlq)
message_processing_seconds   # Histogram: operation
messages_in_flight           # Gauge
dlq_messages_total           # Counter
```

#### Dockerfile

```dockerfile
FROM python:3.12-slim AS builder
WORKDIR /app
COPY pyproject.toml ./
RUN pip install --no-cache-dir --prefix=/install .

FROM python:3.12-slim
RUN groupadd -r worker && useradd -r -g worker -s /sbin/nologin worker
COPY --from=builder /install /usr/local
COPY src/ /app/src/
WORKDIR /app
USER worker
EXPOSE 8081
ENTRYPOINT ["python", "-m", "worker"]
```

---

### 4. Nginx Frontend (`applications/frontend/`)

#### `nginx.conf`

```nginx
# Production-hardened Nginx configuration
worker_processes auto;
error_log /var/log/nginx/error.log warn;
pid /tmp/nginx.pid;  # Non-root compatible

events {
    worker_connections 1024;
}

http {
    include /etc/nginx/mime.types;
    default_type application/octet-stream;

    # Structured JSON access log
    log_format json_combined escape=json '{'
        '"time":"$time_iso8601",'
        '"remote_addr":"$remote_addr",'
        '"method":"$request_method",'
        '"uri":"$request_uri",'
        '"status":$status,'
        '"body_bytes_sent":$body_bytes_sent,'
        '"request_time":$request_time,'
        '"upstream_response_time":"$upstream_response_time",'
        '"user_agent":"$http_user_agent",'
        '"request_id":"$http_x_request_id"'
    '}';
    access_log /var/log/nginx/access.log json_combined;

    sendfile on;
    tcp_nopush on;
    keepalive_timeout 65;
    gzip on;
    gzip_types text/plain text/css application/json application/javascript;

    # Security headers
    add_header X-Content-Type-Options "nosniff" always;
    add_header X-Frame-Options "DENY" always;
    add_header X-XSS-Protection "1; mode=block" always;
    add_header Referrer-Policy "strict-origin-when-cross-origin" always;
    add_header Content-Security-Policy "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; font-src 'self' https://fonts.gstatic.com; connect-src 'self'" always;

    # Rate limiting
    limit_req_zone $binary_remote_addr zone=api:10m rate=100r/s;

    upstream orders_api {
        server orders-api:8080;
    }

    server {
        listen 80;
        server_name _;

        # Static frontend
        location / {
            root /usr/share/nginx/html;
            index index.html;
            try_files $uri $uri/ /index.html;
        }

        # API reverse proxy
        location /api/ {
            limit_req zone=api burst=20 nodelay;
            proxy_pass http://orders_api;
            proxy_set_header Host $host;
            proxy_set_header X-Real-IP $remote_addr;
            proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
            proxy_set_header X-Forwarded-Proto $scheme;
            proxy_set_header X-Request-ID $request_id;
            proxy_connect_timeout 5s;
            proxy_read_timeout 30s;
            proxy_next_upstream error timeout http_502 http_503;
        }

        # Health check for Nginx itself
        location /nginx-health {
            access_log off;
            return 200 "ok\n";
        }
    }
}
```

#### `html/index.html`

A functional dashboard (not a placeholder) that allows:
- Submitting new orders via form → `POST /api/v1/orders`
- Viewing order list with auto-refresh → `GET /api/v1/orders`
- Viewing individual order status → `GET /api/v1/orders/{id}`
- Health status panel → `GET /api/v1/healthz`
- Links to Prometheus UI (`/prometheus`) and RabbitMQ Management (`/rabbitmq`)

Use modern CSS (no framework), dark theme, responsive layout. Vanilla JavaScript fetch API.

#### Dockerfile

```dockerfile
FROM nginx:1.27-alpine
RUN chown -R nginx:nginx /var/cache/nginx /var/log/nginx && \
    touch /tmp/nginx.pid && chown nginx:nginx /tmp/nginx.pid
COPY nginx.conf /etc/nginx/nginx.conf
COPY html/ /usr/share/nginx/html/
USER nginx
EXPOSE 80
```

---

### 5. Database Schema (`scripts/init-db.sql`)

```sql
CREATE DATABASE IF NOT EXISTS atlas CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
USE atlas;

CREATE TABLE users (
    id         VARCHAR(36) PRIMARY KEY,
    email      VARCHAR(255) NOT NULL UNIQUE,
    name       VARCHAR(255) NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    INDEX idx_users_email (email)
) ENGINE=InnoDB;

CREATE TABLE orders (
    id         VARCHAR(36) PRIMARY KEY,
    user_id    VARCHAR(36) NOT NULL,
    status     ENUM('PENDING', 'PROCESSING', 'PROCESSED', 'FAILED') NOT NULL DEFAULT 'PENDING',
    total      DECIMAL(10, 2) NOT NULL DEFAULT 0.00,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    INDEX idx_orders_user_id (user_id),
    INDEX idx_orders_status (status),
    INDEX idx_orders_created_at (created_at)
) ENGINE=InnoDB;

CREATE TABLE order_items (
    id         VARCHAR(36) PRIMARY KEY,
    order_id   VARCHAR(36) NOT NULL,
    product_id VARCHAR(36) NOT NULL,
    quantity   INT UNSIGNED NOT NULL,
    price      DECIMAL(10, 2) NOT NULL,
    FOREIGN KEY (order_id) REFERENCES orders(id) ON DELETE CASCADE,
    INDEX idx_order_items_order_id (order_id)
) ENGINE=InnoDB;

CREATE TABLE job_status (
    id           VARCHAR(36) PRIMARY KEY,
    order_id     VARCHAR(36),
    job_type     VARCHAR(50) NOT NULL,
    status       ENUM('QUEUED', 'RUNNING', 'COMPLETED', 'FAILED', 'CANCELLED') NOT NULL DEFAULT 'QUEUED',
    worker_id    VARCHAR(255),
    started_at   TIMESTAMP NULL,
    completed_at TIMESTAMP NULL,
    error_msg    TEXT,
    created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (order_id) REFERENCES orders(id) ON DELETE SET NULL,
    INDEX idx_job_status_status (status),
    INDEX idx_job_status_order_id (order_id)
) ENGINE=InnoDB;

CREATE TABLE audit_events (
    id         BIGINT AUTO_INCREMENT PRIMARY KEY,
    entity_type VARCHAR(50) NOT NULL,
    entity_id   VARCHAR(36) NOT NULL,
    action      VARCHAR(50) NOT NULL,
    actor       VARCHAR(255) NOT NULL,
    payload     JSON,
    created_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_audit_entity (entity_type, entity_id),
    INDEX idx_audit_created_at (created_at)
) ENGINE=InnoDB;

-- Seed a test user
INSERT INTO users (id, email, name) VALUES
    ('00000000-0000-0000-0000-000000000001', 'dev@atlas.example.com', 'Atlas Developer');
```

---

### 6. Prometheus Configuration (`platform/monitoring/prometheus/prometheus.yml`)

```yaml
global:
  scrape_interval: 15s
  evaluation_interval: 15s
  external_labels:
    cluster: "local"
    environment: "dev"

scrape_configs:
  - job_name: "orders-api"
    metrics_path: /metrics
    static_configs:
      - targets: ["orders-api:8080"]
        labels:
          service: "orders-api"

  - job_name: "worker"
    metrics_path: /metrics
    static_configs:
      - targets: ["worker:8081"]
        labels:
          service: "worker"
```

---

### 7. Scripts

#### `scripts/bootstrap-local.sh`

```bash
#!/usr/bin/env bash
set -euo pipefail

# Verify required tools
for cmd in docker mise gcloud; do
    if ! command -v "$cmd" &>/dev/null; then
        echo "ERROR: $cmd is not installed" >&2
        exit 1
    fi
done

# Install mise tools
mise install

# Check Docker is running
if ! docker info &>/dev/null; then
    echo "ERROR: Docker daemon is not running" >&2
    exit 1
fi

# Create .env from example if it doesn't exist
if [[ ! -f .env ]]; then
    cp .env.example .env
    echo "Created .env from .env.example — review and update passwords"
fi

# Build and start
docker compose up --build -d

# Wait for health
echo "Waiting for services to be healthy..."
for i in {1..30}; do
    if curl -sf http://localhost/nginx-health &>/dev/null; then
        echo "✓ All services are healthy"
        echo "  Frontend:  http://localhost"
        echo "  API:       http://localhost/api/v1/orders"
        echo "  Prometheus: http://localhost:9090"
        echo "  RabbitMQ:  http://localhost:15672"
        exit 0
    fi
    sleep 2
done
echo "ERROR: Services did not become healthy in 60s" >&2
docker compose logs
exit 1
```

#### `scripts/health-check.py`

```python
#!/usr/bin/env python3
"""Deep health check for all Atlas services."""
import json
import socket
import sys
import urllib.request

checks = {
    "nginx":      ("http", "localhost", 80, "/nginx-health"),
    "orders-api": ("http", "localhost", 80, "/api/v1/healthz"),
    "readiness":  ("http", "localhost", 80, "/api/v1/readyz"),
    "prometheus": ("http", "localhost", 9090, "/-/healthy"),
    "rabbitmq":   ("http", "localhost", 15672, "/api/health/checks/alarms"),
    "mysql":      ("tcp", "localhost", 3306, None),
    "redis":      ("tcp", "localhost", 6379, None),
}

def check_http(host, port, path):
    url = f"http://{host}:{port}{path}"
    req = urllib.request.Request(url, headers={"User-Agent": "atlas-healthcheck"})
    with urllib.request.urlopen(req, timeout=5) as resp:
        return resp.status == 200

def check_tcp(host, port):
    with socket.create_connection((host, port), timeout=5):
        return True

results = {}
for name, (proto, host, port, path) in checks.items():
    try:
        if proto == "http":
            ok = check_http(host, port, path)
        else:
            ok = check_tcp(host, port)
        results[name] = "✓ healthy" if ok else "✗ unhealthy"
    except Exception as e:
        results[name] = f"✗ {e}"

print(json.dumps(results, indent=2))
sys.exit(0 if all("✓" in v for v in results.values()) else 1)
```

---

### 8. Project Root Files

#### [NEW] `.gitignore`
```
# Environment
.env
*.env.local

# Build artifacts
applications/orders-api/server
applications/orders-api/coverage.out

# Python
__pycache__/
*.pyc
.pytest_cache/
*.egg-info/
dist/
.ruff_cache/

# Terraform
.terraform/
*.tfstate
*.tfstate.backup
*.tfplan
.terraform.lock.hcl

# IDE
.idea/
.vscode/
*.swp

# OS
.DS_Store
Thumbs.db

# Kubernetes
kubeconfig
.kube/
```

#### [NEW] `.editorconfig`
```ini
root = true

[*]
charset = utf-8
end_of_line = lf
insert_final_newline = true
trim_trailing_whitespace = true
indent_style = space
indent_size = 2

[*.go]
indent_style = tab

[*.py]
indent_size = 4

[Makefile]
indent_style = tab
```

#### [NEW] `.pre-commit-config.yaml`
```yaml
repos:
  - repo: https://github.com/pre-commit/pre-commit-hooks
    rev: v5.0.0
    hooks:
      - id: trailing-whitespace
      - id: end-of-file-fixer
      - id: check-yaml
        args: [--allow-multiple-documents]
      - id: check-json
      - id: detect-private-key
      - id: check-added-large-files
        args: [--maxkb=1000]

  - repo: https://github.com/koalaman/shellcheck-precommit
    rev: v0.10.0
    hooks:
      - id: shellcheck

  - repo: https://github.com/hadolint/hadolint
    rev: v2.12.0
    hooks:
      - id: hadolint-docker

  - repo: https://github.com/astral-sh/ruff-pre-commit
    rev: v0.8.0
    hooks:
      - id: ruff
        args: [--fix]
      - id: ruff-format

  - repo: local
    hooks:
      - id: golangci-lint
        name: golangci-lint
        entry: bash -c 'cd applications/orders-api && golangci-lint run ./...'
        language: system
        files: '\.go$'
        pass_filenames: false

      - id: terraform-fmt
        name: terraform fmt
        entry: terraform fmt -check -recursive infrastructure/terraform
        language: system
        files: '\.tf$'
        pass_filenames: false
```

#### [NEW] `Makefile`
```makefile
.PHONY: help lint test test-int build push scan up down deploy-gcp tf-plan tf-apply teardown

GIT_SHA := $(shell git rev-parse --short HEAD 2>/dev/null || echo "dev")
GCP_PROJECT := $(shell gcloud config get-value project 2>/dev/null)
REGION := us-central1
REGISTRY := $(REGION)-docker.pkg.dev/$(GCP_PROJECT)/atlas

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

lint: ## Run all linters
	cd applications/orders-api && golangci-lint run ./...
	cd applications/worker && ruff check src/ tests/
	shellcheck scripts/*.sh
	find . -name Dockerfile -exec hadolint {} \;
	terraform -chdir=infrastructure/terraform fmt -check -recursive

test: ## Run all unit tests
	cd applications/orders-api && go test -race -coverprofile=coverage.out -covermode=atomic ./...
	cd applications/worker && python -m pytest tests/ -v --cov=src/worker --cov-fail-under=80

test-int: ## Run integration tests (requires Docker)
	cd applications/orders-api && go test -race -tags=integration ./tests/...

build: ## Build all Docker images
	docker build --build-arg VERSION=$(GIT_SHA) --build-arg COMMIT=$(GIT_SHA) -t atlas/orders-api:$(GIT_SHA) applications/orders-api/
	docker build -t atlas/worker:$(GIT_SHA) applications/worker/
	docker build -t atlas/frontend:$(GIT_SHA) applications/frontend/

push: build ## Build and push to Artifact Registry
	gcloud auth configure-docker $(REGION)-docker.pkg.dev --quiet
	docker tag atlas/orders-api:$(GIT_SHA) $(REGISTRY)/orders-api:$(GIT_SHA)
	docker tag atlas/worker:$(GIT_SHA) $(REGISTRY)/worker:$(GIT_SHA)
	docker tag atlas/frontend:$(GIT_SHA) $(REGISTRY)/frontend:$(GIT_SHA)
	docker push $(REGISTRY)/orders-api:$(GIT_SHA)
	docker push $(REGISTRY)/worker:$(GIT_SHA)
	docker push $(REGISTRY)/frontend:$(GIT_SHA)

scan: build ## Trivy scan all images
	trivy image --severity CRITICAL,HIGH --exit-code 1 atlas/orders-api:$(GIT_SHA)
	trivy image --severity CRITICAL,HIGH --exit-code 1 atlas/worker:$(GIT_SHA)
	trivy image --severity CRITICAL,HIGH --exit-code 1 atlas/frontend:$(GIT_SHA)

up: ## Start local dev environment
	docker compose up --build -d

down: ## Stop local dev environment
	docker compose down -v

deploy-gcp: ## Deploy to GKE
	gcloud container clusters get-credentials atlas-cluster --region $(REGION) --project $(GCP_PROJECT)
	cd kubernetes && kustomize edit set image \
		orders-api=$(REGISTRY)/orders-api:$(GIT_SHA) \
		worker=$(REGISTRY)/worker:$(GIT_SHA) \
		frontend=$(REGISTRY)/frontend:$(GIT_SHA)
	kustomize build kubernetes/overlays/gcp-dev | kubectl apply -f -
	kubectl rollout status deployment/orders-api -n atlas --timeout=120s
	kubectl rollout status deployment/worker -n atlas --timeout=120s

tf-plan: ## Terraform plan
	terraform -chdir=infrastructure/terraform plan -out=tfplan

tf-apply: ## Terraform apply
	terraform -chdir=infrastructure/terraform apply tfplan

teardown: ## Destroy all GCP resources (CAREFUL!)
	@echo "⚠️  This will destroy ALL Atlas infrastructure"
	@read -p "Type 'destroy' to confirm: " confirm && [ "$$confirm" = "destroy" ] || exit 1
	terraform -chdir=infrastructure/terraform destroy -auto-approve
```

---

## Success Criteria

Phase 1 is complete when ALL of the following pass:

1. `mise install` installs all tools without errors
2. `make up` starts all services; `scripts/health-check.py` returns all green
3. `curl -X POST localhost/api/v1/orders -H 'Content-Type: application/json' -d '{"user_id":"00000000-0000-0000-0000-000000000001","items":[{"product_id":"prod-1","quantity":2,"price":29.99}]}'` returns `201`
4. `curl localhost/api/v1/orders` returns the created order with status `PROCESSED` (worker consumed it)
5. `curl localhost:9090/api/v1/query?query=http_requests_total` returns Prometheus data
6. `make lint` passes with zero warnings
7. `make test` passes with ≥80% coverage
8. `make build` produces images; `make scan` passes Trivy
9. Dashboard at `http://localhost` renders correctly, submits orders, shows status

## Anti-Patterns to Avoid

- ❌ Using `fmt.Println` instead of structured `slog`
- ❌ Hardcoded connection strings — always use environment variables via config struct
- ❌ `FROM golang:latest` — always pin exact versions
- ❌ Running containers as root
- ❌ Raw SQL string concatenation — use parameterized queries
- ❌ Ignoring RabbitMQ publisher confirms — messages can be silently lost
- ❌ No circuit breaker on Redis — a Redis outage should not crash the API
- ❌ Missing `.dockerignore` — bloated images with test files and git history
- ❌ `docker compose restart: always` — use `unless-stopped` to respect manual stops
- ❌ Storing passwords in `docker-compose.yml` — use `.env` file excluded from Git
