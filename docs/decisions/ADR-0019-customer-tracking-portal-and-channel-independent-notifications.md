# ADR-0019: Independent Customer Tracking Portal (`track.tevvit.com`) & Channel-Independent Notification Architecture

- **Decision ID**: ADR-0019
- **Date**: 2026-12-11
- **Status**: Accepted

## Context
Tevvit's first UAE electronics and appliance repair client values WhatsApp-based customer updates and quotation approvals. However, official Meta WhatsApp Cloud API onboarding involves external dependencies (Meta Business Verification, WABA setup, template review, client billing cards, and per-message fees). Relying exclusively on automated WhatsApp API delivery would create a single point of failure for customer transparency and quotation approvals.

## Options Considered
1. **WhatsApp-Only Customer Interaction**: Block customer quotation approvals and status updates on Meta Cloud API availability.
2. **Independent Token-Scoped Tracking Portal (`track.tevvit.com`) + Channel-Independent Notification Adapters (including Manual WhatsApp Click-to-Chat Fallback)**: Decouple business events from delivery channels and provide a dynamically branded, mobile-responsive public tracking/approval link.
3. **Full Customer Account Login Portal**: Require repair customers to register passwords/accounts to check repair status (high friction for walk-in repair shops).

## Selected Decision
Adopt **Option 2**:
1. Introduce an independent, dynamically branded customer tracking portal at **`track.tevvit.com`**, accessed via high-entropy opaque work-order tokens (256-bit `crypto/rand`, SHA-256 hashed at rest) with server-side expiry, revocation, minimal PII exposure, and `POST`-only version-bound quotation approval.
2. Establish a **channel-independent notification architecture** where core domain events (`WORK_ORDER_RECEIVED`, `QUOTATION_READY`, `READY_FOR_COLLECTION`, `DELIVERED`) are dispatched through provider-specific adapters (`WHATSAPP_CLOUD_API`, `WHATSAPP_MANUAL_SHARE`, and future `SMS` / `EMAIL`) governed by per-organization and per-work-order notification preferences.
3. Prioritize **Official WhatsApp Cloud API** and **Manual WhatsApp Click-to-Chat Sharing (`https://wa.me/...`)** in Phase 1, strictly logging manual shares as `MANUAL_PREPARED` without claiming automated delivery tracking.

## Justification
- Eliminates delivery risk for first-client launch if Meta Business Verification or production number onboarding takes extra days.
- Preserves zero-friction customer UX (no customer account signup required) while maintaining strict multi-tenant security and preventing accidental link-scanner approvals.
- Keeps Work Order, Quotation, Payment, and Communication state machines completely decoupled so provider outages never block shop operations.

## Consequences
- `tevvit-backend` exposes rate-limited, unauthenticated token-scoped endpoints under `/api/v1/public/track/*` backed by a hashed tracking token ledger.
- `tevvit-web` (either as a dedicated lightweight route group or standalone `apps/track-web` deployment behind `track.tevvit.com`) renders the mobile-responsive customer portal using `@tevvit/ui` dynamic tenant theming.
- `tevvit-backend/internal/platform/integrations` models channel-independent `BusinessEvent` and `NotificationDispatcher` interfaces.

## Risks
- **Link forwarding by customers**: Mitigated by minimal PII exposure (no phone/email/address), version-bound `POST` approval nonces, and staff token revocation.
- **Scanner/prefetcher triggering actions**: Mitigated by strictly forbidding state mutation on `GET`.

## Follow-Up Requirements
- Register `T-308` and `T-309` in `docs/planning/WORK_BREAKDOWN.md`.
- Add `/api/v1/public/track/*` schemas to `openapi.v1.yaml` in a backward-compatible minor update when `T-308` starts.
- Add `track.tevvit.com` Nginx upstream block before production deployment.
