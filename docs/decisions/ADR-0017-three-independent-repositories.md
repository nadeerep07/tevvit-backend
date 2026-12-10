# ADR-0017: Three Independent Git Repositories Inside a Shared Local Workspace

- **Decision ID**: ADR-0017
- **Date**: 2026-12-10
- **Status**: Accepted
- **Supersedes**: [ADR-0004](ADR-0004-monorepo-structure.md)

## Context
During initial bootstrap (ADR-0004), Tevvit was structured as a single global monorepo. As engineering and deployment planning matured, the founder and architecture lead elected to separate Backend, Web, and Mobile into three independent private GitHub repositories while retaining one shared parent Antigravity workspace (`tevvit/`) for unified multi-agent orchestration.

## Options Considered
1. **Three Independent Git Repositories (`tevvit-backend`, `tevvit-web`, `tevvit-mobile`) inside one shared local Antigravity workspace (`tevvit/`)**
2. Single global monorepo (ADR-0004)
3. Four or more repositories (separate repo for docs/contracts/infra)

## Selected Decision
Adopt **three independent private Git repositories** under the Tevvit GitHub organization:
- `tevvit-backend`: Go modular monolith, PostgreSQL migrations, authoritative OpenAPI v1 contracts (`contracts/`), production AWS EC2 deployment orchestration (`infrastructure/deploy/`), and canonical cross-project documentation (`docs/`).
- `tevvit-web`: Independent pnpm + Turborepo workspace for `apps/shop-web`, `apps/owner-admin`, `apps/super-admin`, and shared `packages/*`.
- `tevvit-mobile`: Independent Flutter Android & iOS repository.

The parent `tevvit/` directory is **not** a fourth Git repository; it provides centralized Antigravity orchestration (`.agents/`, root `AGENTS.md`, `PROJECT_CONTEXT.md`, `PROJECT_STATUS.md`, `references/`, `assets/`, and synced `docs/`).

## Justification
- Clean CI/CD, GitHub permissions, and independent release lifecycles per stack (Go backend vs. Next.js web vs. Flutter mobile store releases).
- Eliminates unnecessary cross-stack CI noise while keeping `tevvit-web` as a tight pnpm workspace for shared UI/tokens/types.
- Avoids a 4th repository by anchoring canonical contracts, ADRs, and deployment orchestration in `tevvit-backend`.

## Consequences
- No repository may use fragile relative filesystem imports to a sibling repository (`../tevvit-backend`, etc.).
- `tevvit-web` and `tevvit-mobile` pin the consumed OpenAPI contract version in `contracts.lock.json`.
- Workspace-level `docs/` is synchronized from canonical `tevvit-backend/docs/` via `scripts/sync-workspace-docs.sh`.

## Risks
- Documentation drift between `tevvit-backend/docs/` and parent `docs/`; mitigated by treating `tevvit-backend/docs/` as the sole editable source and running `scripts/sync-workspace-docs.sh`.

## Follow-Up Requirements
- Initialize independent Git repositories in `tevvit-backend`, `tevvit-web`, and `tevvit-mobile` via `scripts/init-git-repos.sh`.
- Update all 15 agent specifications, rules, skills, and `WORK_BREAKDOWN.md` paths.
