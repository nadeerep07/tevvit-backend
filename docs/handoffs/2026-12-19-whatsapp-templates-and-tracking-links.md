# Handoff: WhatsApp templates, first production release, and tracking-link fixes (2026-12-19)

## Deployed (build 202612190055)
- 15 UTILITY templates (5 updates x English, English short, Arabic) with quick-reply and tracking buttons; `cmd/whatsapp-templates` submits them and reads their status.
- Customer cancel requests decided by staff; button and typed-message answers.
- Customer and work-order search by full phone number or last 4 digits.
- Migrations: tenant 00008, platform 00011.

## Observed in production (Tevvit Test Shop, TST-000001)
- Receiving a message and answering it through the Cloud API works ("hi" was answered).
- All 15 templates were still PENDING at Meta, so template sends fail with error 132001.
- READY_FOR_COLLECTION failed with "needs a tracking link": a Tevvit bug, independent of Meta approval.

## Fixed locally, NOT deployed
- Ready and handed-over messages now carry a tracking link for their template button. Links in the shop's own sentence are ignored.
- Sending a message no longer revokes links in earlier messages (`AddTrackingLink`). Staff rotate and revoke still end every link.
- Web sessions (`packages/api-client/src/session-keeper.ts`): expired tokens are renewed and the request repeated once; activity is reported on real input only, never for polling. Idle limits stay HQ 10, Business 15, Workspace 30 minutes. Replayed in Chromium against a mocked API. The Flutter app does not send the activity header either and still needs this.
- Checks run: gofmt, vet, unit tests, full PostgreSQL integration suite with `-race`.

## Open
- Messages sent while a template is unapproved fail after 5 attempts instead of waiting, and staff do not see the reason.
- Real template delivery and template button taps are unverified until Meta approves.
- One WhatsApp number is shared by all shops.
