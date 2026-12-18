# WhatsApp Automation Architecture

## 1. Outbound Notification Dispatch (Transactional Outbox via River)

Work order state transitions **never** call Meta's HTTP API synchronously. Instead, inside the same PostgreSQL transaction as the domain mutation, the application writes a `notification_records` row (`status = QUEUED`, unique `idempotency_key`) and inserts a River background job.

```mermaid
sequenceDiagram
    participant Staff as Receptionist / Tech
    participant API as Go API
    participant PG as PostgreSQL
    participant WRK as River Worker
    participant META as Meta Cloud API

    Staff->>API: POST /api/v1/work-orders/{id}/quotations
    API->>PG: BEGIN TX
    API->>PG: INSERT quotation v1 + UPDATE work_order status
    API->>PG: Check 4-level WhatsApp hierarchy
    API->>PG: INSERT notification_records (QUEUED, idempotency_key)
    API->>PG: INSERT river_job (SendWhatsAppNotification)
    API->>PG: COMMIT TX
    API-->>Staff: 201 Created (Immediate, non-blocking)

    WRK->>PG: Claim river_job + Load tenant encrypted credentials
    WRK->>META: POST /{phone_number_id}/messages (Approved Template + Signed Button Payload)
    alt 200 OK
        WRK->>PG: UPDATE notification_records SET status='SENT', provider_message_id=...
    else 4xx Non-Retryable
        WRK->>PG: UPDATE notification_records SET status='FAILED', failure_reason=...
    else Network Timeout (Ambiguous)
        WRK->>PG: Mark AMBIGUOUS_TIMEOUT; apply bounded retry policy with caution
    end
```

## 2. Inbound Webhook Processing (Structured Approvals & Delivery Receipts)

```mermaid
flowchart TD
    W1["POST /api/v1/webhooks/whatsapp"] --> W2["Verify X-Hub-Signature-256 (Constant-Time HMAC)"]
    W2 -->|Invalid| W_ERR["401 Unauthorized + Security Log"]
    W2 -->|Valid| W3["Resolve phone_number_id -> platform.whatsapp_integrations"]
    W3 --> W4{"Event Type?"}
    W4 -->|Delivery Status| W5["Deduplicate & Monotonically Update notification_records (SENT->DELIVERED->READ/FAILED)"]
    W4 -->|Interactive Quick-Reply Button| W6["Verify Signed Payload (quotation_id, version, action)"]
    W6 --> W7["Validate Sender Phone, Active Version, Status=SENT, Not Expired, Not Duplicate"]
    W7 -->|Valid| W8["TX: Insert quotation_response + Update Quotation & Work Order + Audit Log"]
    W7 -->|Stale / Invalid| W9["Log Ignored Reason (No Work Order Mutation, No Auto-Reply)"]
    W4 -->|Free-Text / Media / Voice| W10["Ignore Without Storing Chat Content or Replying"]
```

### Implementation status (2026-12-18)

Implemented in `whatsapp.WebhookHandler` and `postgres/whatsapp_webhook.go`, with these differences from the diagram:

- One platform-wide sender is supported. Events whose `phone_number_id` differs from `WHATSAPP_PHONE_NUMBER_ID` are ignored. Per-shop senders (`platform.whatsapp_integrations`) do not exist yet.
- Delivery state is stored on `notification_outbox` (`delivery_status`). A `failed` callback dead-letters the job so staff can retry it.
- Button payloads are versioned but not signed. Authenticity relies on Meta's HMAC plus the sender phone matching the customer.
- Duplicate taps are rejected by quotation status rather than by a message-id table.
- **Outbound gap**: no domain event enqueues notifications yet, so the worker has nothing to send.

## 3. Local Development Safety

When `WHATSAPP_PROVIDER=mock`, `internal/platform/integrations/whatsapp` logs structured mock dispatches without making outbound HTTP requests to Meta. No live customer can ever be messaged from local or CI environments.
