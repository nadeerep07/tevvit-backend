---
trigger: model_decision
description: Apply Tevvit project-wide engineering standards (SOLID, Clean Architecture, fail-fast config, idempotency, observability) whenever implementing or reviewing code.
---

# Tevvit Engineering Standards Rule
- Follow `docs/engineering/CODING_STANDARDS.md`: pragmatic SOLID, Clean Architecture, KISS, YAGNI.
- Enforce all business rules, state transitions, permissions, and entitlements on the Go backend.
- Store money in integer minor units + ISO 4217 currency code; never use floating-point math.
- Store timestamps in UTC (`TIMESTAMPTZ`) and render in organization timezone on clients.
- Emit structured logs (`slog`) with `request_id` and `organization_id`; redact all secrets and presigned URLs.
