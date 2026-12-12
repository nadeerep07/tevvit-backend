# Super Admin TOTP MFA & Distributed Rate Limiting — Production Release Gates

> **Status**:
> - **SEC-T401-01 (Super Admin TOTP MFA)**: `NOT IMPLEMENTED` — **PRODUCTION RELEASE BLOCKER**
> - **Distributed Auth & Public Rate Limiting**: `PROCESS-LOCAL BOUNDED ONLY` — **MULTI-INSTANCE SCALING BLOCKER**

This document defines the concrete engineering architecture, operational boundaries, and mandatory pre-production security gates for:
1. Tevvit Super Admin (`platform_admin` audience) Time-Based One-Time Password (TOTP) Multi-Factor Authentication (`SEC-T401-01`).
2. Process-local memory-bounded rate limiting limitations and the transition threshold to distributed rate limiting.

---

## 1. Super Admin TOTP MFA Implementation Gate (`SEC-T401-01`)

### 1.1 Current Status

- **Implementation Status**: **NOT IMPLEMENTED** (production release blocker).
- `platform.users` includes `mfa_enabled BOOLEAN NOT NULL DEFAULT FALSE`, and `platform.platform_admins` is now the authoritative database governance table for Super Admin eligibility (with `APP_ENV=local`-only env fallback).
- However, **no TOTP enrollment, challenge, verification, or recovery-code flow is currently enforced** for `audience = platform_admin`.
- **Gate Rule**: Tevvit **MUST NOT** launch to production with `audience = platform_admin` accounts accessible solely via password credentials. `SEC-T401-01` must be implemented, verified by automated integration tests, and audited before production go-live.

### 1.2 Target Architecture (RFC 6238 TOTP)

1. **Database Schema (Expand-and-Contract Platform Migration)**:
   - Add `platform.user_mfa_totp`:
     - `user_id UUID PRIMARY KEY REFERENCES platform.users(id) ON DELETE CASCADE`
     - `secret_ciphertext BYTEA NOT NULL` (AES-256-GCM encrypted using a dedicated KMS/env-managed `MFA_ENCRYPTION_KEY`, never stored in plaintext and never logged)
     - `secret_nonce BYTEA NOT NULL`
     - `key_version SMALLINT NOT NULL DEFAULT 1`
     - `verified_at TIMESTAMPTZ`
     - `last_used_step BIGINT` (prevents TOTP replay within the same 30-second window)
     - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
     - `updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - Add `platform.user_mfa_recovery_codes`:
     - `id UUID PRIMARY KEY`
     - `user_id UUID NOT NULL REFERENCES platform.users(id) ON DELETE CASCADE`
     - `code_hash TEXT NOT NULL` (Argon2id or HMAC-SHA256 with pepper; one-time use)
     - `used_at TIMESTAMPTZ`
     - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`

2. **Authentication Flow (`audience = platform_admin`)**:
   - **Step 1 (`POST /api/v1/auth/login`)**:
     - Verify email + Argon2id password + `platform.platform_admins.is_active = TRUE`.
     - If `mfa_enabled == TRUE`: DO NOT issue full `platform_admin` access/refresh tokens. Instead, issue a short-lived (5-minute) single-purpose `mfa_challenge_token` (scoped claim `purpose=mfa_challenge`, stored server-side with max 5 attempts) and return `{"mfa_required": true, "mfa_challenge_token": "..."}`.
     - If `mfa_enabled == FALSE` in `staging` or `production`: require immediate MFA enrollment (`mfa_enrollment_required: true`) before granting any `/api/v1/platform/*` access.
   - **Step 2 (`POST /api/v1/auth/mfa/verify`)**:
     - Rate-limited strictly (e.g., 5 attempts per challenge token and per IP/email).
     - Validate RFC 6238 SHA-1/6-digit/30s TOTP code (±1 step clock skew tolerance) and enforce `step > last_used_step` atomically inside a DB transaction to prevent replay.
     - On success, consume the challenge token, create the `platform.sessions` row, and issue the `platform_admin` JWT + rotating refresh cookie.
   - **Enrollment & Recovery**:
     - `POST /api/v1/auth/mfa/totp/enroll` -> generates 160-bit CSPRNG secret, returns `otpauth://totp/Tevvit:<email>?secret=...&issuer=Tevvit` URI and 10 single-use recovery codes (shown once, never logged).
     - `POST /api/v1/auth/mfa/totp/confirm` -> verifies first TOTP code, sets `platform.users.mfa_enabled = TRUE`, writes `PLATFORM_ADMIN_MFA_ENABLED` audit log.
     - `POST /api/v1/auth/mfa/recovery` -> accepts a single-use recovery code, marks `used_at = NOW()`, revokes other sessions, writes `PLATFORM_ADMIN_MFA_RECOVERY_USED` audit log.

