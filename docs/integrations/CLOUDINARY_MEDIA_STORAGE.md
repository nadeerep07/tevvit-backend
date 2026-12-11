# Cloudinary Media Storage Integration & Security Guide

**Status:** Backend Adapter & Unit Tests Implemented | **Live Cloudinary Verification: PENDING (Awaiting Credentials)**
**Package:** `tevvit-backend/internal/platform/integrations/media/`
**Provider Interface:** `media.MediaStorage` (`storage.go`, `cloudinary.go`, `mock.go`)

---

## 1. Architecture Overview

Tevvit abstracts all media storage behind the provider-independent `media.MediaStorage` interface so core domain modules (`work_orders`, `organizations`, `service_catalog`) never couple to Cloudinary SDKs, URLs, or credentials.

Key invariants:
- **Zero-secret client exposure:** `CLOUDINARY_API_SECRET` lives strictly on the backend and is never returned in `SignedUploadGrant`, API responses, or structured logs (`CloudinaryConfig.String()` redacts secrets).
- **Direct-to-provider signed uploads:** Web and Flutter clients request a short-lived `SignedUploadGrant` from the backend, then upload image bytes directly to Cloudinary using the signed parameters.
- **No persisted temporary URLs:** Only durable, provider-independent `AssetMetadata` (`provider`, `provider_asset_id`, `public_id`, `purpose`, `mime_type`, `size_bytes`, `is_public`) is stored in PostgreSQL. Signed delivery URLs and thumbnails are always generated on demand.
- **Graceful degradation:** If Cloudinary credentials are missing or unconfigured, `CloudinaryStorage` returns `media.ErrStorageUnavailable` cleanly without panicking, ensuring core work-order registration is never blocked.

---

## 2. Required Cloudinary Account Configuration

Provision a dedicated Cloudinary environment per deployment tier (`staging` and `production` must use separate clouds or isolated credentials) and inject the following environment variables via secret manager (never commit to Git):

| Environment Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `STORAGE_PROVIDER` | Yes (prod) | `mock` | Set to `cloudinary` in staging/production (`mock` is forbidden in production). |
| `CLOUDINARY_CLOUD_NAME` | Yes | — | Cloudinary Cloud Name (e.g. `tevvit-prod`). |
| `CLOUDINARY_API_KEY` | Yes | — | Cloudinary API Key (publicly safe identifier included in signed upload forms). |
| `CLOUDINARY_API_SECRET` | Yes | — | **SECRET** used exclusively server-side for upload/destroy/delivery HMAC/hash signing. |
| `CLOUDINARY_SIGNATURE_ALGORITHM` | No | `sha1` | `sha1` (Cloudinary default) or `sha256` (must match Cloudinary account signature setting). |
| `CLOUDINARY_UPLOAD_BASE_URL` | No | `https://api.cloudinary.com` | Override only for local proxies or test harnesses. |
| `CLOUDINARY_DELIVERY_BASE_URL` | No | `https://res.cloudinary.com` | Override only for custom CNAMEs or test harnesses. |

### Cloudinary Console Security Settings
1. **Strict Transformations:** Enable *Strict Transformations* or restrict unauthorized ad-hoc transformations on production accounts to prevent transformation quota abuse.
2. **Unsigned Uploads:** Keep unsigned upload presets **disabled** for all work-order purposes. All Tevvit uploads use server-signed parameters (`public_id`, `timestamp`, `type`).
3. **Authenticated Delivery:** Confirm the account permits `type=authenticated` assets and signed delivery URLs (`s--<sig>--`).

---

## 3. Signed Upload Security Model & Upload Policy

Before issuing a `SignedUploadGrant`, the backend enforces `media.UploadPolicy`:
- **Allowed MIME types:** `image/jpeg`, `image/png`, `image/webp` only. SVG (`image/svg+xml`), HTML, PDF, and arbitrary binaries are rejected with `ErrUnsupportedMIMEType`.
- **Maximum file size:** `10 MiB` (`10 * 1024 * 1024` bytes) by default; oversized files are rejected with `ErrFileTooLarge`.
- **Server-side signature generation:**
  1. Sort signable parameters alphabetically (`public_id`, `timestamp`, `type`).
  2. Concatenate as `key=value&...` + `CLOUDINARY_API_SECRET`.
  3. Hash with `SHA-1` (default) or `SHA-256` (`SignCloudinaryParams`).
  4. Return `SignedUploadGrant` containing `upload_url`, `timestamp`, `signature`, `public_id`, `folder`, `api_key`, `delivery_type`, `is_public`, `expires_at`, and `parameters` — **never** `api_secret`.

---

## 4. Authenticated vs. Public Asset Separation

Visibility is strictly determined by `AssetPurpose` (`storage.go`), enforced as a defense-in-depth invariant inside `CloudinaryStorage.BuildDeliveryURL`:

| `AssetPurpose` | Delivery Type | URL Pattern | Public Access |
| --- | --- | --- | --- |
| `WORK_ORDER_INTAKE` | `authenticated` | `.../image/authenticated/s--<sig>--/<transform>/<public_id>` | **NEVER** |
| `WORK_ORDER_DAMAGE` | `authenticated` | `.../image/authenticated/s--<sig>--/<transform>/<public_id>` | **NEVER** |
| `WORK_ORDER_INSPECTION` | `authenticated` | `.../image/authenticated/s--<sig>--/<transform>/<public_id>` | **NEVER** |
| `WORK_ORDER_PROGRESS` | `authenticated` | `.../image/authenticated/s--<sig>--/<transform>/<public_id>` | **NEVER** |
| `WORK_ORDER_COMPLETION` | `authenticated` | `.../image/authenticated/s--<sig>--/<transform>/<public_id>` | **NEVER** |
| `ORGANIZATION_LOGO` | `upload` | `.../image/upload/f_auto,q_auto/<public_id>` | Yes (intentional) |
| `SERVICE_CATEGORY_IMAGE` | `upload` | `.../image/upload/f_auto,q_auto/<public_id>` | Yes (intentional) |

- Even if a caller mistakenly sets `AssetMetadata.IsPublic = true` on a work-order purpose, `BuildDeliveryURL` checks `asset.Purpose.IsPublic() && asset.IsPublic`, guaranteeing customer repair photos can never receive public `/image/upload/` URLs.
- **Thumbnails:** `BuildThumbnailURL` applies `c_fill,w_320,h_320,f_auto,q_auto` while preserving authenticated vs. public separation.

---

## 5. Tenant-Scoped Non-PII Folder Layout

All assets are stored under a deterministic, tenant-scoped, non-PII hierarchy:

```text
tevvit/<org_hash>/<purpose>/<asset_id>
```

- `<org_hash>`: 24-character lowercase hex prefix of `SHA-256("tevvit-org:" + organization_id)`. Raw shop names, customer names, phone numbers, emails, and work-order reference strings **never** appear in storage paths.
- `<purpose>`: Lowercase `AssetPurpose` slug (e.g., `work_order_intake`, `organization_logo`).
- `<asset_id>`: Cryptographically random 32-char hex ID (or validated `[a-zA-Z0-9_-]{1,128}` ID with path traversal characters rejected).

---

## 6. Orphan Cleanup & Storage Tracking

1. **Two-phase attachment lifecycle:**
   - Phase 1: Backend issues `SignedUploadGrant` and records a pending asset intent (with `public_id` and expiry) if orphan sweeping is enabled.
   - Phase 2: Client completes upload to Cloudinary and submits confirmation (`provider_asset_id`, `public_id`, `mime_type`, `size_bytes`) to attach `AssetMetadata` to the work order or organization.
2. **Idempotent deletion:** `DeleteAsset(ctx, asset)` calls `POST /v1_1/<cloud_name>/image/destroy` with a server-signed `type` (`authenticated` or `upload`), `public_id`, and `timestamp`. Both `{"result":"ok"}` and `{"result":"not found"}` are treated as idempotent success.
3. **Orphan sweep:** A scheduled cleanup job deletes unattached assets past their upload grant TTL via `DeleteAsset` to prevent unbounded storage growth.
4. **Storage usage tracking:** Aggregate `SUM(size_bytes)` per tenant from persisted `AssetMetadata` records for plan quota observability.

---

## 7. Step-by-Step Live Upload Verification Checklist

> **Current Verification Status: PENDING** — Live Cloudinary credentials have not yet been provisioned in this environment. Do not mark live verification complete until every step below is executed against a real staging Cloudinary cloud.

- [ ] **Step 1 (Credentials):** Provision a staging Cloudinary cloud and export `CLOUDINARY_CLOUD_NAME`, `CLOUDINARY_API_KEY`, and `CLOUDINARY_API_SECRET` in the staging environment (never in Git).
- [ ] **Step 2 (Signed Upload - Private):** Request a `SignedUploadGrant` for `WORK_ORDER_INTAKE` (`image/jpeg`, `< 10 MiB`) and confirm `delivery_type == "authenticated"` and no secret is present in the JSON payload.
- [ ] **Step 3 (Direct Upload):** `POST` a test JPEG image using `multipart/form-data` to `grant.upload_url` with `file`, `api_key`, `timestamp`, `signature`, `public_id`, and `type=authenticated`. Confirm HTTP 200 and verify the asset appears under `tevvit/<org_hash>/work_order_intake/<asset_id>` in the Cloudinary Media Library.
- [ ] **Step 4 (Private Access Check):** Attempt to fetch the uploaded work-order image via an unsigned `/image/upload/...` URL and confirm Cloudinary returns HTTP 401/404.
- [ ] **Step 5 (Authenticated Delivery & Thumbnail):** Generate URLs via `BuildDeliveryURL` and `BuildThumbnailURL`, fetch both over HTTPS, and confirm HTTP 200 with optimized image delivery (`320x320` for thumbnail).
- [ ] **Step 6 (Public Asset Check):** Repeat upload for `ORGANIZATION_LOGO` (`delivery_type == "upload"`), generate public URL via `BuildDeliveryURL`, and confirm HTTP 200.
- [ ] **Step 7 (Idempotent Delete):** Call `DeleteAsset` for both test assets, confirm HTTP 200 (`result: "ok"`), call `DeleteAsset` a second time, and confirm idempotent success (`result: "not found"`).
