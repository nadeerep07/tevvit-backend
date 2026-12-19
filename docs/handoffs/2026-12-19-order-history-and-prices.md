# Handoff: order timeline, prices, loading and message count (2026-12-19)

Status: `Deployed` in build 202612192318. Reported by the founder from the live Workspace app.

- **Timeline.** Order history was kept only in API memory, so it was lost at every restart. It is now stored in `work_order_history` (tenant migration `00010`), with a backfill from the records of existing orders. Workspace and Business show the same timeline with who did what, prices and payments. The assigned technician, previously always null in the API, is now returned.
- **Prices.** Quotation lines were never stored, so parts and service showed 0 after a restart. They are now stored in `quotations.line_items`. An extra charge used to replace the agreed price; the form now shows agreed + extra = new total and sends every line. Replacing the whole price is a separate choice with a warning. Approving a price marks earlier approved ones `SUPERSEDED` ("Replaced"), and the payment status is recalculated against the new total.
- **Loading.** Buttons no longer show a spinner. A thin bar appears at the top of the screen, and refreshed lists show placeholders.
- **Message count.** The number is WhatsApp messages that did not reach the customer. It is now only on the bell, with a plain reason for each message and Try again, Dismiss or Dismiss all (`POST /organization/notifications/{id}/dismiss` and `/dismiss-failed`, status `SKIPPED`). The count clears once the list has been opened; new failures count again. "Seen" is kept per browser, not per user.

- **Declined extra charge.** Approved by the founder: staff can press "Continue at AED ..." on a Customer Rejected order (`continue_agreed_price`, back to APPROVED_WAITING_FOR_SERVICE). The server refuses it with 409 unless an earlier price was approved. The WhatsApp answer to Decline now says the shop will be in touch about the next step, not about collecting the item.
- **First answer counts.** After an approval, a later decline (or the reverse) changes nothing and answers 409. On WhatsApp the customer is told the button is no longer valid and to contact the shop. Staff are not told about the second tap.

- **Price form.** Production logs show two refused prices on 19 December (HTTP 400, total below zero: the discount was more than the charges) while the form showed 0.00 and no field error. Amounts now start empty, one amount is enough, and a too-large discount or a missing amount is explained in the form before anything is sent.

Evidence: full unit and PostgreSQL suites with `-race`, web typecheck, unit tests and three production builds. Chromium checks on phone and desktop sizes use a mocked API. Migration 00010 was tried up and down on rows like the two live orders. Not run: the live apps, a real iPhone.
