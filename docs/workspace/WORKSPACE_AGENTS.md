---
description: Canonical workspace-wide instructions, reading order, invariants, and 3-repository collaboration rules for all AI agents working on Tevvit.
---

# Tevvit Workspace — Canonical Agent Instructions (`AGENTS.md`)

You are engineering **Tevvit**, a commercial multi-tenant Service Operations Management SaaS platform (`tevvit.com`).

## 1. Three-Repository Workspace Architecture (ADR-0017 & ADR-0018)

This parent `tevvit/` directory is the **central local Antigravity workspace** (not a 4th Git repo). All version-controlled source code lives in **three independent private Git repositories**:
- **`tevvit-backend/`**: Go modular monolith, PostgreSQL schema-per-tenant migrations, authoritative OpenAPI v1 contracts (`contracts/`), production AWS EC2 deployment orchestration (`infrastructure/deploy/`), and canonical cross-project documentation (`docs/`).
- **`tevvit-web/`**: Independent pnpm + Turborepo workspace with three Next.js apps (`apps/shop-web` :3000, `apps/owner-admin` :3001, `apps/super-admin` :3002) and 7 shared packages (`packages/*`).
- **`tevvit-mobile/`**: Independent Flutter Android & iOS application (`flutter_bloc`, `responsive_sizer`, `dirham_symbol`).

**Repository Boundary Rule**: Never use relative filesystem imports across repositories (e.g., never `../tevvit-backend`). Pin OpenAPI contract versions via `contracts.lock.json`. Always edit canonical cross-project docs in `tevvit-backend/docs/` and sync to parent `docs/` via `./scripts/sync-workspace-docs.sh`.

## 2. Mandatory Session Start & Reading Order

1. This file (`AGENTS.md`) + the target repository's `AGENTS.md`
2. [`PROJECT_CONTEXT.md`](PROJECT_CONTEXT.md)
3. [`PROJECT_STATUS.md`](PROJECT_STATUS.md)
4. Relevant ADRs in [`docs/decisions/README.md`](docs/decisions/README.md) (including ADR-0017 & ADR-0018)
5. Relevant specs in [`docs/product/PRD.md`](docs/product/PRD.md) and [`tevvit-backend/contracts/openapi/openapi.v1.yaml`](tevvit-backend/contracts/openapi/openapi.v1.yaml)
6. Current task assignment in [`docs/planning/WORK_BREAKDOWN.md`](docs/planning/WORK_BREAKDOWN.md) and recent handoffs in [`docs/handoffs/`](docs/handoffs/)

## 3. Non-Negotiable Architecture & Security Invariants

- **Tenant Isolation**: Immutable internally generated schema names (`tenant_<hex>`), transaction-scoped `SET LOCAL search_path`, never session-level mutable `search_path` on pooled connections.
- **Backend Authority**: All auth, RBAC, tenant resolution, state transitions, atomic reference IDs, and subscription entitlements are enforced by `tevvit-backend`.
- **State Machines**: Explicit server-side transitions for Work Orders, Quotations, Payments, WhatsApp Deliveries, and Subscriptions.
- **WhatsApp Scope**: Optional automated Meta Cloud API notifications & structured quick-reply approvals only. No general chat inbox or free-text approval parsing.
- **Financial Integrity & Currency Standards**: Integer minor units + ISO 4217 currency code; never floats; never sum across currencies without conversion; never use formatted currency strings for calculations. All web AED displays/inputs must use centralized `@tevvit/ui` (`TevvitMoney` / `TevvitMoneyInput` backed by pinned `dirham-kit`), and Flutter must use `TevvitMoneyText` (`dirham_symbol`), with dynamic `Intl.NumberFormat`/`intl` support for all other currencies, no hardcoded currency symbols in UI components, plain-text formatting (`AED 420.00`) for WhatsApp/logs, and mandatory regression testing before upgrading currency packages.
- **Backward Compatibility**: Preserve `/api/v1` for installed Flutter apps; expand-and-contract migrations.
- **Brand Integrity**: Never recreate Tevvit logos with synthetic SVG paths. Shop Web & Owner Admin inherit dynamic tenant branding post-auth; Super Admin is permanently Tevvit-branded.

## 4. Multi-Agent Ownership & Prohibited Actions

- Respect the 15 agent specifications in `.agents/agents/`, 10 rules in `.agents/rules/`, and 14 skills in `.agents/skills/`.
- **Timestamped Code-Change Rule**: Whenever code is modified, update `tevvit-backend/PROJECT_STATUS.md` (with exact date, time, and summary of the change) and sync via `./tevvit-backend/scripts/sync-workspace-docs.sh`. If no code was touched, do **not** touch status `.md` files.
- Persist a handoff under `tevvit-backend/docs/handoffs/` (and run `./scripts/sync-workspace-docs.sh`) after every task.
- **Prohibited**: Provisioning paid AWS resources, modifying live DNS, pushing to remotes or deploying to production, publishing mobile store builds, sending real WhatsApp/emails, committing secrets, claiming unexecuted tests passed, or silently editing accepted ADRs.
