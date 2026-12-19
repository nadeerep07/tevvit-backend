# Handoff: Workspace tour fix and 12-step tour (2026-12-19)

**State**: `Tested` locally. Not committed, not deployed. Release is on hold until the founder has listed all changes.

## Causes
1. The tour id `shop-web-workspace-intro` fails the server rule `tourIDPattern` (dotted ids only), so every save returned 400. The Workspace swallowed the error and treated it as saved.
2. The intro card was offered each time `ready` became true, which happens on every order change and Sync.
3. Steps pointed at mobile-only elements, so desktop users saw only some of the 4 steps.

## Changes
- `packages/ui/src/product-tour/`: one offer per user and shop per page load; any answer is remembered in `sessionStorage`; no offer when progress cannot be loaded; saves run one at a time; steps can open a page (`route` + `onNavigate`); the visible desktop or mobile target is used; tour box no longer cut off at the screen edge.
- `apps/shop-web`: id `shop.introduction`, 12 steps, targets on both layouts, save/load errors no longer hidden. Booking-in step is hidden in read-only mode.
- `tevvit-backend` `producttour/domain`: IN_PROGRESS/NOT_STARTED no longer reopens a COMPLETED/SKIPPED tour.
- No migration and no API contract change.

## Verification
- Go unit tests, vet, gofmt, full PostgreSQL integration suite with `-race`: pass.
- Web typecheck, unit tests (ui 73, owner-admin 31, super-admin 1), three production builds: pass.
- Chromium replay at 1280x800 and 390x844 with a mocked API that applies the server id rule: pass.
- Not run: `apps/shop-web/e2e/workspace.spec.ts` (updated for the new behaviour), live server.

## Notes
- Everyone is offered the new tour once after release, because no earlier answer was ever saved.
- Business (`owner-admin`) and HQ (`super-admin`) have no tour yet.
- On phones the step box covers the first order in the "Open an Order" step (cosmetic).
