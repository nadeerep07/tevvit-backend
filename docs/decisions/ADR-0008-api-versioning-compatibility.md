# ADR-0008: URI-Versioned REST API (`/api/v1`) & Backward Compatibility

- **Decision ID**: ADR-0008
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Installed Flutter Android and iOS builds cannot update instantaneously when the Go backend deploys. Breaking wire formats would lock out active shop staff.

## Options Considered
1. **URI Major Versioning (`/api/v1`)** with strict additive-only rules + transport adapters over shared use cases
2. Header-based versioning (`Accept: application/vnd.tevvit.v1+json`)
3. Unversioned GraphQL / REST

## Selected Decision
Adopt **URI major versioning (`/api/v1`)** with backward-compatible evolution and expand-and-contract database migrations.

## Justification
- Explicit, debuggable in logs/Nginx/CDN, easy to enforce with automated OpenAPI diff checks in CI.

## Consequences
- Clients must ignore unknown JSON fields and tolerate future enum values.

## Risks
- Accidental breaking changes in Go DTOs; mitigated by OpenAPI contract tests in CI.

## Follow-Up Requirements
- Maintain compatibility matrix in [`API_VERSIONING.md`](../architecture/API_VERSIONING.md).
