# WhatsApp Automation Requirements

## 1. Product Scope & Explicit Non-Goals

WhatsApp in Tevvit is strictly an **optional automated service notification and structured quotation approval channel** powered by the official **Meta WhatsApp Business Platform / Cloud API**.

**Explicitly Prohibited in Phase 1 (and by product design)**:
- General WhatsApp customer support chat inbox.
- Free-text chat composers or conversational bots.
- AI-generated replies.
- Incoming media or voice message management.
- Price negotiation inside the application (negotiations occur by phone or in person).

The entire work order workflow **must function 100% when WhatsApp is disabled**.

## 2. Four-Level Configuration Hierarchy

1. **Level 1 — Platform Feature Entitlement**: Tevvit Super Admin enables/disables the WhatsApp module and monthly usage caps for an organization.
2. **Level 2 — Organization Settings**: Shop Owner connects their shop-specific Meta WhatsApp Business sender, selects default mode (`AUTO`, `MANUAL`, `DISABLED`), and toggles optional notification events.
3. **Level 3 — Individual Work Order Preferences**: Authorized staff can override defaults for a specific work order (e.g., set to `DISABLED` or `MANUAL`).
4. **Level 4 — Customer Consent & Provider Rules**: Customer opt-in consent, valid E.164 phone number, and approved Meta template status are always enforced.

**Invariant**: Lower levels can never bypass a higher-level restriction.

## 3. Initial Notification Events

| Event Key | Trigger | Interactive Buttons |
| :--- | :--- | :--- |
| `WORK_ORDER_REGISTERED` | Work order created | None |
| `QUOTATION_SENT` | Initial quotation issued | `Approve Repair` / `Reject Quotation` |
| `REVISED_QUOTATION_SENT` | Revised quotation version issued | `Approve Repair` / `Reject Quotation` |
| `SERVICE_NOT_POSSIBLE` | Marked non-repairable after inspection | None |
| `READY_FOR_COLLECTION` | Service completed | None |

## 4. Structured Quick-Reply Validation Rules

Every incoming Meta webhook event for a quotation button response must pass **all 11 checks**:
1. Valid `X-Hub-Signature-256` HMAC signature (constant-time comparison).
2. Validated tenant integration identity (`phone_number_id` -> single organization).
3. Validated sender phone matches work order customer phone (E.164).
4. Valid signed/versioned button payload containing `quotation_id` and `quotation_version`.
5. Webhook `message_id` not previously processed (deduplication table).
6. Quotation exists in that tenant schema.
7. Quotation `version` matches the current active version.
8. Quotation status is `SENT` (not already `APPROVED`, `REJECTED`, `SUPERSEDED`, or `EXPIRED`).
9. Quotation has not expired (`expires_at > now()`).
10. Work order is in an eligible status (`AWAITING_CUSTOMER_APPROVAL`).
11. Transactional update records `approval_source = WHATSAPP_BUTTON`, timestamp, and audit event.

**Unstructured incoming messages** (e.g., "OK", "Yes", "How much?", voice notes) must **never** approve a quotation, trigger an auto-reply, or be stored as a chat transcript.

## 5. Delivery Tracking & Cost Transparency

- Track independent statuses: `QUEUED`, `SENT`, `DELIVERED`, `READ`, `FAILED`.
- Handle duplicate and out-of-order status webhooks safely (monotonic progression where `READ` is not downgraded to `SENT`).
- Never hardcode Meta per-message prices; display **estimated usage/cost** separately from **actual Meta billed expenses**.
- Account for ambiguous provider timeouts before retrying so customers are not spammed with duplicate messages.
