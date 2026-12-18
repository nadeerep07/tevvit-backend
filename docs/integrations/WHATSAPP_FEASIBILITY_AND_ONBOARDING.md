# WhatsApp Cloud API Technical Feasibility, Security & Client Onboarding Runbook

> **Scope & Invariants (ADR-0014)**: Tevvit uses **only** the official Meta WhatsApp Business Platform / Cloud API for optional automated service notifications and structured quotation quick-reply approvals (`Approve` / `Decline`). Unofficial WhatsApp Web automation, general chat inboxes, and free-text approval parsing are **strictly prohibited**. Every core Tevvit workflow must operate 100% with WhatsApp disabled.

## Current Meta Verification (2026-12-13)

- Meta's current Graph API version is **v27.0**. The prior PoC default `v21.0` remains available until **2027-01-21**, but new verification should use the current version. The API base URL is `https://graph.facebook.com`; the client appends the version and resource path.
- Meta's developer quickstart says the first sandbox send uses **Create App → Connect with customers through WhatsApp → API Setup → Generate access token**. API Setup supplies a test phone number, Phone Number ID, and a WhatsApp account identifier (currently described in the new account model as a Messaging account ID). Use the Meta-provided `hello_world` template for the first message. A successful API response gives a message ID; recipient phone confirmation is still required to verify delivery.
- The sandbox smoke test is separate from production permissions. Meta's quickstart does not state business verification or App Review as prerequisites for the test-number path. For apps serving other businesses, Meta's Tech Provider guidance says business verification as a Tech Provider and Advanced Access/App Review are separate gates for relevant permissions. Do not assume a direct client WABA grant avoids these gates.
- Embedded Signup is Meta's supported route for a reusable customer onboarding UI. Meta says the customer owns the WhatsApp assets. Business App number coexistence is supported through a customized Embedded Signup flow; confirm eligibility during onboarding. Do not change the client's number before explicit founder approval.
- Meta's current pricing is per delivered business-to-user message, not the old conversation model. The rate-card page reflects changes effective **2026-10-01**, with more rates effective **2027-01-01**. Old AED estimates elsewhere in this document are superseded; use the current AED list and utility/auth volume-tier files for estimates.

