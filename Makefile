.PHONY: help deps lint test test-int build push scan up down deploy-gcp tf-plan tf-apply teardown

GIT_SHA := $(shell git rev-parse --short HEAD 2>/dev/null || echo "dev")
GCP_PROJECT := $(shell gcloud config get-value project 2>/dev/null)
REGION := us-central1
REGISTRY := $(REGION)-docker.pkg.dev/$(GCP_PROJECT)/atlas

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

deps: ## Install local development dependencies
	python -m venv applications/worker/.venv
	applications/worker/.venv/bin/pip install -e 'applications/worker[dev]'

lint: ## Run all linters
	cd applications/orders-api && golangci-lint run ./...
	cd applications/worker && .venv/bin/ruff check src/ tests/
	shellcheck scripts/*.sh infrastructure/scripts/*.sh
	find . -name Dockerfile -print0 | xargs -0 hadolint
	@if [ -d infrastructure/terraform ]; then terraform -chdir=infrastructure/terraform fmt -check -recursive; fi

test: ## Run all unit tests
	cd applications/orders-api && go test -race ./...
	cd applications/orders-api && go test -race -coverpkg=./internal/service,./internal/handler -coverprofile=coverage.out -covermode=atomic ./tests
	cd applications/orders-api && go tool cover -func=coverage.out | awk '/^total:/ {gsub("%", "", $$3); if ($$3 < 80) {print "Go core coverage " $$3 "% is below 80%"; exit 1}}'
	cd applications/worker && .venv/bin/python -m pytest tests/ -v --cov=src/worker --cov-fail-under=80

test-int: ## Run integration tests (requires Docker)
	cd applications/orders-api && go test -v -race -tags=integration ./tests/...

build: ## Build all Docker images
	docker build --pull --build-arg VERSION=$(GIT_SHA) --build-arg COMMIT=$(GIT_SHA) -t atlas/orders-api:$(GIT_SHA) applications/orders-api/
	docker build --pull -t atlas/worker:$(GIT_SHA) applications/worker/
	docker build --pull -t atlas/frontend:$(GIT_SHA) applications/frontend/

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

deploy-gcp: ## Deploy to GKE (Phase 3 required)
	@test -d kubernetes/overlays/gcp-dev || { \
		echo "ERROR: Phase 3 Kubernetes manifests are not present (expected kubernetes/overlays/gcp-dev)." >&2; \
		echo "Phases 1-2 provision GCP infrastructure only; complete Phase 3 before running deploy-gcp." >&2; \
		exit 1; \
	}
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
