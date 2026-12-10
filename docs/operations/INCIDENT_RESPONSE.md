# Incident Response Runbook

## 1. Severity Levels
- **SEV-1 (Critical)**: Suspected cross-tenant data leak, credential compromise, complete API/DB outage, or payment ledger corruption. Immediate response.
- **SEV-2 (High)**: Single-tenant outage, WhatsApp webhook processing failure, login degradation.
- **SEV-3 (Medium)**: Non-critical UI defect, delayed background jobs, single report export failure.

## 2. Immediate Containment Playbooks
- **Suspected Tenant Isolation Breach**: Immediately halt affected endpoint/deploy, preserve audit/request logs, inspect `platform.sessions` and DB logs, revoke affected sessions, notify founder immediately.
- **Refresh Token / Secret Compromise**: Revoke affected `token_family_id` or all sessions, rotate compromised key in SSM Parameter Store, restart API/worker.
- **WhatsApp Delivery Outage**: Pause `notifications` River queue (work orders continue working cleanly without WhatsApp), inspect Meta status/rate limits, resume with bounded backoff.
- **Post-Incident**: Write a blameless post-mortem with root cause, timeline, and preventive automated regression test.
