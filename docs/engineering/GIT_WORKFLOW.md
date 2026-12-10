# Git Workflow & Multi-Agent Branching Standards

1. **Protected `main` Branch**: Direct force-pushes are prohibited. All changes land via small, reviewable commits/PRs after CI checks pass.
2. **Branch Naming**: `<type>/<task-id>-<short-slug>` (e.g., `feat/T-202-auth-sessions`, `fix/T-304-webhook-dedup`, `docs/T-101-prd-update`).
3. **Isolated Worktrees for Parallel Agents**: When multiple agents edit concurrently, use independent branches or Git worktrees and strictly respect directory ownership in [`WORK_BREAKDOWN.md`](../planning/WORK_BREAKDOWN.md).
4. **Conventional Commits**:
   - `feat(backend): ...`, `fix(shop-web): ...`, `docs(adr): ...`, `test(tenant): ...`, `ci(workflows): ...`, `refactor(mobile): ...`, `chore(deps): ...`
5. **Conflict Resolution**: Never auto-overwrite another agent's work or discard uncommitted changes. Escalate shared-file conflicts (`contracts/openapi/*`, `backend/migrations/*`, root configs) to the Principal Architect (`architect`).
6. **Secret Hygiene**: Run secret scanning before pushing; never commit `.env`, PEM keys, Firebase configs, or real customer PII.
