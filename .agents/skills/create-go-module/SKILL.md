---
name: create-go-module
description: >-
  Use this skill when creating a new Go business module under
  tevvit-backend/internal/modules/ following Tevvit Clean Architecture and tenant safety standards.
---

# Create a Go Business Module

## Procedure
1. Review `docs/engineering/GO_STANDARDS.md` and `docs/architecture/ARCHITECTURE.md`.
2. Decide complexity:
   - Simple module (e.g., `health`, `appconfig`): flat package under `tevvit-backend/internal/modules/<name>/`.
   - Complex domain module: create `domain/`, `application/`, `tevvit-backend/infrastructure/`, `transport/`.
3. Keep `domain/` pure Go (no `net/http`, `pgx`, AWS, or Meta imports). Define small consumer-side repository interfaces only where needed.
4. For tenant-scoped modules, require `tenant.Runner` / `pgx.Tx` from `tenant.WithTenantTx` — never inject raw `*pgxpool.Pool`.
5. Wire dependencies via explicit constructor injection in `tevvit-backend/cmd/api/main.go`.
6. Write unit tests for domain invariants and `httptest` tests for handlers, then run `cd backend && go vet ./... && go test -race ./...`.
