# Frontend Architecture (`tevvit-web` — Three Independent Next.js Apps)

Per [ADR-0017](../decisions/ADR-0017-three-independent-repositories.md) and [ADR-0018](../decisions/ADR-0018-independent-owner-admin-app.md), `tevvit-web` is an independent pnpm + Turborepo repository hosting three Next.js applications sharing one unified Stitch-aligned design system:

## 1. Applications & Shared Packages

- **`apps/shop-web`** (`app.tevvit.com`, port `3000`): Responsive operational PWA for receptionists, technicians, and managers; dynamic post-auth organization branding.
- **`apps/owner-admin`** (`owner.tevvit.com`, port `3001`): Dedicated Shop Owner business administration portal (dashboards, team, roles, categories, branding, WhatsApp defaults, reports, read-only subscription view); inherits dynamic post-auth organization branding.
- **`apps/super-admin`** (`admin.tevvit.com`, port `3002`): Isolated internal Tevvit platform admin portal; permanently Tevvit-branded with separate `platform_admin` auth boundary and mandatory MFA.
- **7 Shared Packages (`packages/*`)**:
  - `@tevvit/design-tokens` — Tevvit & dynamic tenant CSS custom properties, typography, WCAG contrast helpers
  - `@tevvit/ui` — Shared Stitch-aligned primitives (curved sidebar, mobile bottom nav, tables, cards, modals)
  - `@tevvit/api-client` — Typed `/api/v1` client pinned via `contracts.lock.json`
  - `@tevvit/auth` — Session types, permission helpers, audience guards
  - `@tevvit/validation` — Shared E.164 phone, ISO currency, and Zod form validators
  - `@tevvit/shared-types` — Shared domain DTOs (`WorkOrderStatus`, `PaymentStatus`, `MoneyDTO`)
  - `@tevvit/config` — Shared strict TypeScript base config

## 2. State Separation & Dynamic Branding
- **Server State**: TanStack Query (keyed with `organizationId`, cleared on logout/org switch).
- **Forms**: React Hook Form + Zod.
- **Local UI State**: Zustand (ephemeral UI state only).
- **Dynamic Theming**: Validated hex colors written to CSS custom properties (`--brand-primary`, `--brand-secondary`) with protected semantic status tokens. Zero arbitrary tenant CSS/JS/HTML.
