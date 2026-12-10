# Definition of Done (DoD)

A task in [`WORK_BREAKDOWN.md`](../planning/WORK_BREAKDOWN.md) transitions to `DONE` **only** when every applicable item is verified:

- [ ] **Requirements Met**: All acceptance criteria in the task and [`ACCEPTANCE_CRITERIA.md`](../product/ACCEPTANCE_CRITERIA.md) are satisfied.
- [ ] **Backend Authority**: Business rules, state transitions, tenant isolation, and permissions are enforced server-side.
- [ ] **Contract Alignment**: Any API change is reflected in `contracts/openapi/openapi.v1.yaml` and preserves `/api/v1` backward compatibility.
- [ ] **Database Safety**: Migrations are versioned, idempotent/expand-and-contract compatible, and tested against local PostgreSQL.
- [ ] **Tests Executed & Passing**: Relevant unit, integration, tenant isolation, web, or Flutter tests have been **actually executed** with zero failures (no unverified claims).
- [ ] **UI Quality (if frontend)**: Loading, empty, error, and responsive states (`390px`–`1440px`) work with zero dead controls or hardcoded fake metrics.
- [ ] **Product Tour Impact (if user-facing feature)**: Evaluated whether a semantic tour target (`data-tour` / `TevvitTourTarget`) or walkthrough step should be added/updated per `PRODUCT_TOUR_REQUIREMENTS.md`, without referencing unimplemented screens.
- [ ] **Security Verified**: No secrets logged/committed, no IDOR/cross-tenant leaks, input validation enforced.
- [ ] **Docs & Handoff Updated**: `PROJECT_STATUS.md`, `CHANGELOG.md`, and a persisted handoff in `docs/handoffs/` are updated.
