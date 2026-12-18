# T-402 Implementation & Verification Recovery

- **Date / Time**: 2026-12-13 20:44 IST
- **Task**: `T-402`
- **Repositories**: `tevvit-backend`, `tevvit-web`, `tevvit-mobile`
- **Outcome**: Implementation advanced; **T-402 remains BLOCKED**. This handoff separates current checkout results from the historical Phase C results in `2026-12-12-phase-c-auth-mobile-pwa-media-complete.md`.

## API contract synchronization

Inspected every `mux.Handle` registration in `internal/platform/httpserver/server.go` against the current OpenAPI paths. Ten mounted operations lacked definitions. Added documentation for recovery configuration/forgot/reset, `logout-other`, Owner/Manager staff password reset, organization notification listing/retry, attachment confirmation/list/delete. Corrected the already-present media presign request/response schemas to match the provider-signed grant and actual DTO. The new operations document methods, schemas, auth/audience and role requirements, validation/rate limits, and applicable error responses.

The additive contract is now `1.3.0`; both consumer `contracts.lock.json` files pin `1.3.0`. Updated the TypeScript recovery/notification/attachment DTOs and methods and aligned all three web recovery views with the server’s actual `recovery_mode`/`message` fields. Flutter now parses the same recovery response shape and exposes the attachment list operation using its existing attachment DTO. Added a source-level Go test requiring every mounted route path to exist in OpenAPI; the existing test also probes documented methods against the router.

## Permanent Playwright infrastructure

Added `tevvit-web/apps/shop-web/playwright.config.ts` and `e2e/` app suites, shared fixtures, a failure summary reporter, screenshot/trace/video/JUnit/HTML artifact settings, desktop Chrome project configuration for ports `3000`, `3001`, and `3002`, API readiness on `8080`, responsive viewport checks through `1440px`, and an opt-in fixture that provisions only `b2-qa-t402-*` local organizations. The E2E README documents environment variables and cleanup through `make cleanup-qa-orgs`.

The founder resolved Playwright installation: `pnpm-lock.yaml` is updated and Playwright `1.51.1`, Chromium `1161`, FFmpeg `1011`, and Chromium Headless Shell `1161` are installed. No dependencies or browser binaries were reinstalled in this follow-up. A Node `v22.24.0` binary from the existing npx cache was used for Playwright CLI operations due to the Node.js `26.9.0` Chromium issue; see the E2E README for the temporary workaround command.

Added `workflows.spec.ts` with four browser-driven paths: successful repair through inspection, quote v1 and revision v2, approval, service progression, partial/full payments, repaired handover and closure; customer rejection and return; unrepairable inspection and return; and cancellation with reason. Each UI mutation is followed by an authenticated `GET /api/v1/work-orders/{id}` assertion for persisted status, inspection, quotation versions/decisions, payment totals, handover and timeline. These are operational actions in the browser rather than checks that buttons or labels are visible. Other authenticated Shop/Business checks now provision their own disposable org and owner. The forced-password test resets the generated owner password through the local HQ API, verifies the mandatory gate, and completes the change in Workspace UI.

The workflow fixture requires `E2E_DISPOSABLE_DATABASE=tevvit_t402`, `E2E_CREATE_FIXTURES=1`, and local HQ credentials. It creates a disposable organization, owner, and service category for each workflow. Added backend script `scripts/t402-e2e-stack.sh` to create a separate PostgreSQL 17 `--rm` container/database on port `55432`, migrate it, bootstrap only `admin@t402.local`, and run the API against it. The stack has no Docker volume and its `down` command removes only its explicitly labeled container; no broad QA cleanup command was used. The script never contacts the existing `tevvit-postgres` / `tevvit_dev` database, and tests do not modify NidTech or existing customer rows.

## Current checkout verification

