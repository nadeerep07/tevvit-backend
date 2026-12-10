---
name: modify-api-endpoint
description: >-
  Use this skill when adding or updating a REST endpoint in
  tevvit-backend/contracts/openapi/openapi.v1.yaml and aligning backend/frontend consumers.
---

# Add or Modify an API Endpoint (`/api/v1`)

## Procedure
1. Read `docs/architecture/API.md` and `docs/architecture/API_VERSIONING.md`.
2. Update `tevvit-backend/contracts/openapi/openapi.v1.yaml` first with request/response schemas, standard error envelope, auth scope, pagination, and `Idempotency-Key` where mutating.
3. Confirm the change is strictly backward-compatible within `/api/v1` (run `check-api-compatibility`).
4. Update typed web client in `tevvit-web/packages/api-client/` and notify `backend-engineer`, `shop-web-engineer`, `super-admin-engineer`, and `flutter-engineer`.
5. Validate OpenAPI YAML syntax and execute contract tests before merging.
