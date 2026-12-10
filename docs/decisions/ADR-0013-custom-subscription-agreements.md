# ADR-0013: Individually Negotiated Custom Subscriptions

- **Decision ID**: ADR-0013
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit sells B2B subscriptions where early and enterprise customers may negotiate custom pricing, setup fees, billing intervals, trial periods, and usage caps.

## Options Considered
1. **Versioned per-organization commercial agreement snapshots** with optional plan templates
2. Rigid hardcoded Basic / Pro / Enterprise tiers

## Selected Decision
Model each organization's subscription as an **independent, versioned commercial agreement** storing agreed recurring price, setup fee, currency, billing interval, dates, entitlements, and usage limits independently of any plan template.

## Justification
- Allows commercial flexibility without breaking existing customers when default pricing evolves.

## Consequences
- Backend entitlement middleware evaluates the organization's active agreement version rather than a static tier name.

## Risks
- Complexity in MRR/ARR reporting across currencies; mitigated by strictly grouping revenue by ISO 4217 currency code.

## Follow-Up Requirements
- Founder sign-off on proposed `EXPIRED` read-only + export policy.
