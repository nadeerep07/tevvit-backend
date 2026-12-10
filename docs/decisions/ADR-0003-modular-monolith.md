# ADR-0003: Modular Monolith Backend Architecture

- **Decision ID**: ADR-0003
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit must deliver a production-grade SaaS platform to its first UAE client within 10 days while remaining maintainable and scalable for future multi-tenant growth.

## Options Considered
1. **Modular Monolith** (single Go codebase, separate `api`/`worker`/`migrate` binaries, strict internal module boundaries)
2. Microservices (separate services + message broker + Kubernetes)
3. Unstructured CRUD monolith

## Selected Decision
Adopt an **API-first, feature-first Modular Monolith**.

## Justification
- Atomic SQL transactions across work orders, sequences, quotations, and outbox jobs without distributed sagas.
- Dramatically lower infrastructure cost, operational burden, and delivery risk in Phase 1.
- Clean module boundaries (`backend/internal/modules/*`) allow extracting services later if real scale demands it.

## Consequences
- All backend teams work in `backend/` with clear module ownership boundaries.

## Risks
- Accidental tight coupling between modules; mitigated via architectural reviews and prohibiting cross-module internal repository imports.

## Follow-Up Requirements
- Enforce module boundaries in code reviews and CI lint rules.
