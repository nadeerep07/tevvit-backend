# Critical Acceptance Criteria (Phase 1)

Every scenario below must be backed by automated tests (backend integration, tenant isolation, API contract, Web E2E, or Flutter tests) before Phase 1 release sign-off.

## 1. Multi-Tenancy & Security
- **AC-01**: Shop A cannot read, list, update, or delete any customer, work order, quotation, payment, or file belonging to Shop B (even when guessing valid UUIDs).
- **AC-02**: A user without active membership in Organization B receives `403 Forbidden` when attempting to switch to or query Organization B.
- **AC-03**: Concurrent requests across multiple tenants sharing the same `pgxpool` connection pool never leak tenant schema context (`search_path`) between transactions.
- **AC-04**: Direct API calls attempting to bypass disabled feature entitlements (e.g., triggering WhatsApp when platform entitlement is off) fail with `403 FEATURE_NOT_ENTITLED`.
- **AC-05**: A Shop Owner attempting to mutate their negotiated subscription price, billing interval, or usage limits via API receives `403 Forbidden`.
- **AC-06**: Logging out invalidates the server-side refresh session and clears sensitive client state (web cookies/query cache; Flutter secure storage/BLoC state).

## 2. Work Order, Reference ID & Concurrency
- **AC-07**: 50 concurrent work order creations in the same organization produce 50 strictly unique, gap-controlled reference IDs with zero duplicates or deadlocks.
- **AC-08**: Changing an organization's reference prefix only affects newly created work orders; historical references remain unchanged.
- **AC-09**: Invalid work order state transitions (e.g., `RECEIVED` -> `READY_FOR_COLLECTION` or `CUSTOMER_REJECTED` -> `SERVICE_IN_PROGRESS`) fail safely with `409 INVALID_STATE_TRANSITION`.
- **AC-10**: A rejected quotation cannot start service; a superseded or expired quotation cannot be approved by webhook or staff.
- **AC-11**: Duplicate payment requests with the same `Idempotency-Key` return the original payment record without creating duplicate ledger rows.

## 3. WhatsApp & Background Jobs
- **AC-12**: Complete work order lifecycle (registration -> inspection -> quotation -> manual phone/in-person approval -> repair -> payment -> handover -> close) succeeds with WhatsApp disabled.
- **AC-13**: Work orders with WhatsApp mode `DISABLED` never enqueue outbound WhatsApp jobs.
- **AC-14**: Duplicate Meta webhook deliveries for the same `Approve Repair` button event process the approval exactly once.
- **AC-15**: Plain-text incoming WhatsApp messages ("Yes", "OK", "Proceed") never approve a quotation or enqueue an automated reply.
- **AC-16**: Simulated Meta API failures/timeouts leave the work order transition intact and mark only the notification job for bounded retry/failure.

## 4. Branding, Compatibility, Migrations & Recovery
- **AC-17**: Updating Organization A's branding (logo/colours) dynamically updates Organization A's web and mobile UI without affecting Organization B or requiring a new app build.
- **AC-18**: Older supported mobile app versions continue operating cleanly when additive fields or new enum values are introduced in `/api/v1`.
- **AC-19**: Forward database migrations succeed cleanly across existing populated tenant schemas.
- **AC-20**: Restoring a PostgreSQL backup restores both global `platform` metadata and `tenant_*` schemas consistently.
