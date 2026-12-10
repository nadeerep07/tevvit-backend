---
trigger: model_decision
description: Enforce Git branching, Conventional Commits, and safe merge practices for Tevvit.
---

# Tevvit Git Workflow Rule
- Follow `docs/engineering/GIT_WORKFLOW.md`: branch per task (`<type>/<task-id>-<slug>`), Conventional Commits (`feat(scope): ...`), small reviewable commits.
- Never force-push shared branches, discard another agent's changes, or auto-merge unresolved conflicts.
- Do not add an open-source license file without explicit founder approval.
