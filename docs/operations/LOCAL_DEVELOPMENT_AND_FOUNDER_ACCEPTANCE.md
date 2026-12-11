# Tevvit Local Development & Founder Acceptance Guide

This guide enables the founder to run the complete, **PostgreSQL-backed** Tevvit platform locally (Backend API, Background Worker, Staff Web, Owner Admin, Super Admin, and Flutter Mobile) and execute the 20-step end-to-end acceptance workflow.

---

## 1. Verified Local URLs & Non-Conflicting Ports

| Service | Local URL | Port | Notes |
| :--- | :--- | :---: | :--- |
| **PostgreSQL 17** | `127.0.0.1:5432` (`tevvit_dev`) | `5432` | Docker container `tevvit-postgres` (`postgres:17-alpine`) |
| **Go Backend API** | `http://localhost:8080` | `8080` | Persistent PostgreSQL repositories (`cmd/api`) |
| **API Liveness Probe** | `http://localhost:8080/healthz` | `8080` | Returns `200 OK` when process is alive |
| **API Readiness Probe** | `http://localhost:8080/readyz` | `8080` | Returns `200 OK` when PostgreSQL `PingContext` succeeds |
| **Staff Web / PWA** | `http://localhost:3000` | `3000` | `tevvit-web/apps/shop-web` + Public Tracking at `/t/<token>` |
| **Owner Admin** | `http://localhost:3001` | `3001` | `tevvit-web/apps/owner-admin` (dynamic org branding) |
| **Super Admin** | `http://localhost:3002` | `3002` | `tevvit-web/apps/super-admin` (permanent Tevvit branding) |
| **Flutter Mobile App** | iOS Simulator / Android Emulator | — | Pass `--dart-define=TEVVIT_API_BASE_URL=http://127.0.0.1:8080/api/v1` (iOS) or `http://10.0.2.2:8080/api/v1` (Android emulator) |

---

## 2. One-Time Local Configuration & Dev Super Admin Bootstrap

1. **Create `tevvit-backend/.env`** from `.env.example`:
   ```bash
   cd tevvit-backend
   cp .env.example .env
   ```
   Confirm `PLATFORM_ADMIN_EMAILS=admin@tevvit.local` (or your chosen local email) is set in `.env`.
2. **Start PostgreSQL, run migrations, and launch the persistent Go API + Worker**:
   ```bash
   cd tevvit-backend
   make dev-up
   make dev-status
   ```
   *(Local dev uses real PostgreSQL via `127.0.0.1:5432/tevvit_dev` — never silent in-memory fallback.)*
3. **Bootstrap the initial local Super Admin account (dev-only, Argon2id-hashed, idempotent)**:
   ```bash
   cd tevvit-backend
   APP_ENV=local \
   DATABASE_URL="postgres://tevvit_admin:change_me_local_admin_only@127.0.0.1:5432/tevvit_dev?sslmode=disable" \
   TEVVIT_BOOTSTRAP_ADMIN_EMAIL="admin@tevvit.local" \
   TEVVIT_BOOTSTRAP_ADMIN_PASSWORD="YourLocalStrongPass!2026" \
   make bootstrap-admin
   ```
   > **Security**: `cmd/bootstrap-admin` hard-refuses to run unless `APP_ENV=local`, enforces a minimum 12-character password, hashes with Argon2id, and contains zero hardcoded production credentials.

---

## 3. Starting Web Apps & Flutter

### Web Applications (`tevvit-web`)
In a separate terminal:
```bash
cd tevvit-web
NEXT_PUBLIC_API_BASE_URL=http://localhost:8080/api/v1 pnpm dev
```
*(Or run individually: `pnpm --filter @tevvit/shop-web dev`, `pnpm --filter @tevvit/owner-admin dev`, `pnpm --filter @tevvit/super-admin dev`.)*

