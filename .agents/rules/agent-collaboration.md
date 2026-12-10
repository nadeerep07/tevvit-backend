---
trigger: model_decision
description: Enforce multi-agent directory ownership, shared-file coordination, and handoff protocol when collaborating across Tevvit tasks.
---

# Tevvit Agent Collaboration Rule
- Respect task assignments and directory ownership in `docs/planning/WORK_BREAKDOWN.md` and `.agents/agents/*.md`.
- Coordinate before modifying shared files (`tevvit-backend/contracts/openapi/*`, `tevvit-backend/migrations/*`, `tevvit-web/packages/design-tokens/*`, root configs, `.github/workflows/*`).
- Never silently overwrite accepted ADRs (`docs/decisions/`) or canonical requirements (`docs/product/PRD.md`).
- Persist a structured handoff under `docs/handoffs/` following `docs/agents/HANDOFF_PROTOCOL.md` upon finishing a task.
