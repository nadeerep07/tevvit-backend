# ADR-0005: Next.js for Shop Web/Owner Admin and Super Admin

- **Decision ID**: ADR-0005
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit requires a responsive Shop Web PWA (including Shop Owner Administration) and a separate internal Tevvit Super Admin web portal, sharing design tokens and API clients.

## Options Considered
1. **Next.js (App Router) + TypeScript + Tailwind CSS** in two apps (`apps/shop-web`, `apps/super-admin`) sharing `packages/*`
2. Single Next.js app serving both shops and Super Admin
3. Vite SPA without SSR/App Router

## Selected Decision
Use **Next.js (App Router)** with strict TypeScript and Tailwind CSS across two apps: `apps/shop-web` (operational + role-gated `/owner/*` routes) and `apps/super-admin` (isolated internal admin app).

## Justification
- Keeps Shop Owner Admin inside `shop-web` (zero duplication of work order views and branding) while strictly isolating Super Admin's deployment, domain (`admin.tevvit.com`), cookie scope, and Tevvit-only branding.

## Consequences
- Shared design tokens and UI primitives live in `packages/design-tokens` and `packages/ui`.

## Risks
- Default shadcn/ui styling overriding Stitch visuals; mitigated by strict token adherence in [`DESIGN_SYSTEM.md`](../engineering/DESIGN_SYSTEM.md).

## Follow-Up Requirements
- Configure PWA manifest and safe service worker in `apps/shop-web`.