| Gate | Current result | Evidence / blocker |
|---|---|---|
| Go race suite `go test -race -count=1 ./...` | **PASS** | Passed after local listener access was allowed. The sandbox-only run had failed because `httptest` could not bind `[::1]:0`. |
| OpenAPI route synchronization | **PASS** | Included in the Go suite; all mounted path declarations are documented and documented methods are probed. |
| OpenAPI syntax/version | **PASS** | Ruby YAML parser accepted the contract; `54` path entries, version `1.3.0`. |
| Web typecheck `pnpm -r typecheck` | **PASS** | All three apps and workspace package scripts passed after excluding the separately managed Playwright project from app typechecking. |
| E2E typecheck `pnpm --filter @tevvit/shop-web e2e:typecheck` | **PASS** | Final TypeScript run reported zero errors for fixtures, reporters, app suites and workflow tests. |
| Playwright discovery | **PASS — 15 tests** | Used existing Node `v22.24.0` binary with installed Playwright; 15 tests listed across Workspace, Business and HQ projects. |
| E2E browser run | **BLOCKED BEFORE TEST EXECUTION** | Node 22 Playwright run failed global setup: `ECONNREFUSED 127.0.0.1:8080` at `/readyz`. Reported test outcomes: passed `0`, failed `0`, skipped `0`; no browser test executed. |
| Frontend dev servers | **STARTED, THEN STOPPED** | Shop `:3000`, Owner `:3001`, HQ `:3002` all became ready and returned HTTP `200`; they were stopped after verification. API was unavailable. |
| Shared UI tests | **PASS** | `pnpm --filter @tevvit/ui test`: 14 files, `61/61` tests. |
| Web production builds | **PASS** | Final `pnpm build`: all three Next.js applications compiled and completed static generation successfully. |
| Isolated PostgreSQL/API startup | **BLOCKED** | `scripts/t402-e2e-stack.sh up` reports Docker Desktop is not running. The isolated DB and admin/org/tenant fixtures were not created. |
| PostgreSQL integration | **BLOCKED** | `make test-integration` reports Docker daemon is not running. No integration tests executed. |
| Flutter analysis/tests | **BLOCKED** | `flutter analyze && flutter test` stops before analysis because FVM Flutter `3.50.0` cannot write `.../bin/cache/engine.stamp` and `engine.realm` (`Operation not permitted`). No reinstall or permission changes were attempted. |

The Flutter `FakeOperationsRepository` in `test/work_orders_bloc_test.dart` was updated to implement the new attachment-list method. Flutter analysis/tests remain blocked, so this final test-double adjustment has not been compiled or executed here.

Historical Phase C counts (`45/45` live PG, `54/54` Flutter, `27/27` temporary Playwright checks) remain historical and are not treated as results from this checkout.

## Maintainer commands to clear remaining gates

Start Docker Desktop, then create the isolated database and API:

```sh
cd tevvit-backend && ./scripts/t402-e2e-stack.sh up
```

Start all three web apps from separate terminals. Dependencies and browsers are already installed; do not reinstall. Configure values from `tevvit-web/apps/shop-web/e2e/.env.example` (the runner does not auto-load `.env.local`):

```sh
cd tevvit-backend && TEVVIT_TEST_DATABASE_URL='postgres://t402_e2e:t402-disposable-only-2026@127.0.0.1:55432/tevvit_t402?sslmode=disable' go test -tags=integration -race -count=1 -v ./tests/...
cd tevvit-web && pnpm -r typecheck && pnpm --filter @tevvit/ui test && pnpm build
cd tevvit-web/apps/shop-web && pnpm e2e:typecheck && pnpm e2e
cd tevvit-mobile && flutter analyze && flutter test
```

For Playwright on Node.js `26.9.0`, use the founder-verified temporary Node.js 22 invocation from `apps/shop-web`:

```sh
npx --yes --package=node@22 node node_modules/@playwright/test/cli.js test -c playwright.config.ts
```

The workflow fixture provisions unique temporary organizations/accounts and creates work orders through the UI, so no manual staged work orders are required. Run PostgreSQL integration tests only with `TEVVIT_TEST_DATABASE_URL` pointing at the isolated port `55432` database; `make test-integration` defaults to regular `tevvit_dev` and is unsuitable for this task. After test runs, discard the dedicated database and only its generated data with `cd tevvit-backend && ./scripts/t402-e2e-stack.sh down`. Do not use `make cleanup-qa-orgs` for this task.

