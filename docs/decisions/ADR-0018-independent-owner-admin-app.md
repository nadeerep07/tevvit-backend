# ADR-0018: Independent Next.js Application for Shop Owner Administration

- **Decision ID**: ADR-0018
- **Date**: 2026-12-10
- **Status**: Accepted
- **Supersedes**: Shop Owner Admin colocation decision in [ADR-0005](ADR-0005-nextjs-web-applications.md)

## Context
ADR-0005 initially placed Shop Owner Administration as role-gated routes inside `apps/shop-web`. With the transition to `tevvit-web` (pnpm + Turborepo workspace) and independent container deployments on AWS EC2, separating Shop Owner Admin into its own Next.js app (`apps/owner-admin`) provides cleaner domain isolation, independent release cadence, and dedicated ownership for `owner-admin-engineer`.

## Options Considered
1. **Three independent Next.js apps in `tevvit-web`**: `apps/shop-web` (`app.tevvit.com`, port 3000), `apps/owner-admin` (`owner.tevvit.com`, port 3001), `apps/super-admin` (`admin.tevvit.com`, port 3002), sharing 7 packages (`ui`, `design-tokens`, `api-client`, `auth`, `validation`, `shared-types`, `config`).
2. Keep Owner Admin colocated inside `apps/shop-web`.

## Selected Decision
Establish **`tevvit-web/apps/owner-admin`** as an independently buildable and deployable Next.js application (`owner.tevvit.com`, internal port `3001`) within `tevvit-web`.

## Justification
- Clean ownership boundary between `shop-web-engineer` (daily reception/technician PWA) and `owner-admin-engineer` (business analytics, team, billing visibility, settings).
- Independent Docker image and zero-downtime deployment without restarting the shop-floor PWA.
- Zero duplication of design tokens, auth helpers, validation schemas, or UI primitives thanks to shared workspace packages (`packages/*`).

## Consequences
- Nginx routes 4 domains: `app.tevvit.com:3000`, `owner.tevvit.com:3001`, `admin.tevvit.com:3002`, `api.tevvit.com:8080`.
- `owner-admin` inherits authenticated organization branding post-login (just like `shop-web`), whereas `super-admin` remains permanently Tevvit-branded.

## Risks
- Extra container memory footprint on EC2; mitigated by Next.js `output: 'standalone'` lean Node 22 Alpine images.

## Follow-Up Requirements
- Maintain CORS allowlist in `tevvit-backend` covering all three web origins.
