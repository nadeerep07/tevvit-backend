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
