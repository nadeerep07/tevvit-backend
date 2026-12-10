---
name: run-security-review
description: >-
  Use this skill when performing a security, tenant isolation, auth, or webhook
  review on Tevvit code changes.
---

# Run a Tevvit Security Review

## Procedure
1. Read `docs/security/SECURITY.md`, `docs/security/THREAT_MODEL.md`, and `docs/security/TENANT_ISOLATION_TESTS.md`.
2. Audit tenant boundaries: verify zero raw `*pgxpool.Pool` usage in tenant repos, strict `SET LOCAL search_path`, and zero client-trusted `organization_id` or roles.
3. Audit auth & sessions: Argon2id, 15m JWT, rotating refresh tokens with reuse detection, HttpOnly+CSRF on web, `flutter_secure_storage` on mobile.
4. Audit webhooks & storage: constant-time `X-Hub-Signature-256`, deduplication, private S3 tenant-prefixed presigned URLs.
5. Run `govulncheck ./...` (where installed), secret scanning, and tenant isolation tests; document findings under `docs/handoffs/`.
