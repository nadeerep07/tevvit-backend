# ADR-0012: Dynamic Post-Auth Organization Branding

- **Decision ID**: ADR-0012
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit is a shared multi-tenant SaaS product. Maintaining per-client web builds or white-label mobile app store binaries would destroy operational scalability.

## Options Considered
1. **Single shared Web & Flutter apps dynamically themed post-auth via backend branding config**
2. Per-client white-label builds and app store listings

## Selected Decision
Serve **one shared Shop Web app and one shared Flutter app** that display industry-independent Tevvit branding pre-auth and dynamically apply validated organization branding (logo, primary/secondary/accent colours) post-auth with subtle *"Powered by Tevvit"* attribution.

## Justification
- Zero per-tenant build overhead; instant branding updates without app store resubmission; preserves Tevvit brand equity.

## Consequences
- Backend must validate hex colour formats and WCAG contrast ratios; arbitrary tenant CSS/HTML/JS is forbidden.

## Risks
- Poor tenant colour choices harming readability; mitigated by automated foreground contrast calculation and protected semantic status colours.

## Follow-Up Requirements
- Implement CSS custom property injection in `packages/design-tokens` and `ThemeExtension` in `apps/mobile`.
