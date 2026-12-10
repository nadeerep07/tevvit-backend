---
name: create-adr
description: >-
  Use this skill when documenting a new architectural decision or superseding
  an existing ADR under docs/decisions/.
---

# Create an Architectural Decision Record (ADR)

## Procedure
1. Read `docs/decisions/README.md` and inspect existing ADRs.
2. Never silently edit an `Accepted` ADR. To change an accepted decision, create a new ADR (`ADR-NNNN-<slug>.md`) that explicitly states `Supersedes: ADR-XXXX`.
3. Include all required sections: Decision ID, Title, Date, Status (`Proposed` or `Accepted`), Context, Options Considered, Selected Decision, Justification, Consequences, Risks, and Follow-Up Requirements.
4. Register the new ADR in `docs/decisions/README.md` and reference it in `PROJECT_CONTEXT.md` if it affects core invariants.