## Documentation and recommendation

Updated `PROJECT_STATUS.md`, `WORK_BREAKDOWN.md`, `TESTING_STRATEGY.md`, the E2E README and isolated stack script. The approved commercial priority is recorded: live WhatsApp integration feasibility and first-client onboarding feasibility are P0 before Phase D; the independent T-214 WhatsApp workstream may continue. Historical evidence is explicitly labeled.

**Acceptance recommendation at 20:44: keep T-402 BLOCKED.** Contract sync, current Go race suite, web and E2E typechecks, 61 UI tests, three production builds, and 15-test discovery pass. The first browser attempt did not reach test execution because global setup could not reach the API; Docker/PostgreSQL and Flutter gates also remained unverified. Do not mark Phase C founder acceptance or begin Phase D on this evidence. T-214 remains the P0 independent commercial workstream.

## First live browser execution and remediation (2026-12-13 21:05 IST)

The founder subsequently started the disposable stack and frontend apps. I verified the T-402-labeled PostgreSQL container, database `tevvit_t402`, API readiness, and app HTTP responses before the suite. I did not run dependency installation or cleanup. After remediation, E2E TypeScript check passed with zero errors and the complete 15-test Playwright suite executed with one worker: **5 passed, 10 failed, 0 skipped** (2m24s). The two password visibility tests and recovery/PWA check passed; the disposable platform organization provisioning test passed. No failed test is counted as a pass.

Confirmed fixture/test defects:

- `E2E_FIXTURE_OWNER_PASSWORD=` is explicitly empty in `.env.example`. The fixture used nullish fallback, so it treated the empty value as the owner password; onboarding only provisions a password when the supplied value is nonempty. The generated owner therefore had no usable fixture credential. The fixture now trims and uses a strong fallback when the environment value is empty, and asserts the onboarding response email matches the requested account.
- `getByLabel(/password/i)` matched the password input and the accessible “Show Password” button. Password visibility test locators now target stable login input IDs; the production accessibility names and toggle remain intact.
- The Business lifecycle test runs on port `3001` but the shared helper targeted the Workspace password input. It now selects the Owner Admin login input based on the app port and handles the real mandatory password gate through the UI.

No backend authentication defect was confirmed. The owner onboarding logic hashes the supplied password and marks it temporary; the mandatory password-change gate remains enabled. The workflow helper completes the legitimate UI password change before using authenticated API setup or protected operations.

The live failure artifacts show Workspace login error `Failed to fetch`. The runner URLs and frontend origin use `127.0.0.1`, while the isolated API stack previously allowed only `localhost:3000`–`:3002` in CORS. This loopback-origin configuration mismatch is confirmed. The isolated stack now allows the matching `127.0.0.1` origins; E2E README instructs all three frontend dev servers to set `NEXT_PUBLIC_API_BASE_URL=http://127.0.0.1:8080`. At the post-run check, API `127.0.0.1:8080/readyz` was no longer reachable and API log contained fixture provisioning but no browser login requests. So the CORS mismatch is addressed in code/config, but a full rerun is still required to prove browser-to-API connectivity and reveal downstream workflow issues. HQ protected-page test also failed after login and must be re-evaluated on that rerun.

### Current status and next verification