Primary sources checked on 2026-12-13: [Cloud API Get Started](https://developers.facebook.com/documentation/business-messaging/whatsapp/get-started), [Graph API versions](https://developers.facebook.com/docs/graph-api/changelog/versions), [Tech Providers](https://developers.facebook.com/docs/development/release/tech-providers), [Embedded Signup](https://developers.facebook.com/documentation/business-messaging/whatsapp/embedded-signup/overview), and [WhatsApp Platform Pricing](https://developers.facebook.com/documentation/business-messaging/whatsapp/pricing).

## Founder Account Restriction & First-Client Feasibility Review (2026-12-13)

### Confirmed Meta account outcome

The founder reports the Meta-provided developer sandbox send failed with **131031 — Business Account locked**. Meta's current Graph API WhatsApp Business Account reference lists 131031 as “Business Account locked.” The founder also reports Business Support Home explicitly requires Business Verification before messaging. Record this as the observed status of this sandbox/business portfolio; do not claim that every unverified WABA universally has this same block. No successful message was received, and the previous sandbox acceptance gate remains **FAILED/BLOCKED**, not passed.

Meta's Tech Provider guidance separately confirms that business verification as a Tech Provider is a gate for using a business-created/claimed app with other businesses, while Advanced Access/App Review remains separately required for each relevant permission when a non-role user grants it. A vendor or a different app does not remove an account-level 131031 or an account-specific Business Support Home requirement.

### Option assessment

| Route | Meta requirements / number impact | Assessment for first UAE client |
| :--- | :--- | :--- |
| **A. Client-owned Meta app + client-owned WhatsApp account** | Client controls and verifies its Business Portfolio and Messaging account. A client app/system user can be configured for its own assets; client may invite a named Tevvit developer to an app role and separately authorize narrowly scoped server access. Meta explicitly supports server-side Graph API calls using access tokens, but its public docs do **not** explicitly settle whether a software vendor's shared SaaS backend operating a client-owned app under that app-role exception is acceptable as a continuing production arrangement. Tech Provider status is clearly required once Tevvit's app accesses other independent businesses' data. This route does not grant coexistence privileges by itself. | **Potentially the lowest-cost single-client pilot**, if the client verifies its own portfolio, owns the app/account/number, and Meta confirms the client-only app/backend pattern. Keep it strictly client-specific; do not use it as a workaround for Tevvit-wide verification or to onboard other tenants. Given the observed lock, no sends until the client business/account is unlocked and the exact integration authorization is confirmed. |
| **B. Client's existing WhatsApp Business App number with Coexistence** | Meta's official Coexistence flow preserves one-to-one messaging in the WhatsApp Business App and syncs history; sharing history is offered as an explicit step. Requirements include WhatsApp Business App v2.24.17+, a functioning webhook, Embedded Signup with session logging, and the integrator already being a Solution Partner or Tech Provider. Cloud API messages are billed under Meta pricing; Business App sends remain free. | **Best fit if the client must keep its current number and app workflow**, but not directly available to Tevvit today without the partner gate. Use an established Solution Partner to execute supported Coexistence; client retains asset ownership. Do not start onboarding or deregister/migrate the number before client approval and partner-confirmed eligibility. |
| **C. Meta Solution Partner / authorized provider** | Partner supplies its approved integration/onboarding; exact client verification, access grant, number eligibility, templates, and billing still follow Meta and provider checks. Only Solution Partners can extend a Meta credit line; providers may instead have the client attach a payment method. Use the Meta **Find a Partner** directory and confirm current status and support for client-owned assets and Coexistence. | **Safest immediate route when preserving the existing number is necessary**. It avoids Tevvit first obtaining its own Tech Provider approval, but it does not guarantee the client's verification will be waived and adds provider fees/support dependency. Obtain a written quote and documented ownership/billing terms. |

### Can a client-owned app be used from Tevvit's SaaS backend?

Meta's secure Graph API guidance explicitly allows an access token to be sent to a server and used for server-side calls, recommending `appsecret_proof`; this establishes technical support for backend calls. Meta's Tech Provider page says its restrictions do not apply where the **person using the app has an app role**, and it describes Tech Providers as businesses accessing other businesses' data. These facts make a client-owned app confined to that client's own WABA a plausible dedicated integration. They do not clearly establish that Tevvit may use a role-scoped client app inside a shared commercial multi-tenant SaaS backend indefinitely. Before production, get written Meta/provider confirmation, have the client own the app/WABA/number/payment relationship and explicitly authorize Tevvit as processor/developer, keep credentials segregated per organization, and never route any other tenant through that app. This is not an exception to account verification: the current locked sandbox stays locked until Meta clears it.

### Solution Partner candidates and published fees

Meta's current partner overview distinguishes **Tech Providers** (software vendors, can use Embedded Signup when approved) from **Solution Partners** (end-to-end implementation/support; the only partner class that can share a credit line). Meta does not publish a common partner price list; partner subscription, setup, support, and markup terms are provider-specific. Meta's directory is account-gated in this review, so independently verify a candidate in **Find a Partner** before contracting.

- **Twilio (published pay-as-you-go)**: USD **$0.005 per inbound or outbound message**, plus Meta's applicable per-delivered-message charge; Twilio lists a USD **$0.001 processing fee per failed message**. Twilio says no long-term contract for its messaging API. Confirm whether their current onboarding model accepts this client's UAE business, permits client-owned WABAs and Coexistence, and how Tevvit's multi-tenant SaaS is approved. Pricing source checked 2026-12-13: [Twilio WhatsApp pricing](https://www.twilio.com/en-us/whatsapp/pricing?locale=en).
- **360dialog (published channel plan)**: Regular **€49 per number/month** plus Meta messaging fees; Premium **€99 per number/month** plus Meta fees. Its separate partner platform page lists Starter **€250/month + €49/channel**, Growth **€500/month + €25/channel** (advertised for fewer than 20 clients), and Premium **€1,000/month + €15/channel**. These platform charges are material for a one-client pilot. Confirm UAE availability, billing currency, onboarding and Coexistence eligibility in a written quote. Sources checked 2026-12-13: [channel pricing](https://360dialog.com/pricing) and [partner platform pricing](https://360dialog.com/pricing?product=whatsapp-api).

These are vendor-published prices, not Meta tariffs, and may change. No contract or partner relationship is implied.

### Representative monthly message-cost model

Assumptions: 10 repair jobs/day × 30 days = 300 jobs/month; five outbound utility notifications on average per job (received, quote, 0.2 expected revision, repair completion, collection) = **1,260 delivered template messages**. Using Meta's AED list rate effective 2026-10-01 of **AED 0.0576 per UAE utility message**, direct Meta usage is approximately **AED 72.58/month** before eligible volume tiers/tax/any service replies. This is an illustrative list-rate estimate, not a Meta invoice; rate cards are subject to quarterly updates. The first-1,000 free monthly messages apply to **service** messages, not this outbound utility-template model. The customer-to-business reply itself is not charged by Meta. With Twilio's fee, 1,260 outgoing messages add **USD $6.30**; each inbound customer response adds another USD $0.005 under Twilio's published fee. At 100% one reply per job, Twilio's provider fee would be USD $7.80 total. A 360dialog direct channel would instead add €49/month regardless of this volume. The provider-plan fees above are additional alternatives and should not be double-counted with per-message Twilio fees unless the selected contract states both.

Meta pricing is determined by message category and the recipient phone number's country code, charges business-to-user messages when delivered, and now uses per-message pricing. See [Meta current pricing and AED rate-card downloads](https://developers.facebook.com/documentation/business-messaging/whatsapp/pricing). Rates effective **2027-01-01** are already published as future rates and should be used for any forecast that crosses that date.

### India personal PAN and possible future UAE entity

- Meta's Tech Provider documentation says Tech Providers are **businesses** and requires Business Verification; it does not publicly state that an individual's personal PAN alone qualifies an unregistered person as a verified Indian business/Tech Provider. A personal identity check is not evidence that a business identity has been verified. No official Meta source found in this review confirms PAN-only sole-proprietor eligibility, so treat it as **unconfirmed and not an actionable route**. The Meta verification flow's country-specific accepted-document list and a written Meta support response would be needed to establish eligibility. Do not submit personal PAN unless Meta's own flow explicitly requests it and the founder chooses to proceed.
- No current Meta documentation located here promises conversion of an individual/Indian business verification into a UAE company's verification. Treat the future UAE company as a distinct legal identity that will need its own portfolio/business verification and provider permissions. Asset transfer, number migration and reuse of an app across entities must be confirmed with Meta before any transfer. Preserve client-owned assets to avoid making their number dependent on a future Tevvit entity.

### Recommendation

1. **For the first client, prefer a client-owned Meta business portfolio, WhatsApp account, app, billing relationship and dedicated new number** if the existing number is not mandatory. Have the client complete the Business Verification their Support Home requires. Give Tevvit only the minimum client-approved app/developer and system-user access. Ask Meta Support whether use of this client-owned app by Tevvit's shared SaaS backend is allowed under the role exception; proceed only after the account lock is cleared and Meta confirms the access model. This avoids creating a Tevvit legal entity solely for the pilot but is not a reusable multi-tenant onboarding pattern.
2. **If the existing number must remain active in the WhatsApp Business App, contract with a Meta-listed Solution Partner that explicitly supports Coexistence in the UAE**, keeping the client as owner. Expect recurring provider charges in addition to Meta message charges; 360dialog's public channel-plan and partner-platform prices above illustrate that difference. Verify the client business, messaging account status and number eligibility first.
3. **For reusable multi-tenant self-service onboarding, defer production SaaS onboarding** until Tevvit has an eligible verified business and completes Meta Tech Provider verification plus required App Review/Advanced Access, or formally partners with an approved Solution Partner under a documented account-sharing/joint-solution model. Do not use client app roles as a substitute for this approval.

With the current sandbox blocked and Tevvit unregistered, a verified first-client route exists only conditionally through the client's verified assets and Meta's confirmation, or through an approved provider. Commercial readiness and actual delivery remain unproven.

Sources checked 2026-12-13: [Meta error/status 131031 and WABA fields](https://developers.facebook.com/docs/graph-api/reference/whats-app-business-account/), [Tech Provider restrictions](https://developers.facebook.com/docs/development/release/tech-providers), [server-side token use and appsecret_proof](https://developers.facebook.com/docs/graph-api/guides/secure-requests/), [Embedded Signup](https://developers.facebook.com/documentation/business-messaging/whatsapp/embedded-signup/overview), [Coexistence requirements and number behavior](https://developers.facebook.com/documentation/business-messaging/whatsapp/embedded-signup/onboarding-business-app-users), [WhatsApp partner types](https://whatsappbusiness.com/partners/become-a-partner/).

---

## 1. Verification Status Matrix

| Stage | Milestone | Current Status | Notes / Blocker |
| :---: | :--- | :--- | :--- |
| **1** | **Technical implementation complete** | **DONE** | Channel-independent notification port, `ManualWhatsAppShareBuilder`, Meta `CloudAPIClient`, constant-time webhook challenge & `X-Hub-Signature-256` verification, idempotent processor, isolated `cmd/whatsapp-poc` CLI/server, and race-tested unit/contract tests are implemented and verified. |
| **2** | **Test message successfully delivered** | **BLOCKED — META 131031** | Founder reports the sandbox send returned `131031 Business Account locked`; Business Support Home requires business verification. No message was received. Do not record the sandbox as working. |
| **3** | **Test approval webhook successfully received** | **PENDING** | Requires maintainer Meta credentials + public HTTPS tunnel (`ngrok` / `cloudflared`) pointing to `cmd/whatsapp-poc serve-webhook` and tapping `Approve` on WhatsApp. |
| **4** | **Production onboarding ready** | **PENDING** | Requirements depend on asset ownership and whether the app serves third-party client assets. SaaS onboarding has applicable Tech Provider verification, Advanced Access/App Review, Embedded Signup and customer-consent gates; production-initiated templates need approval. |
| **5** | **Client production number verified** | **PENDING** | Requires client account/number eligibility, successful account checks and display-name approval. Payment may be client-attached or handled through a partner credit line where supported. |

---

## 2. Channel-Independent Communication Architecture

Tevvit decouples operational domain milestones from any single messaging vendor inside `internal/platform/integrations/`:

- **Business Events**: `WORK_ORDER_RECEIVED`, `QUOTATION_READY`, `READY_FOR_COLLECTION`, `DELIVERED`.
- **Supported Channels**:
  1. `WHATSAPP_CLOUD_API` — Official Meta Graph API automated template notifications & versioned quick-reply approvals.
  2. `WHATSAPP_MANUAL_SHARE` — Official click-to-chat deep link (`https://wa.me/<digits>?text=<urlencoded>`) generated by `ManualWhatsAppShareBuilder` with a secure tracking URL. Always records delivery status as **`MANUAL_PREPARED`** — never claims automatic delivery.
  3. `SMS` — Future pluggable adapter behind `NotificationDispatcher`.
  4. `EMAIL` — Transactional email adapter (`EmailSender` / `NotificationDispatcher`).
- **Delivery Status Lifecycle**: `QUEUED` -> `SENT` -> `DELIVERED` -> `READ` (or `FAILED`), with monotonic transitions so out-of-order Meta status webhooks never downgrade `READ` back to `SENT` or `DELIVERED`. Manual shares terminate at `MANUAL_PREPARED`.

---

## 3. Meta WhatsApp Cloud API Feasibility & Technical Requirements

### 3.1 Meta Developer App, WABA & Test Sandbox
1. In [Meta for Developers](https://developers.facebook.com/apps), create an app with **Connect with customers through WhatsApp**, then select an existing Business Portfolio or create one if the dashboard allows it.
2. Open **Customize use case → Connect on WhatsApp → Quickstart**, click **Start using the API**, then continue to **API Setup**. Connect/create the sandbox WhatsApp account there.
3. In **API Setup**, record the test Phone Number ID and account ID shown. Choose the test **From** number, add your own WhatsApp number as **To**, complete OTP verification, then use **Send message** to check the sandbox.
4. Use **Generate access token** for the temporary development credential. Copy it only into your local environment. Follow the recipient allowance shown in the dashboard; do not rely on the older five-recipient cap as a universal current limit.

### 3.2 System User Access Token
- The temporary token in WhatsApp API Setup is suitable **only** for initial `cmd/whatsapp-poc` smoke tests; follow the expiration shown by Meta.
- For a server integration, create a least-privilege system user under **Meta Business Settings -> Users -> System Users** where the business model permits it:
  1. Assign the Meta App and the WABA asset to the System User with full control.
  2. Generate an **expiring** system-user token when available, scoped only to needed permissions. Meta currently recommends expiring system-user tokens (60 days); some business configurations require expiration. Do not treat a non-expiring token as the default.
  3. Store the token in AWS Secrets Manager / environment variables — **never** commit tokens or `.env` files to Git.

### 3.3 Utility vs Marketing Templates
- Business-initiated messages outside an open 24-hour customer service window **must** use pre-approved **Message Templates**.
- Tevvit operational updates (`WORK_ORDER_RECEIVED`, `QUOTATION_READY`, `READY_FOR_COLLECTION`, `DELIVERED`) must be submitted under the **Utility** category.
- **Reclassification Risk**: Meta's automated classifier will reclassify a template from `UTILITY` to `MARKETING` (at ~3.7× higher UAE cost) if it contains promotional copy, upsells, vague greetings without specific order references, or discount offers. Keep every template strictly transactional and reference the specific work order / quotation ID.

### 3.4 Interactive Quick-Reply Buttons & Versioned Payloads
- **Two delivery modes supported by `CloudAPIClient.SendQuotationQuickReply`**:
  - **Approved Utility Template with Quick-Reply Buttons** (required for production business-initiated quotations outside a 24h window): attaches `sub_type: "quick_reply"` buttons at index `0` (`Approve`) and index `1` (`Decline`) with dynamic `payload` parameters.
  - **Interactive Reply Buttons** (`type: "interactive"`, `interactive.type: "button"`): valid inside an open 24-hour customer service window (e.g., during PoC testing after the test phone replies to the sandbox number). Button `title` is capped at 20 characters; button `id` is capped at 256 characters.
- **Structured Versioned Payloads**:
  - Approve: `quote_approve:<org_id>:<quote_id>:v<version>`
  - Decline: `quote_decline:<org_id>:<quote_id>:v<version>`
- When a shop revises a quotation (e.g. `v1` -> `v2`), tapping `Approve` on the old `v1` WhatsApp message is rejected as stale and never mutates `v2`.

### 3.5 Webhook Security, Parsing & Privacy Boundaries
- **GET `/webhook` Handshake**: Verified via `VerifyWebhookChallenge` using `subtle.ConstantTimeCompare` against `WHATSAPP_WEBHOOK_VERIFY_TOKEN` and `hub.mode == "subscribe"`.
- **POST `/webhook` Signature Verification**: Every POST request must pass `VerifySignature256` (`X-Hub-Signature-256: sha256=<hex>`) computed over the **raw unparsed request body bytes** with `WHATSAPP_APP_SECRET` using `hmac.Equal`. Missing, malformed, or invalid signatures are rejected with `401 Unauthorized` before JSON parsing.
- **Strict Content Discarding**: `ParseWebhookPayload` extracts **only** `type == "button"` (template quick-reply), `type == "interactive"` (`button_reply`), and `statuses[]` (`sent`, `delivered`, `read`, `failed`). Free-text replies (e.g., `"Yes"`, `"OK"`), images, audio/voice notes, documents, stickers, and locations are **immediately discarded without storing content or triggering auto-replies**.
- **Idempotency**: Incoming webhook events are deduplicated by `wamid` (for button replies) and `wamid + status` (for delivery callbacks) so Meta retries never duplicate approvals or audit records.

---

## 4. Production Onboarding, App Review & Multi-Tenant Model

### 4.1 Production Phone Number Onboarding & Existing WhatsApp App Rules
A shop connecting a production number to WhatsApp Cloud API has three paths:
1. **Recommended — Dedicated New Number**: Provision a clean UAE landline or mobile number not registered on any WhatsApp consumer/business app. Verify via SMS or voice OTP, submit Display Name for Meta review, and configure a 6-digit Two-Step Verification PIN.
2. **Migrating an Existing WhatsApp Business App Number**: Historically, registering an existing WhatsApp Messenger / WhatsApp Business App number on Cloud API required deleting the mobile app account first (losing chat history on the phone).
3. **WhatsApp Business App Coexistence (Meta Cloud API Coexistence)**: Meta now supports onboarding eligible existing WhatsApp Business App numbers to Cloud API **without** deleting the mobile app (coexistence via Embedded Signup QR scan), subject to Meta regional/account eligibility and version requirements. Always confirm eligibility during client onboarding before promising coexistence.

### 4.2 Meta Business Verification & App Review
- Sandbox tests are available through API Setup before production onboarding. Production requirements vary by asset ownership and whether the app serves other businesses.
- Meta documents Tech Provider verification as access verification for businesses that need to access other businesses' data; it is **separate** from App Review. Meta says a business-created/claimed app cannot receive `whatsapp_business_management` access from non-role businesses unless its owning business is verified as a Tech Provider.
- For Embedded Signup, request only permissions needed. Meta lists `whatsapp_business_management` for customer account settings/templates and `whatsapp_business_messaging` for customer phone settings and sending/receiving. Advanced Access/App Review is separate for non-role users.
- Meta's public docs do not establish that Tevvit's present India-based arrangement, without an identified legal entity, qualifies for Business Verification or Tech Provider status. Confirm acceptable evidence in the actual verification flow; do not provide invented company registration information. If this blocks SaaS onboarding, assess an official partner/provider route.

### 4.3 Client Onboarding Model (Phase 1 vs Phase 2)
| Phase | Model | How It Works | Best For |
| :--- | :--- | :--- | :--- |
| **First-client pilot** | **Client-owned app and assets, conditional** | The client owns its Meta Business Portfolio, app, WhatsApp account/number and billing. Tevvit may be invited as an app developer for a narrowly scoped integration, but Meta must confirm the shared SaaS-backend/app-role pattern. The client completes any Business Verification required by its own Business Support Home. This does not enable other organizations or Coexistence. | Candidate path if using a new dedicated client number and Meta confirms eligibility; not a Tech Provider workaround or verified until the business is unlocked and a real send succeeds. |
| **Existing-number preservation** | **Solution Partner Coexistence** | Use a Meta Solution Partner or Tech Provider's supported Embedded Signup Coexistence implementation. Client remains owner; client verifies and approves the flow; existing WhatsApp Business app stays in use subject to Meta's coexistence constraints. | Choose only if the current number/app must remain; provider recurring fees apply. |
| **Reusable multi-tenant onboarding** | **Tevvit Tech Provider + App Review, or approved partner solution** | Complete Tevvit's business/access verification, required Advanced Access/App Review, customer authorization, Embedded Signup v4 and production webhook/security lifecycle, or formalize a partner-led joint solution. | Required before self-service onboarding of independent client businesses; blocked under current Tevvit registration constraints. |

### 4.4 Customer Opt-In Consent & 4-Level Hierarchy
- Shops must obtain verifiable customer opt-in consent before sending automated WhatsApp notifications (e.g., checkbox on work order intake / receipt / service terms).
- Tevvit enforces the 4-level hierarchy (`Platform Entitlement -> Organization Setting -> Work Order Mode -> Customer Consent`). Lower levels can never override a disabled higher level.

### 4.5 UAE (`+971`) Pricing & Billing
- Meta charges per **delivered business-to-user message**, based on category and recipient country calling code. User-to-business messages are not charged. Non-template service messages are available only inside an open 24-hour customer service window; templates can be sent at any time.
- The live pricing page checked 2026-12-13 says AED rate cards are available and rates are effective 2026-10-01 by Messaging account timezone, with changes effective 2027-01-01. Use current AED list rates and utility/authentication volume-tier files for estimates. The AED rates previously stated here are superseded.
- Billing setup varies by onboarding model. Meta says customers completing Embedded Signup with a non-Solution-Partner integrator must attach a payment method before messaging; partner credit-line arrangements differ. Verify the account's actual setup rather than assuming all flows share one billing requirement.
- Always surface **estimated usage/cost** separately from **actual Meta billed expenses**.

---

## 5. Maintainer Step-by-Step PoC Verification Runbook (`cmd/whatsapp-poc`)

> **Safety Rule**: Never commit real tokens or secrets. Export them only in your local terminal session.

### Step 1: Local Mock Verification (Zero Credentials Required)
```bash
cd tevvit-backend
go run ./cmd/whatsapp-poc send-test --mock --to +971501234567
go run ./cmd/whatsapp-poc send-quote --mock --to +971501234567
```

### Step 2: Export Real Meta Sandbox Credentials
Gather from Meta for Developers -> Your App -> WhatsApp -> API Setup & App Settings -> Basic:
```bash
export WHATSAPP_ACCESS_TOKEN="<temporary-or-system-user-token>"
export WHATSAPP_PHONE_NUMBER_ID="<meta-test-phone-number-id>"
export WHATSAPP_API_VERSION="v27.0"
export WHATSAPP_TEST_RECIPIENT="+9715XXXXXXXX" # Must be allowlisted in Meta dashboard
export WHATSAPP_APP_SECRET="<meta-app-secret>"
export WHATSAPP_WEBHOOK_VERIFY_TOKEN="tevvit-poc-verify-$(openssl rand -hex 8)"
```

### Step 3: Start the Local Webhook Server & Expose via HTTPS Tunnel
Terminal 1 — start the isolated webhook server (pre-registers sample `QT-POC-001` v1):
```bash
cd tevvit-backend
go run ./cmd/whatsapp-poc serve-webhook --addr :8090
```

Terminal 2 — start a public HTTPS tunnel (choose `ngrok` or `cloudflared`):
```bash
# Option A: ngrok
ngrok http 8090

# Option B: Cloudflare Quick Tunnel
cloudflared tunnel --url http://localhost:8090
```

### Step 4: Configure Webhook Callback in Meta Developer Dashboard
1. Open **Meta for Developers -> Your App -> WhatsApp -> Configuration -> Webhook**.
2. Set **Callback URL** to `https://<your-tunnel-domain>/webhook`.
3. Set **Verify Token** to the exact value of `$WHATSAPP_WEBHOOK_VERIFY_TOKEN`.
4. Click **Verify and Save** — confirm Terminal 1 logs a successful `GET /webhook` handshake.
5. Under **Webhook Fields**, subscribe to **`messages`**.

### Step 5: Execute Real Test Message & Quotation Quick-Reply Flow
Terminal 3:
```bash
cd tevvit-backend

# 1. Send Meta's approved sandbox template (API accepted; still confirm receipt on phone)
go run ./cmd/whatsapp-poc send-test

# 2. Reply once from your test WhatsApp phone to open the 24h window (or pass --template <approved_utility_template>)
# 3. Send sample quotation QT-POC-001 v1 with Approve / Decline quick-reply buttons
go run ./cmd/whatsapp-poc send-quote
```

### Step 6: Tap `Approve` on WhatsApp & Inspect Live PoC State (Stage 3 Verification)
1. On your test WhatsApp phone, tap **Approve** on the `QT-POC-001` message.
2. Also send a free-text message like `"hello"` to confirm it is discarded (`discarded_messages: 1`).
3. Inspect the live state endpoint:
```bash
curl -s http://localhost:8090/poc/state | jq .
```
Expected result:
- `quotations[0].quotation_id == "QT-POC-001"`
- `quotations[0].status == "APPROVED"`
- `quotations[0].approval_source == "WHATSAPP_BUTTON"`
- `deliveries[]` shows `SENT` -> `DELIVERED` -> `READ` transitions for the outbound `wamid`.
- Free-text messages are never stored anywhere in `/poc/state` or server logs.
