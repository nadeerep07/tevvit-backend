# ADR-0010: Argon2id + Short-Lived JWT + Rotating Refresh Tokens

- **Decision ID**: ADR-0010
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit serves multi-tenant shop users (Web + Mobile) and privileged Tevvit Super Admins, requiring immediate revocation capability, theft detection, and strict audience separation.

## Options Considered
1. **Argon2id + 15m JWT Access Token + Rotating Server-Side Refresh Tokens (with reuse detection)**
2. Long-lived stateless JWTs (no server revocation)
3. Third-party hosted IdP (Auth0/Cognito)

## Selected Decision
Implement **Argon2id + short-lived JWT + rotating revocable refresh tokens** backed by `platform.sessions`, with HttpOnly cookies + CSRF on web, `flutter_secure_storage` on mobile, and mandatory MFA for Super Admins.

## Justification
- Zero per-MAU third-party auth vendor costs; instant session revocation on password change, logout-all, or token theft; clean audience separation (`shop` vs `platform_admin`).

## Consequences
- Backend must manage session lifecycle, refresh family rotation, and rate limiting.

## Risks
- Implementation bugs in crypto/session handling; mitigated by using audited Go libraries and security tests.

## Follow-Up Requirements
- Implement TOTP MFA enforcement for `platform_admins` before production Super Admin access.
