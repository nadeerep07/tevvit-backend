---
name: run-release-checks
description: >-
  Use this skill before cutting a staging or production release to verify all
  tests, builds, migrations, contracts, and release gates.
---

# Run Tevvit Release Checks

## Procedure
1. Read `docs/engineering/DEFINITION_OF_DONE.md` and `docs/engineering/RELEASE_MANAGEMENT.md`.
2. Execute and verify actual passing output for:
   - `make backend-lint && make backend-test`
   - `make web-typecheck && make web-lint && make web-test`
   - `make flutter-analyze && make flutter-test`
   - OpenAPI syntax & `/api/v1` backward-compatibility check.
3. Verify all Phase 1 acceptance criteria (`docs/product/ACCEPTANCE_CRITERIA.md`) have executed evidence.
4. Confirm expand-safe migrations and verified PostgreSQL backup before any production cutover.
5. Record actual results in `PROJECT_STATUS.md` and `CHANGELOG.md`. Obtain explicit founder approval before production deployment.
