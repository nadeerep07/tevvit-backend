# Independent Security Audit Report — Task T-401

| Field | Value |
| :--- | :--- |
| **Task ID** | `T-401` — Independent Security Audit (Tenant Isolation, Auth/Sessions/CSRF/RBAC, Public Tracking Portal, External Integrations) |
| **Auditor Agent** | `qa-engineer` (Independent Read-Only Security & QA Audit) |
| **Date** | `2026-12-11` |
| **Scope Audited** | `tevvit-backend/internal/platform/tenant/`, `internal/platform/postgres/`, `internal/modules/auth/`, `internal/modules/tracking/`, `internal/platform/integrations/{whatsapp,media}/`, `internal/platform/httpserver/server.go` |
| **Overall Verdict** | **CONDITIONAL PASS (Code Controls Verified; Production Hardening & Live Gates Open)** — Zero critical tenant-isolation or crypto flaws found; **1 High** (Super Admin TOTP MFA per ADR-0010), **2 Medium** (auth login/refresh rate limiting; distributed/bounded `PublicRateLimiter` + trusted proxy `X-Forwarded-For`), and **2 Low** hardening items tracked before production launch. |

---

## 1. Security Control Verification Matrix

| Domain | Verdict | Verified Controls & Citations | Open Hardening Gaps |
| :--- | :---: | :--- | :--- |
| **1. Tenant Isolation** | **PASS** | `ValidateSchemaName` (`^tenant_[a-f0-9]{8,16}$`), `WithTenantTx` (`SET LOCAL search_path`), zero session-level `SET search_path`, `QueryExecModeSimpleProtocol` (ADR-0007), server-side `SchemaResolver` only | Live PostgreSQL multi-tenant integration test pending networked DB run |
| **2. Auth, Sessions, CSRF & RBAC** | **PARTIAL** | Argon2id (OWASP 64MiB/3/2), strict HS256 JWT (`alg`/`typ`/`iss`/`exp`), `SELECT ... FOR UPDATE` refresh rotation + atomic token-family revocation, double-submit CSRF (`ConstantTimeCompare`), `shop` vs `platform_admin` audience isolation, strict CORS allowlist | **HIGH**: Super Admin TOTP MFA (ADR-0010) not yet implemented. **MEDIUM**: No rate limiting on `/auth/login` & `/auth/refresh`. **LOW**: `work-orders/{id}/transitions` & `tracking-link` routes check read perm (`PermWorkOrdersReadAll`). |
| **3. Public Tracking Portal** | **PASS** *(with Medium hardening)* | 256-bit `crypto/rand` tokens, SHA-256 hash-only storage, HMAC-SHA256 version-bound `approval_nonce` (`ConstantTimeCompare`), `POST`-only decision, `Cache-Control: no-store`, uniform `404`, zero PII/staff notes | **MEDIUM**: `PublicRateLimiter` is in-memory per-process without map eviction and trusts leftmost `X-Forwarded-For` without trusted-proxy CIDR check. |
| **4. External Integrations (WhatsApp & Cloudinary)** | **PASS** *(live creds pending)* | Raw-body `X-Hub-Signature-256` (`hmac.Equal`), constant-time GET challenge verify, free-text/media structurally discarded, idempotent sender+version check; Cloudinary `APISecret` never exposed/redacted, work-order photos strictly `type=authenticated`, non-PII hashed paths, MIME/10MiB policy | WhatsApp webhook HTTP endpoint not yet mounted in `httpserver/server.go`; live Meta & Cloudinary credential verification pending. |

---

## 2. Detailed Domain Findings & File:Line Citations

### 2.1 Tenant Isolation — **`PASS`**

- **Immutable Internal Schema Generation & Validation**:
  - `internal/platform/tenant/tenant.go:24,40-58`: `schemaNamePattern` strictly enforces `^tenant_[a-f0-9]{8,16}$`. `GenerateSchemaName()` derives 6 bytes from `crypto/rand` (never user input or org slugs).
- **Transaction-Scoped `SET LOCAL search_path` Only**:
  - `internal/platform/tenant/tenant.go:70-76`: `BuildSetLocalSearchPathSQL()` validates via `ValidateSchemaName()` before formatting `SET LOCAL search_path TO "<schema>", pg_catalog`.
  - `internal/platform/tenant/tx.go:44-105`: `WithTenantTx()` and `WithSchemaTx()` begin a transaction, execute `SET LOCAL search_path`, run the callback, and commit or roll back cleanly.
  - **Repository-wide grep verification**: Zero occurrences of session-level `SET search_path` anywhere under `internal/` or `cmd/`.
- **Cross-Schema Prepared Statement Prevention (ADR-0007)**:
  - `internal/platform/tenant/postgres.go:88-102,107-146`: `ParsePostgresConfig()` unconditionally sets `connCfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol`, preventing cached prepared statement OIDs from leaking across tenant schemas on pooled connections.
