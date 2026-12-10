# Release Management & Compatibility Checklist

## 1. Release Sequence (Zero-Downtime & Mobile-Safe)

1. **Verify CI Green**: All backend, web, Flutter, OpenAPI diff, and security checks pass on `main`.
2. **Pre-Release Backup**: Confirm fresh verified PostgreSQL backup before running production migrations.
3. **Expand Database Migrations**: Run `cmd/migrate platform-up` and `cmd/migrate tenant-up` (expand phase only — never drop columns used by live API/mobile versions).
4. **Deploy Backend (`api` + `worker`)**: Verify `/healthz` and `/readyz` return `200 OK`.
5. **Deploy Web Apps**: Deploy `apps/shop-web` (`app.tevvit.com`) and `apps/super-admin` (`admin.tevvit.com`).
6. **Mobile Store Releases**: Submit Android (Google Play) and iOS (App Store) builds independently. Only update `mobile_app_versions` recommended/mandatory flags **after** the build is publicly downloadable in the respective store.
7. **Contract Phase (Later Release)**: Remove deprecated DB columns only after telemetry confirms zero traffic from older builds.

## 2. Production Approval Gate

Production deployments, DNS changes, AWS provisioning, and mobile store submissions require explicit founder approval.
