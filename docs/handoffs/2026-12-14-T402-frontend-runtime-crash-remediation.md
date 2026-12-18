# T-402 Frontend Runtime Crash Remediation

- **Date / Time**: 2026-12-14 00:55 IST
- **Task**: T-402 founder acceptance blocking runtime crash
- **Disposition**: Two local development cache hazards were fixed and targeted verification passes. **T-402 remains BLOCKED** until the founder's actual existing Chrome session and authenticated navigation are verified. No database, dependencies, or T-214 implementation were changed.

## Root cause

The Next.js runtime error (`Cannot read properties of undefined (reading 'call')`) is consistent with a Webpack runtime loading stale/mismatched chunk modules. Two causes were confirmed:

1. **Production and development output collision.** All three apps used Next's default `.next/` output for both `next dev` and `next build`. The production builds had run while the founder's dev servers were running. The earlier live browser evidence showed the dev servers still returning HTML while their referenced development assets (`layout.css`, `main-app.js`, `app-pages-internals.js`, and `app/page.js`) returned 404. A cached HTML/chunk map and missing/replaced chunks can leave Webpack requesting module IDs that the current runtime does not contain.
2. **Shop service worker cached mutable development chunks.** `apps/shop-web/public/sw.js` cached every `/_next/static/` URL, including localhost's versionless Webpack chunks. In an isolated persistent Chromium context, the old worker cache contained `app-pages-internals.js` and `polyfills.js`. Those mutable development URLs can retain code from a different compilation and produce a stale-runtime failure after rebuilds.

No shared-package or dependency version mismatch was found. Shop, Owner Admin, and HQ all resolve Next.js `15.5.29` and React `19.3.1`; all have the same Next transpile-package setup and no custom webpack override. No dependency upgrade was made.

## Changes

- Added a development-only `distDir` of `.next-dev/` in all three apps. Production builds continue to use `.next/`. Added `.next-dev/` to the web repository ignore rules.
- Shop's local service worker now uses a distinct cache version on localhost, skips waiting for a local update, purges the legacy cache on activation, and bypasses all `/_next/static/` requests in local development. Production cache behavior remains unchanged.
- Added `local service worker purges legacy chunks and never caches Next.js development assets` in `apps/shop-web/e2e/workspace.spec.ts`. It seeds a legacy cached Webpack URL, installs the updated worker, reloads the page, and asserts that the old cache and all cached Next assets are gone.
- Updated the E2E README with the separate dev/build output rule and local service-worker behavior.
- Stopped only the three verified Next dev process trees. Removed only the three apps' ignored/generated `.next` and `.next-dev` directories, then restarted Shop, Owner Admin, and HQ with `NEXT_PUBLIC_API_BASE_URL=http://localhost:8080/api/v1`. No application source outside the items above was changed.

## Verification evidence

- `pnpm -r typecheck`: **PASS**, exit 0; all configured package/app typecheck scripts passed (10 of 11 workspace projects expose the script; three apps ran `tsc --noEmit`).
- `pnpm e2e:typecheck`: **PASS**, exit 0.
- `pnpm build`: **PASS**, Shop, Owner Admin, and HQ all completed production builds while their dev servers remained running. For each app, both `.next/` and `.next-dev/` existed afterward, and the dev servers continued returning HTTP 200.
- Targeted Playwright regression: **1 passed, 0 failed, 0 skipped**, run twice, including once after the concurrent production build. The existing 15/15 acceptance artifact remains preserved at `e2e/artifacts/t402-playwright-2026-12-13-final-pass.tar.gz`. The targeted report is archived at `e2e/artifacts/t402-runtime-crash-2026-12-14-targeted.tar.gz` (SHA-256 `110b55ba81e276a6d4ce6807a00d3f1f1c59794d984f5e52ffe37ef66152b220`).
- Fresh Chromium contexts for all three apps: login form hydrated, password visibility toggle and recovery dialog worked; `/reset-password`, reload, and return-to-root each returned HTTP 200. Captured **zero** browser console errors, page exceptions, failed requests, and non-2xx responses after allowing each route to settle.
- Isolated persistent Playwright profile: repeated the same route/refresh checks across all three apps. In Shop, seeded a simulated previous-session `tevvit-workspace-shell-v1` stale chunk, then confirmed the updated worker removed it; no Next chunks were cached and no browser errors or failed requests occurred.
- Dev-server logs after production builds and browser navigation show only successful compilation and `GET /` / `GET /reset-password` / `GET /offline` 200 responses; no runtime or compilation errors.
- API health/readiness remained 200 and the regular database was not changed by these browser checks. WhatsApp provider remains mock and no worker was started.

## Verification limitations and current status

- A fresh Chromium context did not reproduce the crash after clean server restarts. The stale module/cache mechanism itself was reproduced and is now covered by the regression test.
- The actual founder Chrome profile could not be inspected: the computer-use bridge reported “Computer Use permissions are not granted,” Chrome exposed no local DevTools listener on ports 9222/9223, and no browser tabs were available through the bridge. The persistent Playwright profile is a controlled session simulation, not the founder's profile.
- No approved password for an existing account was supplied, and no account was reset, guessed, or created. Thus successful login, authenticated route transitions, and refresh inside the founder's actual authenticated browser session remain unverified. Login and recovery UI interactions were tested without credentials.
- One initial smoke script navigated away before route chunks settled and recorded `ERR_ABORTED` requests caused by that test navigation. The settled rerun recorded no failed requests or HTTP errors.

**Founder follow-up required:** open/reload each existing Chrome app tab so the local service-worker update can activate, then verify sign-in, authenticated navigation, refresh, and route transitions. Keep T-402 blocked until that session check passes. Do not begin Phase D; T-214 remains on hold.

## Follow-up from founder screenshot (2026-12-14 01:04 IST)

The new screenshot shows an authenticated Shop workspace with the “Fast Work Order Intake” guided tour open; it is not the blank Next.js exception screen from the earlier screenshot. The workspace shell rendered, while the tour overlay/card appeared as unstyled, normal-flow content near the bottom of the viewport.

**Confirmed UI defect:** the shared UI package exports `@tevvit/ui/product-tour.css`, and the tour components use its `.tevvit-tour-overlay` and `.tevvit-tour-tooltip` classes, but Shop's root layout did not import that stylesheet. This explains the unpositioned overlay, missing backdrop, and browser-default tour buttons in the new screenshot. Added the stylesheet import to `apps/shop-web/src/app/layout.tsx`.

Added a Playwright regression in `apps/shop-web/e2e/workspace.spec.ts` that checks computed styles for fixed overlay/tooltip positioning and the white tooltip background. Targeted run: **1 passed, 0 failed, 0 skipped**. Shop `typecheck` and E2E `typecheck` both pass. Fresh headless Chromium smoke loaded `localhost:3000`, `:3001`, and `:3002`; all produced their login page with zero console errors, page exceptions, failed requests, or non-2xx responses. A separate login UI test did not reproduce the runtime error but failed an existing forgot-password dialog input assertion; it is not counted as a passing verification.

The actual Chrome access bridge is still unavailable. Therefore this confirms and fixes the screenshot's tour styling defect, but does not establish the cause of the earlier `Cannot read properties of undefined (reading 'call')` in the founder's existing tab. T-402 remains **BLOCKED** pending direct existing-tab/reload/authenticated navigation verification. No database, T-214, or Phase D changes.