- **Zero Client-Supplied Schema Names**:
  - `internal/platform/postgres/schema_resolver.go:33-57`: `SchemaResolver.ResolveSchema()` resolves `schema_name` strictly from `platform.organizations` by server-verified `organizationID` and re-validates via `tenant.ValidateSchemaName()`.
  - `internal/platform/postgres/tenant_repos.go:50-79`: Every tenant repository (`CustomerRepo`, `ServiceCategoryRepo`, `WorkOrderRepo`, `InspectionRepo`, `QuotationRepo`, `HandoverRepo`, `PaymentRepo`, `TrackingRepo`) executes queries inside `withTenantTx(...)` → `tenant.WithTenantTx(...)`.

---

### 2.2 Auth, Sessions, CSRF & RBAC — **`PARTIAL` (Core Controls Strong; TOTP MFA & Login Rate Limit Open)**

- **Verified Passing Controls**:
  - **Password Hashing (`internal/modules/auth/security/argon2.go:25-33,62-119`)**: OWASP Argon2id defaults (`64 MiB`, `3` iterations, `2` threads, `16B` salt, `32B` key) with `subtle.ConstantTimeCompare`.
  - **Strict HS256 JWT (`internal/modules/auth/security/jwt.go:112-170`)**: Enforces `hdr.Alg == "HS256"` and `hdr.Typ == "JWT"` (`line 127`, preventing `alg: none` and asymmetric confusion), verifies HMAC via `hmac.Equal` (`line 136`), validates `iss`, `sub`, `sid`, `aud`, `role`, and `exp`.
  - **Atomic Refresh Rotation & Reuse Detection (`internal/platform/postgres/platform_repos.go:557-625`, `internal/modules/auth/application/service.go:204-289`)**: `SessionRepo.Rotate()` acquires `SELECT token_family_id, rotated_at, revoked_at FROM platform.sessions WHERE id = $1 FOR UPDATE` (`lines 574-578`). Replay of any rotated or revoked token atomically revokes the entire `token_family_id` (`lines 589-604`) and returns `ErrRefreshTokenReused`.
  - **Double-Submit CSRF (`internal/modules/auth/transport/middleware.go:106-137`, `internal/modules/auth/transport/http.go:98-103,195-213`)**: Enforced on state-changing cookie-authenticated requests and cookie-based `/auth/refresh` using `subtle.ConstantTimeCompare`. Refresh cookie is `HttpOnly`, `SameSite=Lax`, scoped to `Path: "/api/v1/auth"`.
  - **Audience & RBAC Separation (`internal/modules/auth/transport/middleware.go:69-102`, `internal/platform/httpserver/server.go:181-248`)**: Strict `shop` vs `platform_admin` audience enforcement; `ResolveAudienceAndRole` (`service.go:371-405`) verifies `user.IsPlatformAdmin` for `platform_admin` and active org membership for `shop`.
  - **CORS & Security Headers (`internal/platform/httpserver/server.go:272-304,453-460`)**: Explicit origin allowlist rejecting `"*"` with credentials; sets `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: strict-origin-when-cross-origin`.
- **Open Security Hardening Gaps**:
  - **HIGH (`internal/modules/auth/application/service.go:116-200,378-383`)**: **Super Admin TOTP MFA (ADR-0010) is not yet implemented**. `AudiencePlatformAdmin` logins currently succeed with email + password only. Must be implemented before production Super Admin exposure.
  - **MEDIUM (`internal/platform/httpserver/server.go:201-202`)**: `POST /api/v1/auth/login` and `POST /api/v1/auth/refresh` have **no brute-force / credential-stuffing rate limiter** or lockout policy.
  - **LOW (`internal/platform/httpserver/server.go:230,236-237`)**: State-mutating routes `POST /api/v1/work-orders/{id}/transitions`, `POST /api/v1/work-orders/{id}/tracking-link`, and `DELETE /api/v1/work-orders/{id}/tracking-link` are gated by `requireWorkOrdersRead` (`PermWorkOrdersReadAll`) rather than a dedicated write/manage permission.
  - **LOW (`internal/platform/httpserver/server.go:86-88`)**: `NewRouterWithDeps` falls back to a hardcoded dev JWT secret if `deps.AuthService == nil`. Ensure production `cmd/api` startup always injects a fail-fast validated `AuthService` and never reaches this fallback.

---

### 2.3 Public Tracking Portal — **`PASS` (Rate Limiter Production Hardening Tracked)**

- **Verified Passing Controls**:
  - **256-Bit Opaque Tokens & Hash-Only Storage**: `tracking/application/service.go:180,198,389-395` generates 32 random bytes (`crypto/rand`, base64url) and persists only `domain.HashToken(rawToken)` (SHA-256 hex, `tracking/domain/tracking.go:130-133`).
  - **HMAC Version-Bound `approval_nonce`**: `tracking/domain/tracking.go:137-150` derives `HMAC-SHA256(tokenHash, "tevvit-quote-decision:<quotationID>:v<version>")` and verifies via `subtle.ConstantTimeCompare` (`service.go:349-351`).
  - **`POST`-Only Decisions & Anti-Enumeration**: `server.go:240-241` exposes `GET /api/v1/public/track/{token}` and `POST .../decision` only; `tracking/transport/http.go:154-158,330-331` returns uniform `404 TRACKING_NOT_FOUND` for invalid, expired, or revoked tokens; responses set `Cache-Control: no-store` (`lines 189,243`).
  - **Zero PII / Staff Note Leakage**: `PublicTrackingView` (`tracking/domain/tracking.go:114-127`, `tracking/transport/http.go:70-83`) exposes only customer-safe branding, item summary, status timeline, active quotation, and payment summary. `CustomerPhone` on `WorkOrderSnapshot` (`service.go:17-18,32`) is strictly limited to staff-authenticated `wa.me` share URL generation and never serialized in public responses.
