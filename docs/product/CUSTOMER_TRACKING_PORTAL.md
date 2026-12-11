# Tevvit Customer Service Tracking Portal (`track.tevvit.com`) & Communication Fallback

- **Status**: Planned Product Requirement (Phase 1 First-Client Delivery Priority)
- **Proposed Domain**: `track.tevvit.com` (e.g., `https://track.tevvit.com/t/<opaque_token>`)
- **Architectural Reference**: [ADR-0019](../decisions/ADR-0019-customer-tracking-portal-and-channel-independent-notifications.md) & [ADR-0014](../decisions/ADR-0014-optional-per-order-whatsapp.md)

## 1. Purpose & Business Rationale
The Customer Service Tracking Portal provides customers with a mobile-responsive, dynamically branded self-service status and quotation approval page that is **100% independent of Meta WhatsApp Cloud API availability**.

If an organization does not enable WhatsApp Cloud API, or if Meta onboarding/approvals are pending or temporarily disrupted, staff can still deliver a premium digital customer experience via a secure work-order tracking link shared through manual WhatsApp click-to-chat, SMS, email, or printed QR receipt.

## 2. Initial Phase 1 Capabilities (Smallest Secure Scope)
1. **Service Reference & Item Summary**: Displays the public reference ID (`AME-000001`), item name, brand/model (non-sensitive), and intake date.
2. **Live Service Progress**: Displays customer-safe milestone timeline mapped from the authoritative Work Order state machine (hiding internal staff notes and technician-only remarks).
3. **Active Quotation View**: Displays the current active quotation version, itemized/summary diagnosis, total amount in organization currency (integer minor units formatted with `AED`/Dirham symbol or ISO currency), and expiry timestamp.
4. **Version-Bound Quotation Approval / Decline**: Allows the customer to approve or decline the currently active quotation version via an explicit `POST` action with a separate version-bound confirmation token (never `GET`).
5. **Collection Readiness & Payment Summary**: Shows ready-for-collection status, agreed total, amount paid, and remaining balance due (without exposing internal accounting or cross-order customer ledger).
6. **Service Centre Contact**: Displays the organization's public business name, dynamic branding (logo + WCAG-checked primary/secondary colours), contact phone/WhatsApp link, address, and subtle *"Powered by Tevvit"* attribution.

## 3. Security & Privacy Architecture
- **High-Entropy Opaque Access Tokens**:
  - Generated server-side with `crypto/rand` (32 bytes / 256 bits, base64url-encoded).
  - Stored in the database **only as a SHA-256 hash** alongside `organization_id`, `work_order_id`, `expires_at`, and `revoked_at`.
  - Never derived from sequential IDs, reference IDs, phone numbers, or UUIDv7 timestamps.
- **Anti-Enumeration & Cross-Tenant Isolation**:
  - Every invalid, expired, revoked, or unknown token returns a uniform `404 Not Found` (or `410 Gone` without leaking tenant existence).
  - Token lookup resolves the single authorized `(organization_id, schema_name, work_order_id)` server-side and executes tenant reads inside `tenant.WithTenantTx` with `SET LOCAL search_path`.
  - Strict per-IP rate limiting on `/api/v1/public/track/*`.
- **Minimal PII Exposure**:
  - Never expose full customer phone number, email, address, internal staff notes, other work orders, or internal user IDs.
  - Display at most masked customer first name / initials if needed, or omit PII entirely.
- **Separate Version-Bound Approval Authorization (`POST` Only)**:
  - Quotation approval/decline is strictly forbidden via `GET` (prevents link previewers, antivirus scanners, or browser prefetching from accidentally approving a quote).
  - `GET /api/v1/public/track/{token}` returns a short-lived, single-version `approval_nonce` / `quotation_version` bound to the active quotation.
  - `POST /api/v1/public/track/{token}/quotations/{quotationId}/decision` validates the token, `quotation_version`, `approval_nonce`, and idempotency key inside a transaction, rejecting stale/superseded quotation versions (`409 Conflict`).
- **Expiry & Revocation**:
  - Default expiry: 30 days after work order reaches terminal state (`DELIVERED`, `CLOSED`, `CANCELLED`), or configurable per organization.
  - Staff (`OWNER` / `MANAGER` / `RECEPTIONIST`) can revoke and regenerate a tracking link at any time.

## 4. Manual WhatsApp Sharing Fallback (Official Click-to-Chat)
- Staff can generate a prepared customer message (localized to organization language/currency) containing the work order reference, status/quotation summary, and the `https://track.tevvit.com/t/<token>` link.
- The UI opens WhatsApp using the official click-to-chat URL (`https://wa.me/<e164_digits>?text=<url_encoded_message>`).
- The employee **manually sends** the message from their own WhatsApp Business / personal device.
- **Honesty & Tracking Invariant**:
  - Backend records the event strictly as `channel = WHATSAPP_MANUAL_SHARE`, `status = MANUAL_PREPARED` (recording who generated the share link and when).
  - Tevvit **never** claims automatic delivery, read receipts, or automated delivery tracking for manually shared messages.

## 5. Planned Task Breakdown & Dependencies
| Task ID | Title | Owner | Dependencies | Priority |
| :--- | :--- | :--- | :--- | :---: |
| `T-308` | Implement Customer Tracking Tokens, Public Read/Approval API (`/api/v1/public/track/*`) & Manual WhatsApp Share Builder | `backend-engineer`, `database-engineer`, `api-contract-engineer`, `security-engineer` | `T-301`, `T-302` | P0 |
| `T-309` | Build Mobile-Responsive `track.tevvit.com` Customer Tracking Portal & Staff Manual Share UI | `shop-web-engineer`, `design-system-engineer` | `T-308`, `T-205` | P0 |

### Acceptance Criteria (`T-308` & `T-309`)
1. `GET /api/v1/public/track/{token}` returns dynamically branded work order status & active quotation without exposing customer phone/email or internal notes.
2. Attempting approval via `GET` is rejected (`405 Method Not Allowed`); `POST` with mismatched or superseded quotation version returns `409 Conflict`.
3. Cross-tenant token tampering and brute-force enumeration return uniform `404` and are blocked by rate limiting.
4. Revoking a token immediately invalidates previous tracking URLs.
5. Staff can generate a `https://wa.me/...` share link when WhatsApp Cloud API is `DISABLED` or `MANUAL`, logged as `MANUAL_PREPARED` without claiming delivery.
6. Work order lifecycle completes end-to-end with zero external messaging providers enabled.
