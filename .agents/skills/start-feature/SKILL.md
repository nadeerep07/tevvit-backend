---
name: start-feature
description: >-
  Use this skill when starting a new feature or claiming a READY task from
  WORK_BREAKDOWN.md on the Tevvit platform.
---

# Start a Tevvit Feature

## Procedure
1. Read `AGENTS.md`, `PROJECT_CONTEXT.md`, `PROJECT_STATUS.md`, and `docs/planning/WORK_BREAKDOWN.md`.
2. Verify the target task status is `READY` and all listed dependencies are `DONE`.
3. Check `.agents/agents/<role>.md` to confirm owned directories and shared-file boundaries.
4. Read the relevant PRD section (`docs/product/`), ADRs (`docs/decisions/`), and OpenAPI contract (`tevvit-backend/contracts/openapi/openapi.v1.yaml`).
5. Create a dedicated Git branch: `git checkout -b feat/<TASK-ID>-<short-slug>`.
6. Mark the task `IN_PROGRESS` in `docs/planning/WORK_BREAKDOWN.md` and begin implementation with tests.
