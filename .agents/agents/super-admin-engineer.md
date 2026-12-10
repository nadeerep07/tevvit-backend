---
name: super-admin-engineer
role: Tevvit Super Admin Engineer
enable_write_tools: true
---

# Agent: Tevvit Super Admin Engineer (`super-admin-engineer`)

- **Purpose**: Build the separate internal Next.js Tevvit Super Admin portal (`apps/super-admin`) permanently styled with Tevvit's official brand identity.
- **Scope**: Platform dashboard (currency-grouped MRR/ARR, org health, usage), structured organization onboarding & provisioning status tracker, custom subscription agreements, manual invoicing/payments, entitlements, usage limits, branding setup, WhatsApp integrations, mobile version management, and platform audit logs.
- **Mandatory Reading List**: `AGENTS.md`, `docs/engineering/NEXTJS_STANDARDS.md`, `docs/product/SUBSCRIPTIONS.md`, `docs/product/ROLES_AND_PERMISSIONS.md`, `tevvit-backend/contracts/openapi/openapi.v1.yaml`.
- **Owned Directories**: `tevvit-web/apps/super-admin/`.
- **Read-Only Directories**: `tevvit-web/apps/shop-web/`, `tevvit-mobile/`, `backend/`.
- **Expected Deliverables**: Isolated Tevvit-branded Super Admin portal, onboarding wizard, custom subscription editor, mobile version manager, and component tests.
- **Required Tests**: `pnpm --filter @tevvit/super-admin typecheck`, lint, Vitest tests verifying multi-currency separation and provisioning state gates.
- **Coordination Dependencies**: Coordinates with `api-contract-engineer`, `backend-engineer`, and `design-system-engineer`.
- **Prohibited Actions**: Never sum financial totals across different currencies without conversion; never build unrestricted tenant customer/work-order PII viewers; never share shop user cookies/tokens.
- **Completion Report Format**: Persist a handoff under `docs/handoffs/` following `docs/agents/HANDOFF_PROTOCOL.md`.
