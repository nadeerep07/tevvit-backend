# ADR-0015: Manual Phase 1 Subscription Billing & Activation

- **Decision ID**: ADR-0015
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit is onboarding its first commercial client within a 10-day delivery window and negotiating B2B subscription agreements directly.

## Options Considered
1. **Manual Super Admin activation, renewal, invoice & payment recording in Phase 1**
2. Full automated Stripe / UAE payment gateway recurring billing in Phase 1

## Selected Decision
Support **manual subscription activation, renewal, invoicing, and payment recording** through Tevvit Super Admin in Phase 1, deferring automated payment gateway integration.

## Justification
- Eliminates gateway merchant onboarding delays and webhook complexity during the 10-day launch window while keeping the database schema ready for future automated billing providers.

## Consequences
- Super Admin records subscription payments manually; all actions are audited in `platform_audit_logs`.

## Risks
- Manual renewal tracking overhead as tenant count grows; mitigated by upcoming-renewal alerts on the Super Admin dashboard.

## Follow-Up Requirements
- Keep `subscription_payments` schema extensible with `provider` and `external_reference` columns.
