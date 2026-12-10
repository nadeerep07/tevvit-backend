---
trigger: model_decision
description: Enforce honest test verification and synchronized documentation updates before marking any task complete.
---

# Tevvit Testing & Documentation Rule
- Never claim tests passed unless actually executed; report missing toolchains or blockers honestly.
- Never mark a feature `Implemented`, `Tested`, or `DONE` solely because a UI mockup or scaffold exists.
- **Timestamped Code-Change Logging**: Whenever you modify code, update `PROJECT_STATUS.md` (and `CHANGELOG.md` for notable changes) with the exact **date, time, and summary of what changed**. If you do **not** touch code (e.g., answering a question or read-only inspection), do **not** modify status/changelog `.md` files.
- Update `docs/planning/WORK_BREAKDOWN.md` accurately when completing milestones.
