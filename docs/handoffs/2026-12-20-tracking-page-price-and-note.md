# Price details and note on the tracking page (2026-12-20)

Status: `Tested`, not deployed. No database change.

- The "Note for the customer" in the quotation form was saved but never shown. The public tracking response now has `notes`, `lines`, `discount_amount` and `tax_amount` in `active_quotation`.
- The parts are left out if they do not add up to the total, so the customer never sees contradicting amounts. Older quotations without stored lines use their service and parts charges.
- Inspection findings, notes and estimates are not in the response; `TestPGOrder_TrackingPageShowsPriceAndNote` checks this.
- Before this change no live quotation had a note, so no older internal note becomes visible.
- WhatsApp messages are unchanged: they show the total only, because the wording is approved by Meta.
