---
name: add-whatsapp-event
description: >-
  Use this skill when adding or modifying an automated WhatsApp template
  notification event or structured quick-reply handler in Tevvit.
---

# Add a WhatsApp Notification Event

## Procedure
1. Read `docs/product/WHATSAPP_REQUIREMENTS.md` and `docs/architecture/WHATSAPP_ARCHITECTURE.md`.
2. Confirm the event fits the non-chat notification scope (never add free-text chat or conversational bot replies).
3. Enforce the 4-level configuration hierarchy (Platform entitlement -> Org setting -> Work Order mode -> Customer consent).
4. Write `notification_records` (`QUEUED`, unique `idempotency_key`) and enqueue the River job inside the **same DB transaction** as the triggering domain change.
5. For interactive quick-reply buttons, include versioned signed payload validation and all 11 webhook checks.
6. Test exclusively against `WHATSAPP_PROVIDER=mock`; never send messages to real phone numbers during development.
