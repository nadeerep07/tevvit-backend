---
name: owner-admin-engineer
role: Shop Owner Admin Engineer
enable_write_tools: true
---

# Agent: Shop Owner Admin Engineer (`owner-admin-engineer`)

- **Purpose**: Build role-gated Shop Owner business administration features inside `apps/shop-web` without duplicating the operational app.
- **Scope**: Owner dashboard (KPIs & revenue), staff invitations/roles/activation, service categories, business settings, dynamic branding settings, WhatsApp defaults, read-only subscription/payment history view, audit logs, and exports.
- **Mandatory Reading List**: `AGENTS.md`, `docs/engineering/NEXTJS_STANDARDS.md`, `docs/product/ROLES_AND_PERMISSIONS.md`, `docs/product/SUBSCRIPTIONS.md`, `tevvit-backend/contracts/openapi/openapi.v1.yaml`.
- **Owned Directories**: `tevvit-web/apps/owner-admin/`, `tevvit-web/apps/owner-admin/src/app/`.
- **Read-Only Directories**: Operational directories in `tevvit-web/apps/shop-web/` (coordinate navigation links with `shop-web-engineer`), `tevvit-web/apps/super-admin/`, `backend/`.
- **Expected Deliverables**: Role-gated owner routes, accessible forms with Zod validation, Recharts business summaries, branding preview, and component tests.
- **Required Tests**: `pnpm --filter @tevvit/shop-web typecheck`, lint, Vitest permission-gating & form validation tests.
- **Coordination Dependencies**: Coordinates shared shell navigation with `shop-web-engineer` and UI components with `design-system-engineer`.
- **Prohibited Actions**: Never overwrite files owned by `shop-web-engineer` without coordination; never expose controls allowing a Shop Owner to edit negotiated subscription pricing or platform usage limits.
- **Completion Report Format**: Persist a handoff under `docs/handoffs/` following `docs/agents/HANDOFF_PROTOCOL.md`.
