# ADR-0004: Monorepo Repository Structure (`tevvit-platform`)

- **Decision ID**: ADR-0004
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit coordinates four applications (Go backend, Shop Web, Super Admin, Flutter mobile), shared UI/tokens, OpenAPI contracts, infrastructure, and persistent multi-agent documentation.

## Options Considered
1. **Single Monorepo (`tevvit-platform`)** with pnpm workspace for web + Go module + Flutter app
2. Multi-repo (separate Git repos per app)

## Selected Decision
Use a single private monorepo (`tevvit-platform`).

## Justification
- Single source of truth for OpenAPI contracts, design tokens, ADRs, and multi-agent context (`AGENTS.md`, `PROJECT_CONTEXT.md`).
- Atomic cross-stack PRs and path-based CI triggers.

## Consequences
- CI workflows must use path filters so backend-only changes do not waste Flutter/Web build minutes.

## Risks
- Merge conflicts on shared root files; mitigated via explicit ownership rules in `AGENTS.md`.

## Follow-Up Requirements
- Configure path-filtered GitHub Actions in `.github/workflows/`.
