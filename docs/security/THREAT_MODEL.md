# Threat Model (STRIDE Summary)

| Threat ID | Threat Scenario | Impact | Primary Mitigations |
| :--- | :--- | :--- | :--- |
| **TM-01** | Cross-tenant data leak via `pgxpool` `search_path` persistence | Critical | Transaction-local `SET LOCAL search_path`, disabled cross-schema prepared statements, automated concurrent pool isolation tests |
| **TM-02** | Cross-tenant IDOR via guessed UUID or tampered `organization_id` header | Critical | Resolve tenant exclusively from authenticated session + verified `organization_memberships`; never trust client-sent org/role claims |
| **TM-03** | Forged Meta WhatsApp webhook approving a repair quotation | High | Constant-time `X-Hub-Signature-256` HMAC check, tenant `phone_number_id` lookup, signed versioned button payload, sender phone match, deduplication |
| **TM-04** | Replay / duplicate payment or webhook request | High | DB unique `idempotency_key` on payments and `webhook_message_id` on quotation responses inside ACID transactions |
| **TM-05** | Compromised refresh token reused by attacker | High | Refresh token rotation + reuse detection revoking entire `token_family_id` |
| **TM-06** | Shop Owner tampering with negotiated subscription price or feature flags | High | Subscription & entitlement endpoints strictly scoped to `platform_admin` JWT audience; server-side entitlement middleware |
| **TM-07** | Public exposure of customer work order photos on S3 | High | Private S3 bucket, tenant-scoped prefix `organizations/{org_uuid}/...`, short-lived presigned URLs after authorization check |
| **TM-08** | Stored XSS via tenant branding colours or customer notes | High | Hex colour regex validation, no custom tenant CSS/JS/HTML, React auto-escaping, strict CSP |
| **TM-09** | Super Admin privilege abuse accessing tenant PII | High | Mandatory MFA, distinct admin app/domain, no unrestricted tenant PII viewer by default, immutable `platform_audit_logs` |
