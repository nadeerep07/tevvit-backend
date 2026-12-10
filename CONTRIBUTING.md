# Contributing to Tevvit Platform

This repository is proprietary commercial software owned by Tevvit (`tevvit.com`).

## Workflow

1. Read [`AGENTS.md`](AGENTS.md), [`PROJECT_CONTEXT.md`](PROJECT_CONTEXT.md), and [`PROJECT_STATUS.md`](PROJECT_STATUS.md).
2. Claim a `READY` task from [`docs/planning/WORK_BREAKDOWN.md`](docs/planning/WORK_BREAKDOWN.md).
3. Create a dedicated branch from `main` (e.g., `feat/T-201-auth-sessions`, `fix/T-305-quotation-expiry`).
4. Follow [`docs/engineering/GIT_WORKFLOW.md`](docs/engineering/GIT_WORKFLOW.md) and [`docs/engineering/CODING_STANDARDS.md`](docs/engineering/CODING_STANDARDS.md).
5. Use Conventional Commits (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`, `ci:`).
6. Run relevant local checks before opening a PR (`make check-all`, `make flutter-analyze`, `make flutter-test`).
7. Never force-push shared branches or commit secrets/credentials.
8. Record a handoff in `docs/handoffs/` when completing a task.