- **Files changed in this remediation:** `tevvit-web/apps/shop-web/e2e/fixtures.ts`, `workflow-helpers.ts`, `workspace.spec.ts`, `business.spec.ts`, `hq.spec.ts`; `tevvit-backend/scripts/t402-e2e-stack.sh`; `tevvit-web/apps/shop-web/e2e/README.md`; and canonical status/testing/planning/handoff docs.
- **E2E typecheck:** PASS, zero errors after final locator/helper/config changes.
- **Playwright:** 15 executed: 5 passed, 10 failed, 0 skipped. Failure artifacts are under `tevvit-web/apps/shop-web/e2e/results/` and `e2e/report/`.
- **PostgreSQL integration:** not executed in this remediation. Fixture provisioning proved the disposable database/API worked for admin login and organization creation; it does not replace the required integration suite.
- **Flutter analyze/tests:** not executed in this remediation. The earlier 20:44 handoff records the external FVM cache permission blocker; this remains unverified here.
- **Missing staged fixtures:** no manual work orders/customer records are required. The tests create each disposable organization and perform customer/work-order intake through the UI. The isolated stack must be running and the three frontends restarted with the documented API URL before rerun.
- **Phase/priority:** T-402 remains BLOCKED; Phase C founder acceptance remains open; Phase D must not begin; T-214 remains the independent P0 commercial priority. No broad QA cleanup was run, and no NidTech or existing customer data was touched.

Founder rerun, from `tevvit-web` (separate terminals):

```sh
NEXT_PUBLIC_API_BASE_URL=http://127.0.0.1:8080 pnpm dev:shop
NEXT_PUBLIC_API_BASE_URL=http://127.0.0.1:8080 pnpm dev:owner
NEXT_PUBLIC_API_BASE_URL=http://127.0.0.1:8080 pnpm dev:admin
```

Then from `tevvit-web/apps/shop-web`:

```sh
set -a
source e2e/.env.example
set +a
pnpm e2e:typecheck
npx --yes --package=node@22 node node_modules/@playwright/test/cli.js test -c playwright.config.ts --workers=1
```

This uses the existing Node.js 22 package runtime workaround for Node.js 26.9.0 and existing Playwright/browser installations. Do not reinstall dependencies or binaries. Verify PostgreSQL integration only with the documented `tevvit_t402` DSN on port `55432`; never use default `make test-integration` (`tevvit_dev`).

## Final remediation result (2026-12-13 21:35 IST)

The 21:05 live result above is superseded by these final verification results. The API was launched within the same elevated command session as Playwright because local background processes are terminated at tool boundaries; the isolated PostgreSQL container and database were preserved. Frontends and API used `localhost`, matching the browser origin to the API host and keeping the HttpOnly refresh cookie same-site across ports.

### Confirmed causes and changes

- **Empty fixture password:** `.env.example` sets `E2E_FIXTURE_OWNER_PASSWORD=`. Nullish fallback treated empty string as a real password; onboarding only provisions a password when nonempty. Fixture now trims the override and uses the generated strong fallback. It verifies the returned owner email. The onboarding/password path itself was not a product defect.
- **Password locator collisions:** broad `getByLabel(/password/i)` matched password fields and their “Show Password” buttons. Login checks use stable input IDs; temporary password fields use their stable `name` inputs. Existing production accessible labels and visibility controls are unchanged.
- **App/host fixture mismatches:** Business lifecycle ran on Owner Admin but used Workspace login selectors; helper now selects the correct app input. E2E app/API URLs now consistently use `localhost`, correcting the different-site cookie behavior. Isolated CORS accepts both localhost forms.
- **Workflow synchronization:** real UI action locators and response waits now track the actual Workspace labels and wait for server mutation responses before persisted-state reads. The unrepairable path relies on the backend's inspection transition and checks the persisted reason.
- **Confirmed backend defect — handover types:** PostgreSQL mapping collapsed repaired delivery and customer-rejected return into generic values. Added `00004_preserve_handover_type.sql`, preserves specific domain values, and adds a repository unit regression. Playwright now verifies response and persisted type for repaired, rejected and unrepairable handovers.
- **Confirmed backend defect — inspection reason:** `InspectionRepo` did not write/read the already-supported reason field, so unrepairable reason vanished from persisted detail. Added `00005_persist_inspection_reason.sql`, repository persistence, and PostgreSQL integration regression.

Both migrations were applied using `DATABASE_URL` explicitly set to `tevvit_t402` at port `55432`; they were not applied to `tevvit_dev` or any founder organization. The isolated DB only accumulated generated `b2-qa-t402-*` organizations and test records. No cleanup was run.