### Flutter Mobile Application (`tevvit-mobile`)
```bash
cd tevvit-mobile
# iOS Simulator:
flutter run --dart-define=TEVVIT_API_BASE_URL=http://127.0.0.1:8080/api/v1
# Android Emulator:
flutter run --dart-define=TEVVIT_API_BASE_URL=http://10.0.2.2:8080/api/v1
```

### Stopping Local Backend
```bash
cd tevvit-backend
make dev-down
```
*(Preserves the `tevvit_pgdata` volume so all data survives restarts.)*

---

## 4. Founder 20-Step Manual Acceptance Scenario

Use fictional test data (e.g., *Al Majid Electronics Repair*, `AED`, `AME`):

1. Open **Super Admin** (`http://localhost:3002`).
2. Sign in with your bootstrapped `admin@tevvit.local` account (`platform_admin` audience).
3. Click **Onboard Organization** and create a fictional UAE repair shop (*Al Majid Electronics*, slug `al-majid`, currency `AED`, prefix `AME`).
4. Configure its dynamic brand colors (e.g., `#0F766E` / `#14B8A6`) and custom negotiated subscription pricing (`AED 499.00/mo`, `10` staff seats).
5. Assign the owner account (`owner@almajid.local`).
6. Open **Owner Admin** (`http://localhost:3001`) and sign in as the shop owner (confirm dynamic tenant branding loads post-login and subscription pricing is strictly read-only).
7. Add a staff member and create a custom service category (e.g., *Espresso Machines* / `ESPRESSO`).
8. Open **Staff Web** (`http://localhost:3000`) and sign in as owner/staff.
9. Register a fictional customer (*Fatima Al Mansoori*, `+971501234567`).
10. Register a product (*Breville Barista Express*) and create a work order (`AME-000001`).
11. Open the work order detail drawer and record **Inspection** findings.
12. Create **Quotation v1** (`AED 350.00`), then revise to **Quotation v2** (`AED 420.00`) — verify v1 is `SUPERSEDED` and Dirham amounts render via `dirham-kit@0.1.2`.
13. Record **Customer Approval** (either via manual staff approval OR by generating a tracking link and opening `http://localhost:3000/t/<token>` in a private browser tab and clicking **Approve**).
14. Progress the repair (`START_SERVICE`).
15. Mark the product **Ready for Collection** (`MARK_READY_FOR_COLLECTION`).
16. Record **Payment** (`AED 420.00`, `CARD`, verify `PAID` status).
17. Complete **Handover** (`DELIVERED`) and **Close** (`CLOSE`) the work order.
18. Return to **Owner Admin** (`http://localhost:3001`) and confirm dashboard KPIs and financial totals reflect `AME-000001`.
19. **Actual Process Restart Verification**:
    ```bash
    cd tevvit-backend
    make dev-down && make dev-up
    ```
    Reload Staff Web & Owner Admin and verify the session, customer, work order `AME-000001`, inspection, quotations, payment, handover, and `/t/<token>` tracking page all persist cleanly.
20. Open the **Flutter Mobile App** (`tevvit-mobile`), sign in as the same shop user, and verify `AME-000001` and its financial summary (`dirham_symbol`) appear identically.

---

## 5. Features Requiring External Credentials (Independent Gates)

| Feature | Local Default | External Requirement |
| :--- | :--- | :--- |
| **Cloudinary Image Uploads** | `STORAGE_PROVIDER=mock` (work orders succeed cleanly without images) | `CLOUDINARY_CLOUD_NAME`, `CLOUDINARY_API_KEY`, `CLOUDINARY_API_SECRET` (`docs/integrations/CLOUDINARY_MEDIA_STORAGE.md`) |
| **WhatsApp Cloud API Automation** | `WHATSAPP_PROVIDER=mock` + Manual Click-to-Chat (`https://wa.me/...`) works out of the box | Meta Developer App, WABA, System User Token, Business Verification (`docs/integrations/WHATSAPP_FEASIBILITY_AND_ONBOARDING.md`) |
| **Official Tevvit Brand SVGs/PNGs** | Verified 4-layer vector placeholder | Founder upload & sign-off in `assets/brand/` (`T-208`) |
