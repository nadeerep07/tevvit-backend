# T-402 Follow-up — First-Login Tour Choice

- **Date / Time**: 2026-12-14 01:17 IST
- **Scope**: Founder-requested Shop Web product-tour onboarding behavior.
- **Status**: Implemented; unit/build/typecheck gates pass. Mutating Playwright acceptance is blocked because the configured disposable-stack HQ fixture credential is rejected. T-402 remains BLOCKED.

## Requested behavior and implementation

- Shop no longer launches its intro tour automatically after first login. Once dashboard data and tour eligibility are ready, it presents an in-app choice card with **Start tour**, **Mark as done**, and **Maybe later**.
- **Start tour** launches the existing permission-filtered, read-only walkthrough and persists `IN_PROGRESS` as the user advances.
- **Mark as done** persists `COMPLETED`, so the intro offer stays dismissed on later logins.
- **Maybe later** closes the card for the current browser session without writing progress; it can be offered again after reload. The persistent Help area remains available.
- Help → Guided Walkthroughs now offers **Start Workspace Tour** and **Mark as done**. Starting remains available after completion; marking done records completion and confirms the choice.
- The intro offer is styled with the shared product-tour CSS imported by Shop's root layout.

## Files changed

- `tevvit-web/packages/ui/src/product-tour/product-tour-provider.tsx`
- `tevvit-web/packages/ui/src/product-tour/product-tour-intro-card.tsx` (new)
- `tevvit-web/packages/ui/src/product-tour/product-tour.css`
- `tevvit-web/packages/ui/src/product-tour/product-tour-controller.ts`
- `tevvit-web/packages/ui/src/product-tour/__tests__/product-tour-components.test.tsx`
- `tevvit-web/packages/ui/src/product-tour/__tests__/product-tour-controller.test.ts`
- `tevvit-web/apps/shop-web/src/features/operations/mobile-more-hub.tsx`
- `tevvit-web/apps/shop-web/e2e/workflow-helpers.ts`
- `tevvit-web/apps/shop-web/e2e/workspace.spec.ts`
- `tevvit-backend/docs/product/PRODUCT_TOUR_REQUIREMENTS.md`
- `tevvit-backend/docs/engineering/TESTING_STRATEGY.md`

## Verification

- UI package Vitest: **62 passed across 14 files**.
- Shop Web `typecheck`: **PASS**.
- Shop Web `e2e:typecheck`: **PASS**.
- Shop Web production build: **PASS** (Next.js 15.5.29; compiled, type/lint checks and static generation completed).
- Live non-mutating Playwright stylesheet regression: **1 passed, 0 failed, 0 skipped** after the final UI changes.
- Playwright test discovery: **18 tests**.
- Targeted first-login workflow: **1 failed before organization provisioning or browser sign-in** because the configured platform-admin fixture login was rejected. It did not exercise the new choice flow, and is not counted as a product failure or pass. No disposable organization was created by that attempt. Failure artifacts are in `tevvit-web/apps/shop-web/e2e/results/workspace-first-login-offe-48936-start-and-mark-done-choices-workspace-chromium/`.

## Remaining gate

Re-run the targeted browser workflow when the local `tevvit_t402` API accepts the `E2E_HQ_EMAIL` / `E2E_HQ_PASSWORD` configured in `apps/shop-web/e2e/.env.example`. The last run failed at the platform-admin fixture login. Do not treat the UI tests/build as proof of browser acceptance. The founder's actual browser session also remains inaccessible, and T-402 remains blocked pending its existing-session/runtime and authentication acceptance checks. No DB records, T-214 files, or Phase D work were changed.
