.PHONY: help up down dev-up dev-down dev-status bootstrap-admin cleanup-qa-orgs api worker test test-integration lint migrate-up build

help:
	@echo "Tevvit Backend (tevvit-backend) — Common Commands"
	@echo "  make dev-up           Start Postgres 17, run migrations, start persistent API (:8080) & Worker"
	@echo "  make dev-down         Stop local API, Worker, and Postgres (preserves data volume)"
	@echo "  make dev-status       Check Postgres, API, Worker, /healthz, and /readyz status"
	@echo "  make bootstrap-admin  Create/update local dev Super Admin (requires APP_ENV=local & env vars)"
	@echo "  make up               Start Docker services (Postgres 17, MinIO, Mailpit)"
	@echo "  make down             Stop Docker services"
	@echo "  make api              Run Go API server in foreground (port 8080)"
	@echo "  make worker           Run Go background worker in foreground"
	@echo "  make migrate-up       Run platform & tenant migrations"
	@echo "  make lint             Run gofmt check and go vet"
	@echo "  make test             Run Go unit tests with race detector"
	@echo "  make test-integration Run live PostgreSQL 17 integration suite (local Docker)"
	@echo "  make cleanup-qa-orgs  Remove only disposable QA orgs (phaseb-%/b2-qa-%) from local dev DB"
	@echo "  make build            Compile api, worker, migrate, bootstrap-admin, and whatsapp-poc binaries"

dev-up:
	./scripts/dev-up.sh

dev-down:
	./scripts/dev-down.sh

dev-status:
	./scripts/dev-status.sh

bootstrap-admin:
	go run ./cmd/bootstrap-admin

up:
	docker compose up -d

down:
	docker compose down

api:
	go run ./cmd/api

worker:
	go run ./cmd/worker

migrate-up:
	go run ./cmd/migrate up

lint:
	test -z "$$(gofmt -l .)" && go vet ./...

test:
	go test -race -v ./...

test-integration:
	./scripts/test-postgres-integration.sh

cleanup-qa-orgs:
	./scripts/cleanup-qa-orgs.sh

build:
	go build -o bin/api ./cmd/api
	go build -o bin/worker ./cmd/worker
	go build -o bin/migrate ./cmd/migrate
	go build -o bin/bootstrap-admin ./cmd/bootstrap-admin
	go build -o bin/whatsapp-poc ./cmd/whatsapp-poc
