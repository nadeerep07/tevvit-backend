---
trigger: model_decision
description: Enforce /api/v1 OpenAPI contract alignment and mobile backward compatibility whenever adding or modifying API endpoints, DTOs, or contracts.
---

# Tevvit API Contract Compatibility Rule
- `tevvit-backend/contracts/openapi/openapi.v1.yaml` is the single source of truth; never invent undocumented response shapes.
- Never make breaking changes inside `/api/v1` (no removing/renaming fields, changing field types, or making optional request fields required).
- Use standard error envelopes (`error.code`, `error.message`, `error.request_id`), `Idempotency-Key` on mutating creations, and explicit state-transition endpoints (never generic status PATCH).
- Ensure web and Flutter clients tolerate unknown JSON fields and unknown enum values.
