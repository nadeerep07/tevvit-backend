# ADR-0020: Provider-Independent Media Storage Architecture with Cloudinary as Initial Adapter

- **Decision ID**: `ADR-0020`
- **Title**: Provider-Independent Media Storage Architecture with Cloudinary as Initial Adapter
- **Date**: 2026-12-12
- **Status**: **Accepted** (Partially supersedes media/object-storage choice in [ADR-0011](ADR-0011-aws-infrastructure-direction.md))

## Context

`ADR-0011`, `PRD.md`, `DATABASE.md`, and `INFRASTRUCTURE.md` originally assumed AWS S3 + CloudFront for product photographs and organization branding assets. During Wave 3 planning and Founder Product Review (2026-12-11 / 2026-12-12), the founder selected **Cloudinary** as the initial image storage provider to accelerate image optimization, responsive thumbnails, and signed direct mobile/web uploads without introducing AWS S3/CloudFront operational overhead for first-client delivery.

## Options Considered

1. **Direct AWS S3 + CloudFront only (original ADR-0011)**: Requires S3 bucket policies, CloudFront distribution, signed URL keypairs, and a separate thumbnail/image-resizing pipeline.
2. **Direct Cloudinary coupling across domain modules**: Fastest initially, but creates vendor lock-in and makes future S3 migration expensive.
3. **Provider-independent `MediaStorage` port with Cloudinary as initial adapter (Selected)**: Domain modules (`workorders`, `organizations`, `media`) depend only on an internal Go interface (`internal/modules/media/storage.go`), with Cloudinary as the initial production adapter and a local/mock adapter for tests.

## Selected Decision

- All media uploads, authenticated delivery URL generation, and deletions MUST go through the provider-independent `MediaStorage` interface in `tevvit-backend/internal/modules/media/`.
- **Cloudinary** is the initial production `MediaStorage` adapter for:
  - Private work-order photographs (intake, damage, inspection, repair progress, completion) stored with `type=authenticated` / authenticated delivery.
  - Publicly cacheable branding assets (organization logos, service category images).
- PostgreSQL (`<tenant_schema>.media_assets`) persists provider-neutral metadata (`provider`, `provider_asset_id`, `mime_type`, `size_bytes`, `width`, `height`, `visibility`, `created_by_user_id`). **Never persist temporary signed delivery URLs as permanent references.**
- **Never expose Cloudinary API secrets** to web or Flutter clients; all uploads use backend-generated short-lived signed upload parameters (`POST /api/v1/work-orders/{id}/attachments/presign`) followed by server-side confirmation (`POST /api/v1/work-orders/{id}/attachments/confirm`).
- **Authenticated delivery caveat**: Ordinary Cloudinary signed delivery URLs do not automatically expire unless short-lived token authentication or backend-gated proxy/time-bounded signing is configured. Private work-order images MUST remain gated behind tenant-authenticated API authorization checks and never use predictable or PII-containing public paths.
- Basic work-order registration MUST remain functional even if Cloudinary is temporarily unavailable.

## Justification

- Delivers automatic WebP/AVIF optimization, mobile thumbnails, and signed direct uploads immediately for the first paying client.
- Preserves clean migration path to AWS S3 + CloudFront if storage scale warrants it later, without changing database schemas or frontend contracts.

## Consequences

- `ADR-0011` remains preserved historically with an explicit note that its S3-only media storage assumption is superseded by `ADR-0020`.
- `PRD.md`, `DATABASE.md`, `INFRASTRUCTURE.md`, `API.md`, and `.env.example` reflect `MEDIA_PROVIDER=cloudinary` alongside `CLOUDINARY_CLOUD_NAME`, `CLOUDINARY_API_KEY`, and `CLOUDINARY_API_SECRET`.
- Live Cloudinary upload and authenticated delivery verification remain an explicit external acceptance gate before production go-live.

## Risks & Follow-Up Requirements

- **Phase C**: Mount `POST /api/v1/work-orders/{id}/attachments/presign`, confirm/list/delete endpoints, and wire real photo capture/upload & gallery display in both Staff Web PWA and Flutter `WorkOrderIntakePage` (ensuring Flutter never ignores selected photographs).
- **Phase F**: Execute live Cloudinary upload + authenticated delivery + orphan cleanup verification with real credentials.
