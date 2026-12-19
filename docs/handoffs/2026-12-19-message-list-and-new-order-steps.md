# Handoff: Message list and new-order steps (2026-12-19)

**State**: `Tested` locally. Not committed, not deployed. Release is on hold until the founder approves it.

## Messages waiting to be sent
- Dashboard shows one bar (count and number of customers) instead of a card per message. "View & send" opens a side panel with one row per message; tapping a name shows the full message and the other choices.
- Search (name, order number, last digits) and type filters appear when more than 6 messages wait. The list loads up to 100 and shows "100+".
- Cancel requests show the first 2, with "Show all".
- `MessageRepo.ListCustomerMessages` leaves out waiting messages that no longer fit the order: received (from ready for collection on), quotation (once decided or replaced), ready (once handed over). Rows stay stored as `AWAITING_REVIEW`; sending by id still works. No migration, no contract change.

## New order
- Four steps: Customer, Item, Problem, Check. Choosing or saving a customer moves on by itself. Optional fields are under "More details" on the last step. A service type question is skipped when the shop has only one.
- Closing a half-finished order asks first. Nothing is created before "Create order".
- `phone.ts` adds the country code from the organization's `country_code` (AE, SA, QA, KW, BH, OM, IN) and refuses UAE mobiles with a wrong length.
- Email was removed from the quick new-customer fields; it can still be added on the Customers page.
- The button is called "New Order" everywhere (was Intake / New Work Order / Book in).

## Verification
- Go unit tests, vet, gofmt, full PostgreSQL integration suite with `-race` (new test `TestPGCustomerMessages_OutdatedWaitingMessagesAreHidden`): pass.
- Web typecheck, unit tests (ui 83, owner-admin 31, super-admin 1), three production builds: pass.
- Chromium replay at 1280x800 and 390x844 with a mocked API, 24 waiting messages, full new-order flow, and the product tour: pass.
- Not run: Playwright e2e (helpers updated for the new steps), live server, real WhatsApp.
