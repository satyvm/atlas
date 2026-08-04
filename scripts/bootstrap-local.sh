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

if [[ ! -x applications/worker/.venv/bin/pytest ]]; then
    python -m venv applications/worker/.venv
    applications/worker/.venv/bin/pip install -e 'applications/worker[dev]'
fi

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
for _ in {1..30}; do
    if curl -sf http://localhost/nginx-health &>/dev/null; then
        echo "✓ All services are healthy"
        echo "  Frontend:   http://localhost"
        echo "  API:        http://localhost/api/v1/orders"
        echo "  Prometheus: http://localhost:9090"
        echo "  RabbitMQ:   http://localhost:15672"
        exit 0
    fi
    sleep 2
done
echo "ERROR: Services did not become healthy in 60s" >&2
docker compose logs
exit 1
