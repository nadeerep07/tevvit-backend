# Future Product Roadmap (Post-Phase 1)

Items below are intentionally deferred from the 10-day Phase 1 delivery while ensuring the Phase 1 architecture accommodates them cleanly.

## Phase 2 — Operational Depth & Multi-Market Expansion
- Arabic (`ar`) localization and full RTL layout support across Web and Flutter.
- India market onboarding defaults (`INR`, `Asia/Kolkata`, `+91`).
- Multi-branch operational views and branch-level staff scoping (building on optional branch reference component).
- Automated customer tracking portal (`track.tevvit.com`) for read-only work order status lookup.
- Optional spare parts catalog & basic job-linked parts consumption.
- Additional optional WhatsApp notifications (service started, payment receipt).

## Phase 3 — Commercial Automation & Vertical Expansion
- Automated recurring subscription billing & online invoice settlement (Stripe / UAE payment gateways).
- Self-serve organization signup & automated trial provisioning.
- Industry vertical templates (automobile workshops, mobile/laptop service centers, HVAC & field maintenance) leveraging validated `JSONB` custom fields.
- Configurable workflow stage extensions (beyond the core Phase 1 state machine).
- Public developer API & webhooks (`docs.tevvit.com`) and status page (`status.tevvit.com`).

## Phase 4 — Intelligence & Scale
- Advanced multi-branch analytics, technician SLA benchmarking, and revenue forecasting.
- Selective offline-first sync for field service technicians on mobile.
- Controlled, time-bound, audited support impersonation for Tevvit platform support.
