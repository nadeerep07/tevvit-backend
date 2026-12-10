.PHONY: help up down api worker test lint migrate-up build

help:
	@echo "Tevvit Backend (tevvit-backend) — Common Commands"
	@echo "  make up          Start shared local Postgres 17, MinIO, Mailpit"
	@echo "  make down        Stop local Docker services"
	@echo "  make api         Run Go API server (port 8080)"
	@echo "  make worker      Run Go background worker"
	@echo "  make migrate-up  Run platform & tenant migrations"
	@echo "  make lint        Run gofmt check and go vet"
	@echo "  make test        Run Go tests with race detector"
	@echo "  make build       Compile api, worker, and migrate binaries"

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

build:
	go build -o bin/api ./cmd/api
	go build -o bin/worker ./cmd/worker
	go build -o bin/migrate ./cmd/migrate
