# Handoff: T-214 Commercial Feasibility Update

- **Date**: 2026-12-13
- **Task**: `T-214` WhatsApp Cloud API feasibility and first-client onboarding
- **Status**: Research documented; no Meta delivery verified; no application code changed

## Founder-reported Meta outcome

- Sandbox API send returned Meta error `131031 Business Account locked`.
- Meta Business Support Home asks for Business Verification before messaging.
- No message arrived. Stage 2 is recorded as blocked, not successful.
- Tevvit is currently unregistered; founder does not plan to register solely for WhatsApp; personal PAN verification has not been submitted.

## Findings and recommendation

- Meta documents the `131031` locked-business error. A different app/provider does not clear the account-level block or override an account-specific verification requirement.
- A client-owned app, business portfolio, WhatsApp account and number is a plausible client-specific route. Meta supports server-side Graph calls with tokens and documents an app-role exception in its Tech Provider permission restriction. Meta's public documentation does not explicitly resolve whether a third-party's shared commercial SaaS backend may rely on that exception. Obtain written Meta/provider confirmation; the client must own/verify the assets and clear its account restriction. This does not authorize multi-tenant access.
- WhatsApp Business App coexistence preserves app use and can sync history with customer opt-in. It requires Embedded Signup with session logging, supported Business App version, webhook handling, and the integrator to already be a Tech Provider or Solution Partner. Use a Meta-listed Solution Partner if preserving the client's existing number is essential.
- For multi-tenant self-service, Tevvit needs its own eligible verified business/Tech Provider path or an approved Solution Partner arrangement. Client app roles are not a substitute.
- Meta's public documentation does not confirm personal PAN alone is sufficient for an unregistered Indian sole proprietor to pass Business Verification or Tech Provider verification, nor does it promise migration of that verification to a future UAE company. Treat both as unconfirmed; verify through Meta's own country-specific flow/support. Preserve client-owned assets.
- Published provider prices checked 2026-12-13: Twilio USD $0.005 per inbound/outbound message plus Meta charges (and $0.001 failed-message processing fee); 360dialog channel plans €49/number/month Regular or €99 Premium plus Meta fees. Its partner platform separately lists €250/month + €49/channel Starter, €500 + €25/channel Growth, and €1,000 + €15/channel Premium. Confirm current eligibility, UAE availability and current Meta directory status before selection.
- Representative message usage: 300 service jobs/month × 4.2 utility templates/job (including 0.2 expected revision) = 1,260 delivered messages. At the 2026-10-01 UAE AED list rate AED 0.0576 per utility message, Meta usage is about AED 72.58, excluding volume-tier/tax/provider effects and subject to the 2027-01-01 update. Twilio adds USD $6.30 outbound fee, plus $0.005 for each inbound response.

## Documentation / source links

Updated `docs/integrations/WHATSAPP_FEASIBILITY_AND_ONBOARDING.md` with the lock outcome, conditional client-owned-app analysis, Coexistence requirements, provider pricing examples, PAN uncertainty and staged recommendation.

Official Meta sources reviewed: [Graph API WABA/errors](https://developers.facebook.com/docs/graph-api/reference/whats-app-business-account/), [Tech Provider access rules](https://developers.facebook.com/docs/development/release/tech-providers), [server-side access token security](https://developers.facebook.com/docs/graph-api/guides/secure-requests/), [Embedded Signup](https://developers.facebook.com/documentation/business-messaging/whatsapp/embedded-signup/overview), [Coexistence requirements](https://developers.facebook.com/documentation/business-messaging/whatsapp/embedded-signup/onboarding-business-app-users), [partner types](https://whatsappbusiness.com/partners/become-a-partner/), and [pricing/rate-card downloads](https://developers.facebook.com/documentation/business-messaging/whatsapp/pricing). Pricing examples: [Twilio](https://www.twilio.com/en-us/whatsapp/pricing?locale=en) and [360dialog](https://360dialog.com/pricing).

## Scope / verification

- No code, OpenAPI contracts, or status Markdown files changed.
- No access tokens or PAN documents were requested or handled.
- No Meta API request, account verification or client-number onboarding was performed.
- Tests were not run.
