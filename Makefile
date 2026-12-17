.PHONY: help up down down-v logs ps migrate-up migrate-status psql seed run-api run-worker check fmt vet test build curl-demo integration web-dev web-build web-check

# Defaults match .env.example / docker-compose.yml. Override on the command
# line or via .env, e.g. `make up POSTGRES_PORT=5433 REDIS_PORT=6380` when the
# default host ports are already taken by a local Postgres/Redis.
POSTGRES_USER ?= paywave
POSTGRES_DB   ?= paywave
POSTGRES_PORT ?= 5432
REDIS_PORT    ?= 6379
export POSTGRES_USER POSTGRES_DB POSTGRES_PORT REDIS_PORT

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-16s %s\n", $$1, $$2}'

up: ## Start PostgreSQL + Redis (waits for healthchecks)
	docker compose up -d --wait

down: ## Stop PostgreSQL + Redis (volumes kept; `down-v` to wipe data)
	docker compose down

down-v: ## Stop and DELETE all local data volumes
	docker compose down -v

logs: ## Tail container logs
	docker compose logs -f

ps: ## Show container status
	docker compose ps

migrate-up: ## Apply SQL migrations inside the Postgres container (in order)
	docker compose exec -T postgres psql -U $(POSTGRES_USER) -d $(POSTGRES_DB) -v ON_ERROR_STOP=1 -f /migrations/001_init_schema.sql && \
	docker compose exec -T postgres psql -U $(POSTGRES_USER) -d $(POSTGRES_DB) -v ON_ERROR_STOP=1 -f /migrations/002_fees.sql && \
	docker compose exec -T postgres psql -U $(POSTGRES_USER) -d $(POSTGRES_DB) -v ON_ERROR_STOP=1 -f /migrations/003_card_channels.sql && \
	docker compose exec -T postgres psql -U $(POSTGRES_USER) -d $(POSTGRES_DB) -v ON_ERROR_STOP=1 -f /migrations/004_refunds.sql

migrate-status: ## List tables created by the migration
	docker compose exec -T postgres psql -U $(POSTGRES_USER) -d $(POSTGRES_DB) -c "\dt"

psql: ## Open a psql shell in the Postgres container
	docker compose exec postgres psql -U $(POSTGRES_USER) -d $(POSTGRES_DB)

# --- Go app targets ---

seed: ## Create a test merchant + sk_test_ key (extra flags via SEED_ARGS)
	go run ./cmd/seed $(SEED_ARGS)

run-api: ## Run the HTTP API on HTTP_ADDR (default :8080)
	go run ./cmd/api

run-worker: ## Run the asynq webhook dispatcher worker
	go run ./cmd/worker

check: fmt vet test build ## Full verification gate (from AGENTS.md)

fmt: ## Fail if any Go file is unformatted
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then echo "unformatted files:"; echo "$$unformatted"; exit 1; fi

vet: ## go vet ./...
	go vet ./...

test: ## go test ./...
	go test ./...

build: ## go build ./... (output discarded; use `go build -o bin/api ./cmd/api` for a binary)
	go build ./...

integration: ## Self-contained end-to-end test (API+worker+receiver on a throwaway DB)
	python3 test/integration/run_e2e.py

curl-demo: ## Curl walkthrough against a running API (needs PAYWAVE_API_KEY)
	sh scripts/curl_demo.sh

# --- Frontend (Next.js merchant dashboard in frontend/) ---

web-dev: ## Run the merchant dashboard dev server (http://localhost:3000)
	cd frontend && npm run dev

web-build: ## Production-build the merchant dashboard
	cd frontend && npm run build

web-check: ## Frontend verification gate: lint + typecheck + production build
	cd frontend && npm run lint && npm run typecheck && npm run build