### Final verification

| Gate | Result |
|---|---|
| E2E TypeScript | **PASS**, `pnpm e2e:typecheck`, zero errors |
| Playwright | **15 passed, 0 failed, 0 skipped**, one worker, about 1 minute |
| Persisted UI workflows | **PASS:** registration/intake, inspection including not-repairable reason, quotation create/revise/approve/reject, service progression, partial/full payment, ready for collection, handover, closure, cancellation and rejected/unrepairable returns |
| PostgreSQL integration | **45/45 PASS** using `TEVVIT_TEST_DATABASE_URL` against isolated `tevvit_t402` after migrations v4/v5 |
| Go race suite | **PASS:** `go test -race -count=1 ./...` |
| Flutter analysis | **PASS:** `flutter analyze`, no issues |
| Flutter tests | **54/54 PASS** |
| Fixture requirements | No manual staged records. Each mutating test provisions a fresh disposable organization; workflows create customers/work orders in the UI. |

### Exact remediation file set

- `tevvit-web/apps/shop-web/e2e/.env.example`
- `tevvit-web/apps/shop-web/e2e/README.md`
- `tevvit-web/apps/shop-web/e2e/fixtures.ts`
- `tevvit-web/apps/shop-web/e2e/workflow-helpers.ts`
- `tevvit-web/apps/shop-web/e2e/workflows.spec.ts`
- `tevvit-web/apps/shop-web/e2e/workspace.spec.ts`
- `tevvit-web/apps/shop-web/e2e/business.spec.ts`
- `tevvit-web/apps/shop-web/e2e/hq.spec.ts`
- `tevvit-backend/scripts/t402-e2e-stack.sh`
- `tevvit-backend/migrations/tenant/00004_preserve_handover_type.sql`
- `tevvit-backend/migrations/tenant/00005_persist_inspection_reason.sql`
- `tevvit-backend/internal/platform/postgres/tenant_repos.go`
- `tevvit-backend/internal/platform/postgres/handover_mapping_test.go`
- `tevvit-backend/tests/postgres_operational_integration_test.go`
- Canonical status, work breakdown, testing strategy, and this handoff.

The temporary Node.js workaround remains: from `tevvit-web/apps/shop-web`, load `e2e/.env.example`, run `pnpm e2e:typecheck`, then use `npx --yes --package=node@22 node node_modules/@playwright/test/cli.js test -c playwright.config.ts --workers=1`. This avoids the Node.js 26.9.0 Chromium extraction issue using Node.js 22.24.0. Dependencies and browsers were not reinstalled.

**Disposition:** engineering verification gates now pass, but T-402 remains open pending founder acceptance. Phase C acceptance remains open; Phase D must not begin. T-214 remains the separate P0 commercial priority.

## Engineering verification closeout and founder acceptance (2026-12-13 21:48 IST)

This section records the latest verification and supersedes any earlier blocker/result above. Earlier tables remain as chronological evidence of the remediation, not current status.

### Preserved evidence and repository change check

- The final Playwright `e2e/results/` and `e2e/report/` artifacts (JUnit XML, HTML report, screenshots, traces, videos, and failure summary) are preserved in the workspace and bundled at `tevvit-web/apps/shop-web/e2e/artifacts/t402-playwright-2026-12-13-final-pass.tar.gz` (2,334,834 bytes; SHA-256 `7c309fa4d5cca1c3aef6dfc4a3a78f8d860bea3dbb5e150aef3fb95f901558db`). The JUnit report records 15 tests, 0 failures, 0 skipped; `.last-run.json` says `passed` with no failed tests.
- Both tenant migrations are present in the backend working tree and appear as new untracked repository changes: `00004_preserve_handover_type.sql` and `00005_persist_inspection_reason.sql`. The associated implementation and regression coverage are present in `internal/platform/postgres/tenant_repos.go`, `internal/platform/postgres/handover_mapping_test.go`, and `tests/postgres_operational_integration_test.go`. No commit was created.
- The persistent Playwright source/config, tests, raw artifacts and archived bundle are present as web repository changes. These results use only disposable `tevvit_t402` and `b2-qa-t402-*` data; no NidTech, `tevvit_dev`, or existing customer record was altered. No broad cleanup was run.