- **Open Production Hardening Gap**:
  - **MEDIUM (`internal/modules/tracking/transport/http.go:255-318`)**:
    1. `PublicRateLimiter` stores IP buckets in an in-memory per-process `map[string]*rateBucket` (`line 259`) with **no TTL eviction/pruning** (unbounded memory growth under IP-flood attack) and is **not shared across horizontal API replicas** (move to Redis or add edge Nginx rate limiting + bounded LRU/eviction).
    2. `extractClientIP()` (`lines 306-318`) unconditionally trusts the leftmost IP in `X-Forwarded-For` without verifying a trusted reverse-proxy CIDR — spoofable unless Nginx overwrites/strips client-supplied `X-Forwarded-For`.

---

### 2.4 External Integrations Security — **`PASS` (Live External Verification Pending)**

- **WhatsApp Cloud API (`internal/platform/integrations/whatsapp/`)**:
  - `webhook.go:25-39`: `VerifyWebhookChallenge` uses `subtle.ConstantTimeCompare` for Meta's `hub.verify_token`.
  - `webhook.go:43-68`: `VerifySignature256` validates `X-Hub-Signature-256` (`sha256=<hex>`) over the **raw unparsed body** using HMAC-SHA256 and `hmac.Equal`.
  - `webhook.go:112-243`: Minimal JSON envelope deliberately omits `text`, `image`, `audio`, `video`, `document`, `location`, `contacts`, and `reaction` fields; all non-button messages are immediately discarded (`DiscardedMessages++`, `lines 233-237`) and never retained.
  - `processor.go:108-235`: Enforces event deduplication (`seenEvents`), structured button payload parsing, sender E.164 phone match (`lines 182-191`), active quotation version match (`lines 193-199`), status (`SENT`), and expiry checks.
  - *Operational Note*: WhatsApp webhook HTTP routes are not yet mounted in `internal/platform/httpserver/server.go`; ensure raw-body `VerifySignature256` middleware is applied before enabling live Meta webhooks.
- **Media / Cloudinary (`internal/platform/integrations/media/`)**:
  - `cloudinary.go:35,84-94,191-203`: `APISecret` is redacted in `CloudinaryConfig.String()` and never included in `SignedUploadGrant`.
  - `storage.go:72-79` & `cloudinary.go:171-175,227-246`: All 5 work-order photo purposes (`WORK_ORDER_INTAKE`, `DAMAGE`, `INSPECTION`, `PROGRESS`, `COMPLETION`) return `IsPublic() == false`. `BuildDeliveryURL` enforces defense-in-depth (`asset.Purpose.IsPublic() && asset.IsPublic`, `line 228`), guaranteeing work-order images ALWAYS use `image/authenticated/s--<sig>--/...` signed URLs.
  - `storage.go:140-189`: Paths use deterministic non-PII `tevvit/<sha256_org_hash_24hex>/<purpose>/<random_asset_id>` (`isSafeAssetID` blocks path traversal).
  - `storage.go:93-137`: Enforces strict `image/jpeg`, `image/png`, `image/webp` MIME allowlist and `10 MiB` max file size.

---

## 3. Summary of Actionable Production Hardening Items

| ID | Severity | Area | Action Required Before Production Go-Live |
| :--- | :---: | :--- | :--- |
| `SEC-T401-01` | **HIGH** | Super Admin Auth | Implement mandatory TOTP MFA for `platform_admin` audience per ADR-0010 (`internal/modules/auth/`). |
| `SEC-T401-02` | **MEDIUM** | Auth Rate Limiting | Add per-IP & per-account rate limiting/backoff on `POST /api/v1/auth/login` and `POST /api/v1/auth/refresh`. |
| `SEC-T401-03` | **MEDIUM** | Public Tracking Rate Limiter | Back `PublicRateLimiter` with Redis (or bounded eviction + Nginx edge rate limit) and restrict `X-Forwarded-For` trust to verified reverse-proxy CIDRs (`tracking/transport/http.go:255-318`). |
| `SEC-T401-04` | **LOW** | RBAC Granularity | Tighten `POST /api/v1/work-orders/{id}/transitions` and `tracking-link` routes from `PermWorkOrdersReadAll` to write/manage permissions (`httpserver/server.go:230,236-237`). |
| `SEC-T401-05` | **GATE** | Live External Verification | Execute live PostgreSQL tenant-isolation suite, live Meta WhatsApp webhook signature test, and live Cloudinary authenticated delivery test once staging credentials are provisioned. |
