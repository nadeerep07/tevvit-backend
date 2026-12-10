# Multi-Agent Handoff Protocol

Every agent completing a task or ending a working session must persist a handoff document under `docs/handoffs/<YYYY-MM-DD>-<TASK-ID>-<agent-role>.md`. Do not rely on transient chat history.

## Mandatory Handoff Template

```markdown
# Handoff: <TASK-ID> — <Short Title>

- **Date**: YYYY-MM-DD
- **Task ID**: T-XXX
- **Agent Role**: <agent-name>
- **Branch / Commit**: <branch-name>

## 1. Summary
Concise summary of what was accomplished.

## 2. Implemented Functionality
- Bullet list of completed capabilities.

## 3. Modified / Created Files
- `path/to/file` — purpose

## 4. API Contract & Database Migration Changes
- OpenAPI changes (or "None")
- Migration files added/modified (or "None")

## 5. Dependencies & Configuration Changes
- Packages added/updated with versions (or "None")
- New env vars added to `.env.example` (or "None")

## 6. Verification & Actual Test Results
- Exact commands executed and their real pass/fail output. Never fabricate results.

## 7. Security Considerations & Known Limitations
- Tenant isolation / auth notes and any remaining edge cases.

## 8. Outstanding Work & Required Follow-Up
- Next task IDs unblocked and specific instructions for the receiving agent.
```
