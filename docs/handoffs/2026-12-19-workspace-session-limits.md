# Handoff: Workspace session limits (2026-12-19)

Status: `Deployed` in build 202612191349. Approved by the founder on 2026-12-19.

- Workspace idle limit is 2 hours (was 30 minutes). Access token 15 minutes and absolute limit 12 hours are unchanged. HQ (10 min), Business (15 min) and mobile (30 min) are unchanged.
- Workspace accepts a refresh token again for 10 seconds after it was replaced, so reloading twice quickly does not sign staff out. The window starts at the first use and is not extended. Other apps have no allowance. A later replay still revokes the whole sign-in (`REFRESH_TOKEN_REUSED`).
- Trade-off: a stolen Workspace refresh token replayed inside those 10 seconds is not detected at that moment.
- `Logout` now revokes the whole token family instead of only the current session, so the allowance cannot revive a signed-out session.
- No migration and no API change.

Evidence: unit tests, and `TestPGSessionSecurity_WorkspaceQuickDoubleRefresh` against PostgreSQL (simultaneous refreshes, late replay, refresh after sign-out).
