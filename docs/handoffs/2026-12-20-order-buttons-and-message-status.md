# Order buttons and live WhatsApp status (2026-12-20)

Status: `Deployed` in build 202612200020. No database change.

## Why
First live template message (TST-000003): created 18:29:23 UTC, accepted by Meta on the first attempt, reported delivered 18:30:20 UTC. The worker checks every 2 seconds, so most of the ~55 seconds is after hand-over to Meta or on the way to the phone; the exact hand-over time was not recorded. The screen kept showing "Sending" because it never looked again.

## Changes
- Messages API returns `delivery_status` (SENT, DELIVERED, READ, FAILED). The message list checks every 3 seconds while a message is on its way, for at most 5 minutes.
- Worker logs `notification accepted by provider` with `waited_ms` and `request_ms`.
- Order screen: main next step in the bottom bar, other options in equal columns, no duplicate "Start Inspection", no repeated order number.
- The "Manual WhatsApp Share" box is hidden when the order sends automatically.

## Removed
The "Customer Communication Preferences" page under More in Workspace, with its tour step: its switches were never saved and its label did not follow the real setup. Message settings are in Business. The tour keeps its version, so nobody sees it again because of this.
