# Data Privacy & Regulatory Considerations

> **Important Notice**: Technical security controls alone do **not** constitute legal compliance. Formal legal/privacy review and founder sign-off on jurisdiction, hosting region, retention periods, and customer terms are required prior to commercial production launch.

## 1. Initial Market Context (UAE)

- The first customer operates in the **United Arab Emirates (UAE)**.
- Relevant considerations include **UAE Federal Decree-Law No. 45 of 2021 (PDPL)** regarding personal data processing (customer names, international mobile numbers, service photographs, transaction history), consent for automated WhatsApp communications, and cross-border data transfer rules.
- **Candidate Hosting Region**: AWS Middle East (UAE) `me-central-1` aligns data residency with UAE customers (pending cost evaluation and founder approval).

## 2. Privacy-by-Design Controls

- **Data Minimization**: Collect only operationally necessary customer details; do **not** retain arbitrary unstructured incoming WhatsApp chat messages or media.
- **Explicit Consent Tracking**: Record customer WhatsApp notification consent per customer/work order.
- **Tenant Data Portability & Offboarding**: Schema-per-tenant + tenant-prefixed S3 paths enable clean tenant data export and verifiable deletion upon contract termination + retention expiry.
- **No Production PII in Dev/Test**: Local development and CI use strictly fictional seeded fixtures.

## 3. Open Privacy Decisions (Before Commercial Launch)
1. Confirmed production AWS region (`me-central-1` vs alternative).
2. Formal data retention period for closed work orders, attachments, and cancelled organizations.
3. Terms of Service, Privacy Policy, and Data Processing Agreement (DPA) between Tevvit and subscribed shops.
