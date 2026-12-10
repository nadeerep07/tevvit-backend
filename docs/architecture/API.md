# API Architecture (`/api/v1`)

The authoritative machine-readable contract lives at [`contracts/openapi/openapi.v1.yaml`](../../contracts/openapi/openapi.v1.yaml).

## 1. REST Conventions

- **Base Path**: `/api/v1`
- **Content-Type**: `application/json; charset=utf-8` (file binaries upload directly to private S3 via presigned URLs).
- **Resource IDs**: UUIDv7 strings in paths (e.g., `/api/v1/work-orders/{id}`); human-readable references (e.g., `AME-000001`) are attributes and search filters.
- **State Transitions**: Explicit command sub-resources (`POST /api/v1/work-orders/{id}/transitions`, `POST /api/v1/quotations/{id}/responses`), never arbitrary `PATCH status`.
- **Idempotency**: State-mutating creation endpoints (`POST /work-orders`, `POST /work-orders/{id}/payments`, `POST /platform/organizations`) accept `Idempotency-Key` header (UUID).
- **Optimistic Concurrency**: Mutable aggregates expose integer `version` field / `If-Match` validation to prevent lost updates.
- **Pagination**: Cursor-based (`cursor`, `limit`, `next_cursor`, `has_more`) for operational lists; offset pagination permitted for bounded admin reports.
- **Timestamps**: RFC 3339 UTC strings (`2026-12-10T10:30:00Z`).
- **Money**: Explicit objects `{ "amount_minor": 15000, "currency": "AED" }`.

## 2. Standard Error Envelope

Every `4xx` / `5xx` error returns a consistent structure:

```json
{
  "error": {
    "code": "INVALID_STATE_TRANSITION",
    "message": "Cannot start service before customer quotation approval.",
    "request_id": "01945c1a-7b2e-7000-8a11-123456789abc",
    "details": [
      { "field": "action", "issue": "transition start_service not allowed from AWAITING_CUSTOMER_APPROVAL" }
    ]
  }
}
```

## 3. Endpoint Groups

- **Health**: `GET /healthz` (liveness), `GET /readyz` (DB connectivity readiness)
- **App Config**: `GET /api/v1/app-config` (Android/iOS version policy & maintenance status)
- **Auth**: `POST /api/v1/auth/login`, `POST /api/v1/auth/refresh`, `POST /api/v1/auth/logout`, `POST /api/v1/auth/logout-all`, `GET /api/v1/me`
- **Tenant & Branding**: `GET /api/v1/organizations`, `GET /api/v1/organization`, `PATCH /api/v1/organization/branding`
- **Customers & Categories**: `/api/v1/customers`, `/api/v1/service-categories`
- **Work Orders**: `/api/v1/work-orders`, `/transitions`, `/inspections`, `/quotations`, `/payments`, `/handover`, `/attachments/presign`
- **Quotations**: `POST /api/v1/quotations/{id}/responses`
- **Owner Admin**: `/api/v1/staff`, `/api/v1/reports/*`, `/api/v1/audit-logs`, `/api/v1/subscription`
- **Super Admin** (separate token scope): `/api/v1/platform/organizations`, `/subscriptions`, `/entitlements`, `/app-versions`, `/dashboard`
- **Webhooks** (signature-verified): `GET /api/v1/webhooks/whatsapp`, `POST /api/v1/webhooks/whatsapp`
