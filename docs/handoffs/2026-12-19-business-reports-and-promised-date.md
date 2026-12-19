# Handoff: Business reports, needs-attention list and promised date (2026-12-19)

Status: `Tested`, not committed, not deployed.

## What changed
- **Promised date**: tenant migration `00009` adds `work_orders.promised_on` (a calendar day in the shop's timezone) and `status_changed_at`. Optional `promised_on` on order creation; `PUT /api/v1/work-orders/{id}/promised-date` changes or clears it while work is open (409 `PROMISED_DATE_LOCKED` afterwards). Workspace: choice on the last step of New order, editable in the order, late label in lists.
- **Sales report**: `GET /api/v1/organization/reports/sales` (`dashboard:view_financial`, so owners only). Sums recorded payments in the shop's currency and timezone; payments in other currencies are counted as left out, never added. `include=payments` returns up to 10,000 rows for the CSV that opens in Excel.
- **Needs attention**: `GET /api/v1/organization/reports/needs-attention` (`payments:read`). Late; quotation unanswered for over 24 hours; ready or to be returned for over 3 days; handed over with a balance. An order appears once, under the first reason that applies.
- **Business overview** uses these figures. Before, collected money counted only fully paid orders among the latest 100 and ignored part payments. Managers no longer see money totals, following `docs/product/ROLES_AND_PERMISSIONS.md`.
- **Receipts and invoices** are shown as "Coming soon" only.

## Evidence
Go vet and unit tests; full PostgreSQL integration suite with `-race`, including `tests/postgres_reports_test.go`; migration 00009 up and down on 50 existing orders in a rolled-back transaction; web typecheck, unit tests and production builds; Chromium replay with a mocked API at 1280 and 390 px. Not run: Playwright e2e suite, live server.

## Notes
- For orders that exist before the migration, `status_changed_at` starts at their last update.
- The mobile app ignores the new fields; no change is required there.
