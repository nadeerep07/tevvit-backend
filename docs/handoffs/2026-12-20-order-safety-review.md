# Order safety review (2026-12-20)

Status: `Tested`, not deployed. Adds tenant migration 00012 (`request_keys`, additive). A read-only check of all live orders found no damaged data.

## Server

- Price, customer answer, payment, inspection, status change, handover and order creation each run in one transaction with the order row locked (`Service.InOrderTx`, `WorkOrderRepo.InOrderTx`). Repository calls join the transaction through the context. Messages and alerts go out after the commit, with the outer context.
  - Before: several separate saves. Two actions at once could store a payment but answer 500, leave a price the customer never received, or store a handover on an order that stayed "ready".
- Idempotency keys are stored in the tenant schema instead of memory, so they survive a restart and work for simultaneous requests. A payment key with another amount, method or order gives 409 `PAYMENT_ALREADY_RECORDED`.
- `POST /work-orders/{id}/quotations` accepts `expected_version` (409 if the order changed) and `skip_customer_message`. `send_whatsapp` never had an effect and still has none, because the mobile app always sends `false`.
- Cancelling an order closes its open price. The tracking page offers a decision only while the order waits for one.
- Order details fail instead of hiding prices, payments or the customer when one of them cannot be read.
- Waiting price messages are skipped once the price was replaced or answered. Messages left `PROCESSING` for 15 minutes are sent again, and the worker finishes the current message when it is stopped. After a crash at the wrong moment a customer can therefore get one message twice.

## Workspace order screen

- Nothing typed for one order carries over to another, and a slow answer cannot show the wrong order.
- Sending again after a lost connection repeats the same request.
- Unticking WhatsApp really sends nothing.
- A payment above the open balance is stopped. Handover with an open balance needs "The customer will pay later".
- Saving an inspection with a technician no longer reports a false conflict.

## Known limits

- A recorded payment cannot be corrected or refunded in the app.
- A WhatsApp message is created just after the order is saved; if the server stops in that instant the order is right but has no message.
- The payment and handover checks are in the Workspace, not on the server, so older apps keep working.

## Tests

`tests/postgres_order_safety_test.go` runs a customer answer, a new price and two payments at once (15 rounds), double handover, repeated requests and waiting messages. With the transaction switched off, the first one fails with a payment that was stored but answered 500. Full Go suites with `-race`, web type checks, unit tests, the Workspace build and browser checks on phone and desktop sizes pass. No real WhatsApp message was sent.
