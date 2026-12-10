# Tevvit Backend (`tevvit-backend`)

Authoritative centralized Go modular monolith, PostgreSQL schema-per-tenant migrations, OpenAPI v1 contracts, production deployment orchestration (`infrastructure/deploy/`), and canonical cross-project documentation (`docs/`).

## Quick Start

```bash
cp .env.example .env
make up          # Starts shared PostgreSQL 17, MinIO, Mailpit
make migrate-up
make api         # http://localhost:8080/healthz
make worker      # separate terminal
```

## Verification

```bash
make lint
make test
make build
```

## Canonical Ownership
- **API Contracts**: `contracts/openapi/openapi.v1.yaml` (single source of truth for `tevvit-web` and `tevvit-mobile`)
- **Production Orchestration**: `infrastructure/deploy/docker-compose.prod.yml` & `infrastructure/nginx/tevvit.conf.template`
- **Cross-Project Docs & ADRs**: `docs/` (synced to parent workspace via `../scripts/sync-workspace-docs.sh`)
