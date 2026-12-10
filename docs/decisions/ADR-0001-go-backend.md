# ADR-0001: Go as Centralized Backend Language

- **Decision ID**: ADR-0001
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit requires a single authoritative backend serving Shop Web, Super Admin, Flutter Android/iOS, and Meta WhatsApp webhooks with strict concurrency control, low cloud hosting cost, and long-term maintainability.

## Options Considered
1. **Go (stdlib + Chi + pgx + sqlc + River)**
2. Node.js / TypeScript (NestJS / Fastify)
3. Python (FastAPI / Django)

## Selected Decision
Use **Go** for the centralized backend (`cmd/api`, `cmd/worker`, `cmd/migrate`).

## Justification
- Single compiled static binary with minimal memory footprint on cost-conscious EC2 instances.
- First-class concurrency, explicit error handling, strong typing, and fast CI test execution with built-in race detector (`go test -race`).
- Mature PostgreSQL ecosystem (`pgx`, `sqlc`, `goose`, `river`).

## Consequences
- Backend and frontend use different languages, bridged cleanly via `contracts/openapi/openapi.v1.yaml`.

## Risks
- Over-engineering Go with Java-style abstraction layers; mitigated via [`GO_STANDARDS.md`](../engineering/GO_STANDARDS.md).

## Follow-Up Requirements
- Pin Go version and dependency versions in `backend/go.mod` and enforce `gofmt`, `go vet`, `golangci-lint`, `govulncheck` in CI.