3. **Acceptance Criteria to Clear `SEC-T401-01`**:
   - Password-only login for `platform_admin` in `staging`/`production` cannot access any `/api/v1/platform/*` endpoint.
   - Replaying an already-used TOTP code within the same 30s window is rejected (`401`).
   - Exceeding 5 failed TOTP attempts invalidates the challenge token (`429` / `401`).
   - All MFA enrollment, verification failure, recovery usage, and admin MFA reset events are persisted in `platform.audit_logs`.

---

## 2. Process-Local Bounded Rate Limiter — Limitations & Distributed Gate

### 2.1 Current Implementation (`DEF-B-03`)

Both `AuthRateLimiter` (`POST /api/v1/auth/login`, `POST /api/v1/auth/refresh`) and `PublicRateLimiter` (`GET/POST /api/v1/public/track/*`) now enforce:
- **Trusted-proxy-aware client IP resolution** via `internal/platform/netiputil.ClientIP`, configured fail-fast from `TRUSTED_PROXIES` (default empty = trust NO proxy, ignoring spoofable `X-Forwarded-For` headers).
- **Bounded in-memory cardinality** (`DefaultMaxRateLimitKeys = 10,000` keys per map) with periodic TTL sweeps and bounded eviction so distributed IP/email spray attacks cannot OOM the Go API process.

### 2.2 Known Operational Limitations

1. **Process-Local State Only**:
   - Counters live exclusively in the Go process heap (`sync.Mutex` + `map`).
   - **Restart Reset**: Restarting or redeploying `tevvit-api` clears all active rate-limit windows immediately.
   - **Capacity Eviction Under Extreme Spray**: If more than 10,000 distinct active keys arrive within a single 1-minute window, 10% of active entries are evicted to preserve process memory safety, which can briefly allow extra attempts for evicted keys during an active DDoS.
2. **Single-Instance vs. Multi-Instance Deployment Boundary**:
   - **Acceptable Topology (MVP / Single EC2 Node)**: A single `tevvit-api` instance behind Nginx/Caddy/ALB (with `TRUSTED_PROXIES` explicitly set to the reverse proxy IP/CIDR) provides accurate, deterministic per-IP and per-email rate limiting.
   - **Unacceptable Topology (Horizontal Scaling)**: Running `N > 1` replicas of `tevvit-api` behind a load balancer multiplies the effective allowed request rate by up to `N`x and fragments per-email brute-force protection across instances.

### 2.3 Mandatory Distributed Rate Limiting Gate

Before deploying **more than 1 `tevvit-api` replica** (horizontal auto-scaling / multi-AZ HA) OR onboarding high-traffic enterprise tenants:
1. Introduce a shared **Redis / Valkey** store behind a `RateLimitStore` interface (atomic Lua sliding-window counter or token bucket with key TTL).
2. Configure fail-closed vs. fail-open fallback policy explicitly per route:
   - `/api/v1/auth/login` & `/api/v1/auth/mfa/verify`: fallback to local bounded limiter on transient Redis outage + emit critical alert.
   - Edge WAF / reverse proxy (`limit_req_zone` in Nginx or AWS WAF rate-based rules): enforce L7 network-edge IP throttling in front of `tevvit-api` to absorb volumetric spray traffic before it reaches Go application memory.