### Current web verification and API compatibility

- Re-ran `pnpm -r typecheck`: **PASS** across the web workspace and all three applications.
- Re-ran `pnpm --filter @tevvit/ui test`: **61/61 PASS**, 14 test files.
- Re-ran `pnpm build`: **PASS** for Shop, Owner Admin and HQ production builds. The first sandbox attempt could not resolve `fonts.googleapis.com`; the network-enabled retry completed all three builds successfully.
- OpenAPI remains at `1.3.0`, with web/mobile contract lock pins aligned. The canonical contract already supports the corrected persistence: `HandoverType` includes `DELIVERED_REPAIRED`, `RETURNED_UNREPAIRED`, `RETURNED_REJECTED`; `CreateInspectionRequest.reason` is accepted (up to 500 characters and required by rule for nonrepairable inspections), while `WorkOrderInspection.reason` is nullable on reads. No contract change is needed for the mapper and repository fixes. Route/contract synchronization and YAML parsing pass.
- Current engineering gate totals: E2E typecheck zero errors; Playwright **15 passed / 0 failed / 0 skipped**; isolated PostgreSQL integration **45/45**; Go `-race` all packages pass; Flutter analysis has no issues and Flutter tests **54/54**.

### Regular development database migration

The safe `tevvit_dev` migration procedure is documented in [`POSTGRES_INTEGRATION_VERIFICATION.md`](../operations/POSTGRES_INTEGRATION_VERIFICATION.md#43-safe-procedure-for-regular-tevvit_dev-documented-not-executed-for-t-402). It requires an explicit local target check, custom-format backup, migration status and dry-run review, and then the fleet migrator. **It has not been run against `tevvit_dev`;** v4/v5 were applied only to `tevvit_t402`.

### Phase C founder acceptance checklist

Founder decision is still outstanding; engineering has not marked acceptance. Review and decide each item explicitly:

- [ ] Review the 15/15 Playwright report and inspect representative saved screenshots/traces for the verified browser flows.
- [ ] Review the 45/45 isolated PostgreSQL result and confirm the two persistence fixes and migrations are acceptable.
- [ ] Review the 61/61 shared UI result, three production builds, and Flutter analyze + 54/54 tests.
- [ ] Accept or return the Phase C experience after reviewing the Stitch fidelity/brand presentation and the documented known external gates below.
- [ ] Record founder acceptance or requested changes. Until then, Phase C acceptance stays open, T-402 stays `BLOCKED`, and Phase D does not start.

### Remaining acceptance gates

- **Physical-device compatibility:** install and exercise the PWA on physical iPhone/iOS Safari and Android/Chrome, including install prompts, camera/gallery capture, responsive layouts, and return-from-background behavior. Current browser suite is desktop Chromium with responsive viewports, not physical-device verification.
- **Visual design and brand:** founder visual review against Stitch references on mobile and desktop; provide/approve official Tevvit logo and PWA icon assets. Provisional assets and automated responsive checks do not close brand sign-off.
- **External providers:** live Cloudinary signed upload/delivery verification needs approved provider credentials; live Meta WhatsApp send, delivery webhook and structured quick-reply verification requires Meta sandbox/business credentials and remains within independent T-214. External sends were not performed here. Email recovery delivery also needs a configured delivery provider/end-to-end check.

### Workspace mirror permission note

Canonical documentation updates are in `tevvit-backend/docs/`. The workspace documentation sync copied the canonical docs/status successfully but reported `rsync` metadata/unlink permission errors while updating the `.agents` mirror (`utimensat` / `unlinkat`, operation not permitted). The mirror permission issue is recorded; filesystem permissions were not changed. No T-214 implementation files were edited as part of this closeout.
