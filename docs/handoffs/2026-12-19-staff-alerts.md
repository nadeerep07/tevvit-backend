# Customer changed their mind, and phone alerts for staff (2026-12-19)

Status: `Deployed` in build 202612192347. Delivery to a real phone is not yet verified.

## What changed
- **Second answer to a price.** The first answer still counts and the order does not change. If the customer then taps the other button (WhatsApp or tracking page), the shop gets a red notice on the Workspace home page and inside the order, with a call link and "Done". The customer is told that the shop has been informed (English/Arabic). A new price, or going back to the first answer, closes the notice.
- **Phone and computer alerts (web push)** for Workspace and Business: price approved, price declined, changed their mind, asked to cancel. Only customer actions send them. All active staff of the shop with alerts turned on receive them. Text holds the reference, item and amount, never the customer's name or number.
- Tapping an alert opens the order. Alerts stop on sign-out, "sign out other devices", password change or reset, and when a membership is no longer active.

## Data and API
- Platform migration `00014_push_subscriptions`, tenant migration `00011_customer_late_answers` (both additive).
- `GET /work-orders/late-answers`, `POST /work-orders/{id}/late-answer/resolve`, `GET /organization/push`, `POST /organization/push-subscriptions`, `POST /organization/push-subscriptions/remove`.
- Encryption (RFC 8291/8188) and VAPID (RFC 8292) use the Go standard library only. Devices are accepted only for Google, Apple, Mozilla and Microsoft push hosts.

## Setting
`WEB_PUSH_PRIVATE_KEY` (Parameter Store `/tevvit/prod/WEB_PUSH_PRIVATE_KEY`): base64url of a 32-byte P-256 private key. Without it the alert switch says alerts are unavailable and everything else works. Replacing it turns alerts off on every device until staff turn them on again.

## Limits
- iPhone: only from the home screen app, iOS 16.4 or newer.
- Not tested on a real iPhone or Android phone, nor through the real Google/Apple push services.
