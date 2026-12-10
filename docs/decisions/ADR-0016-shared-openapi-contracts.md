# ADR-0016: Shared OpenAPI v1 Contract as Single Source of Truth

- **Decision ID**: ADR-0016
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Multiple parallel agents and applications (Go backend, Shop Web, Super Admin, Flutter mobile) are developed concurrently. Without a single contract, payloads and error shapes will diverge.

## Options Considered
1. **Contract-first OpenAPI 3.1 (`contracts/openapi/openapi.v1.yaml`)** owned by the API Contract Engineer
2. Code-first Swagger annotations generated only after backend completion

## Selected Decision
Maintain **`contracts/openapi/openapi.v1.yaml`** as the authoritative API contract before and during implementation, generating/aligning typed web and Flutter clients and running contract checks in CI.

## Justification
- Unblocks Shop Web, Super Admin, and Flutter engineers in Wave 2 against verified mock shapes while the Go backend implements the endpoints.

## Consequences
- No agent may invent undocumented API response shapes or silently alter existing v1 schemas.

## Risks
- Drift between OpenAPI YAML and Go handlers; mitigated by CI OpenAPI validation and contract regression tests.

## Follow-Up Requirements
- Add OpenAPI lint and breaking-change check to `.github/workflows/`.
