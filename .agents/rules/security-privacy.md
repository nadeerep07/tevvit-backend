---
trigger: model_decision
description: Enforce security, secret hygiene, WhatsApp webhook validation, and privacy boundaries across all Tevvit work.
---

# Tevvit Security & Privacy Rule
- Never commit secrets, `.env` files, keys, or real customer PII.
- Never send WhatsApp messages or emails to real customers during development or testing.
- WhatsApp webhooks must pass constant-time `X-Hub-Signature-256` verification, deduplication, and all 11 validation checks before mutating any quotation/work order. Never approve from plain text.
- Never expose customer work order photographs through public S3 URLs; use authorized tenant-prefixed presigned URLs.
- Never claim legal/regulatory compliance solely from technical controls.
