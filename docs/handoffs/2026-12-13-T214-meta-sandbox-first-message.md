# Handoff: T-214 Meta Sandbox First Message

- **Date**: 2026-12-13
- **Task**: `T-214` live WhatsApp Cloud API feasibility
- **Status**: Sandbox implementation prepared; waiting at the founder's Meta dashboard setup checkpoint

## Changes

- Updated the WhatsApp Cloud API default from Graph API `v21.0` to `v27.0`, Meta's current version on 2026-12-13.
- Added `CloudAPIClient.SendTemplateMessage` and changed `whatsapp-poc send-test` to send Meta's `hello_world` template by default. Set `--template ""` to use text only inside an open customer service window.
- Corrected `.env.example` to use the Graph API root URL (the client appends API version and resource path) and added placeholder credentials only.
- Refreshed the WhatsApp feasibility runbook with the current dashboard quickstart path, Tech Provider/App Review distinctions, Embedded Signup ownership/coexistence facts, and current per-delivered-message pricing model. Previous UAE price estimates are marked superseded.

## External verification

- Checked official Meta Cloud API quickstart, Graph API version lifecycle, Tech Provider requirements, Embedded Signup, and pricing pages on 2026-12-13.
- Current Graph API is `v27.0`; `v21.0` remains listed until 2027-01-21.
- No Meta developer app, test number, temporary token, Phone Number ID, or recipient allowlist has been supplied or configured in this workspace. No real API request or message delivery has been attempted.
- Production multi-tenant onboarding remains unverified for Tevvit's current India-based business arrangement. Meta's Tech Provider verification and Advanced Access/App Review are distinct requirements. Existing client-number coexistence must be checked through eligible Embedded Signup and requires founder approval before any number changes.

## Safety / follow-up

- Do not send credentials in chat. Put values locally in the ignored `.env` or export them in the terminal.
- Before exposing the webhook PoC through a public tunnel, restrict public routing to `/webhook`; its current PoC mux also contains `/poc/state` and should not be exposed as-is.
- After dashboard setup, run the `hello_world` send, record sanitized API response and timestamp, then wait for recipient confirmation before marking delivery successful.

## Verification

- Automated tests and live Meta verification were **not run** in this task.
