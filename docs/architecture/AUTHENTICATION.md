# Authentication & Session Architecture

## 1. Core Mechanisms

- **Password Hashing**: Argon2id (`time=3, memory=64MB, threads=4, keyLen=32`) with cryptographically random 16-byte salts.
- **Access Tokens**: Short-lived signed JWT (`15m` TTL) containing `sub` (user UUID), `sid` (session UUID), `aud` (`shop` or `platform_admin`), and active `org_id` (for shop tokens). **Never** trust client-supplied roles; authoritative permissions are resolved/validated against current DB state or short-TTL verified claims.
- **Refresh Tokens**: Opaque 256-bit random tokens, SHA-256 hashed in `platform.sessions`, rotated on every refresh (`30d` absolute / `7d` idle TTL).
- **Reuse Detection**: Presenting an already-rotated refresh token immediately revokes the entire `token_family_id`, forcing re-authentication and logging a security event.
- **Platform Admin Boundary**: Super Admin uses a distinct JWT audience (`platform_admin`), distinct cookie names, mandatory **MFA (TOTP)** before production access, and has **no public registration endpoint**.

## 2. Authentication & Refresh Flow

```mermaid
sequenceDiagram
    participant Client as Web / Flutter Client
    participant API as Go Auth Service
    participant DB as PostgreSQL (platform.sessions)

    Client->>API: POST /api/v1/auth/login (email, password)
    API->>DB: Verify Argon2id hash + rate limit check
    API->>DB: Create session (token_family_id, hashed_refresh_token)
    API-->>Client: Access JWT (15m) + Refresh Token (HttpOnly Cookie for Web / Body for Flutter)

    Note over Client,API: Access token expires
    Client->>API: POST /api/v1/auth/refresh
    API->>DB: Lookup hashed refresh token
    alt Valid & Unused
        API->>DB: Mark old token rotated, issue new refresh token in same family
        API-->>Client: New Access JWT + New Refresh Token
    else Already Rotated (Reuse Detected!)
        API->>DB: REVOKE entire token_family_id
        API-->>Client: 401 Unauthorized (Session Compromised)
    end
```

## 3. Client-Specific Storage & CSRF

- **Shop Web & Super Admin**: Store refresh/access tokens in `HttpOnly`, `Secure`, `SameSite=Lax` cookies via same-origin proxy where practical. Require double-submit/synchronizer **CSRF token** on all cookie-authenticated state-changing requests (`POST`, `PUT`, `PATCH`, `DELETE`).
- **Flutter Mobile**: Store access + refresh tokens exclusively in `flutter_secure_storage` (iOS Keychain / Android EncryptedSharedPreferences). Never store tokens in `shared_preferences`.
- **Sensitive Account Changes**: Password resets, password changes, role demotions, and user deactivation immediately revoke active sessions.

## 4. Phase C Authentication, Mandatory Password Change & Account Recovery (`19A`)

- **Shared `PasswordInput`**: Centralized show/hide toggle across `Tevvit HQ`, `Tevvit Business`, `Tevvit Workspace` (`@tevvit/ui`), and `tevvit-mobile` (`LoginPage`, `SetNewPasswordPage`, forgot/reset dialogs, staff & org onboarding).
- **Backend-Enforced Temporary Password Lock (`must_change_password`)**:
  - Issued whenever Tevvit HQ creates an organization owner or resets an owner password (`POST /api/v1/platform/organizations`, `POST .../reset-owner-password`), or when Business Admin creates/resets a staff temporary password (`POST /api/v1/organization/staff`, `POST .../reset-password`).
  - `RequirePasswordChanged` middleware rejects protected business and platform endpoints with HTTP `403 PASSWORD_CHANGE_REQUIRED` across page reloads, multi-tab sessions, direct API calls, and token refreshes until `POST /api/v1/auth/change-password` succeeds (`platform.users.must_change_password` cleared and active sessions revoked/rotated).
  - Web apps render a non-dismissible `SetNewPasswordCard` inside session gates; Flutter `AppRouter` locks to `/set-new-password` (`SetNewPasswordPage`).
- **Self-Service & Admin-Assisted Account Recovery**:
  - `GET /api/v1/auth/recovery-config` informs clients whether automated `email` reset delivery is configured or whether `admin_assisted` recovery applies.
  - `POST /api/v1/auth/forgot-password` issues an opaque token (SHA-256 hashed in `platform.password_reset_tokens`, 15-minute TTL, email enumeration safe `200`).
  - `POST /api/v1/auth/reset-password` consumes the reset token, enforces password policy, clears `must_change_password`, and revokes active session families.
  - **Platform Admin CLI Recovery**: `cmd/platform-recover` provides out-of-band PostgreSQL-backed password reset and session revocation for locked-out platform administrators.
