# Tevvit Specialized Agent Registry (`.agents/agents/`)

## Antigravity Integration Note

In the installed Antigravity environment:
- **Auto-discovered automatically**: Root & scoped `AGENTS.md`, `.agents/rules/*.md`, and `.agents/skills/*/SKILL.md`.
- **Subagent invocation**: Custom subagents are registered dynamically in-session via `define_subagent` and launched via `invoke_subagent`.

Each Markdown file in `.agents/agents/` is a **canonical role specification** with consistent metadata and prompt instructions. To spawn a specialist in an Antigravity session, the Orchestrator reads the target `.agents/agents/<role>.md` file and passes its instructions to `define_subagent` (setting `EnableWriteTools: false` for read-only reviewers like `security-engineer` during audits, and `EnableWriteTools: true` for implementers), or adopts the role manually in a dedicated session.

## Registered Agents (15)

1. `product-manager.md` — PRD, scope, business rules, acceptance criteria
2. `architect.md` — Principal Architect / Orchestrator, ADRs, boundaries
3. `database-engineer.md` — PostgreSQL schemas, migrations, tenant provisioning
4. `backend-engineer.md` — Go modular monolith, auth, work orders, payments
5. `api-contract-engineer.md` — OpenAPI v1 spec, compatibility, typed clients
6. `shop-web-engineer.md` — Next.js Shop Web PWA & operational workflows
7. `owner-admin-engineer.md` — Shop Owner Admin routes inside `apps/shop-web`
8. `super-admin-engineer.md` — Separate Next.js Tevvit Super Admin app
9. `flutter-engineer.md` — Parallel Flutter Android/iOS app (`flutter_bloc`)
10. `design-system-engineer.md` — Stitch design tokens, shared `packages/ui`
11. `integration-engineer.md` — WhatsApp Cloud API, webhooks, S3, SES, FCM
12. `devops-engineer.md` — Docker, Nginx, GitHub Actions, AWS ops, backups
13. `security-engineer.md` — Threat model, tenant isolation & security reviews
14. `qa-engineer.md` — E2E, acceptance, responsive, concurrency & regression QA
15. `documentation-engineer.md` — `PROJECT_CONTEXT.md`, `PROJECT_STATUS.md`, releases
