---
name: check-api-compatibility
description: >-
  Use this skill before merging any OpenAPI or Go HTTP DTO change to verify
  /api/v1 backward compatibility for installed Flutter mobile apps.
---

# Check API Backward Compatibility

## Procedure
1. Compare proposed `tevvit-backend/contracts/openapi/openapi.v1.yaml` against the baseline on `main`.
2. Verify ZERO breaking changes:
   - No removed or renamed response fields.
   - No changed field types or tightened nullability.
   - No newly required request parameters or body properties.
   - No incompatible state-transition semantics.
3. Confirm new enum values are documented so web and Flutter clients handle unknown values gracefully.
4. Update the compatibility matrix in `docs/architecture/API_VERSIONING.md` if minimum mobile versions change.
