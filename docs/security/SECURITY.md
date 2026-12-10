# Security Standards — Tevvit Platform

Tevvit follows OWASP ASVS / Top 10 security practices tailored to a commercial multi-tenant SaaS platform:

1. **Tenant Boundary Enforcement**: All tenant operations execute inside transaction-scoped `SET LOCAL search_path` with validated immutable schema names, least-privilege DB roles, and tenant-prefixed private S3 keys.
2. **Authentication & Sessions**: Argon2id password hashing, 15-minute JWTs, rotating revocable server-side refresh tokens with reuse detection, HttpOnly/Secure cookies + CSRF protection on web, `flutter_secure_storage` on mobile, mandatory MFA for Super Admin.
3. **Input Validation & Parameterized Queries**: Strict schema validation at transport boundaries, `pgx`/`sqlc` parameterized queries only, request body size caps (e.g., 1MB JSON), and MIME/magic-byte verification for uploads.
4. **Rate Limiting & Abuse Protection**: Strict IP + account rate limits on `/auth/login`, `/auth/refresh`, `/auth/reset-password`, and webhook endpoints.
5. **Webhook Cryptographic Verification**: Constant-time HMAC-SHA256 verification of `X-Hub-Signature-256` on every Meta WhatsApp webhook before parsing payload.
6. **HTTP Security Headers**: `Strict-Transport-Security`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, strict `Content-Security-Policy`, restrictive CORS allowlist (never `*` with credentials).
7. **Sensitive Log Redaction**: Never log passwords, refresh tokens, JWTs, WhatsApp tokens, AWS keys, or presigned S3 URLs.
8. **Continuous Scanning**: `govulncheck`, `pnpm audit`, and Git secret scanning in CI.
