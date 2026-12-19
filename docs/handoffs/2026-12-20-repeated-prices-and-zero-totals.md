# Repeated prices and zero totals on WhatsApp (2026-12-20)

Status: `Tested`, not deployed. No database change. Found on live order BUR-000003 (read-only checks).

## What happened

- Three prices were saved as 20.00 with a 20.00 discount, so the customer was asked to approve AED 0.00.
- Staff sent a price about once a minute and each WhatsApp message took about a minute to arrive. The customer always tapped a price that had just been replaced and got "no longer valid".
- Every second price used the "extra work is needed" wording, although nothing had been approved.

## What changed

- A price of zero is refused for customer approval (`400`, and explained in the form). Prices agreed with staff at intake may still be zero.
- A customer's answer to an older price counts for the newest one when the two are identical (lines, discount, VAT, total, note). If the newest price is different, nothing is approved and the answer names the new amount and points to the newest message (English and Arabic).
- The extra-charge wording is used only when the order already has an agreed price. The choice is stored with the message as `price_kind`; messages queued earlier keep the old rule.
- The price form says when a price is already waiting for the customer.
- Delivery reports for automatic answers are recognised. They used to get a 503, so Meta repeated them for two minutes. Answer ids are kept in `platform.whatsapp_answers` as `sent:<id>`.

## Not solved

The minute between Meta accepting a template and delivering it (53 to 93 seconds on live messages) is on Meta's side and the reason is not known. The worker sends within about two seconds.

## Tests

Go unit and PostgreSQL suites with `-race`, web type checks, unit tests and the Workspace build pass. Price form and tracking page browser checks pass on phone and desktop sizes. No real WhatsApp message was sent.
