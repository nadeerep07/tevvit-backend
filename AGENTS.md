---
description: Canonical agent instructions for the independent tevvit-backend Git repository.
---

# Tevvit Backend Repository (`tevvit-backend/AGENTS.md`)

`tevvit-backend` is an independent Git repository and the **canonical source of truth** for:
- Go modular monolith (`cmd/api`, `cmd/worker`, `cmd/migrate`, `internal/`)
- PostgreSQL schema-per-tenant migrations (`migrations/platform/`, `migrations/tenant/`)
- Authoritative OpenAPI v1 contracts (`contracts/openapi/openapi.v1.yaml`)
- Production AWS EC2 deployment orchestration (`infrastructure/deploy/`)
- Canonical cross-project documentation and ADRs (`docs/`)

## Rules
- Follow `docs/engineering/GO_STANDARDS.md` and `docs/architecture/TENANT_ISOLATION.md`.
- Keep `domain/` pure Go (zero HTTP/SQL/AWS/Meta imports).
- All tenant DB queries must run through `internal/platform/tenant` transaction-local `SET LOCAL search_path`.
- Run `make lint && make test && make build` before committing.
- After editing `docs/`, sync to the parent workspace with `../scripts/sync-workspace-docs.sh`.
