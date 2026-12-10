# Tenant Isolation Verification Test Plan

Automated tests in `backend/tests/tenant_isolation_test.go` must continuously verify:

1. **Direct Cross-Tenant Read/Write Denial**:
   - Provision two fictional tenants (`tenant_alpha`, `tenant_beta`).
   - Create Customer A & Work Order A in `tenant_alpha`.
   - Authenticate as Owner of `tenant_beta` and attempt `GET`, `PATCH`, `POST /transitions`, and `POST /payments` using Work Order A's exact UUID -> Assert `404 Not Found` (never `200`, never leaking existence).
2. **Unauthorized Organization Switch**:
   - Authenticate as User belonging only to `tenant_alpha`.
   - Attempt to switch active organization or pass `tenant_beta` org ID -> Assert `403 Forbidden`.
3. **Pooled Connection `search_path` Leakage Stress Test**:
   - Configure `pgxpool` with `MaxConns = 2` (forcing aggressive connection reuse).
   - Spawn 50 concurrent goroutines alternating between `tenant_alpha` and `tenant_beta` reads/writes via `tenant.WithTenantTx`.
   - Assert 100% of queries return strictly their own tenant's rows and zero cross-tenant records or SQL errors occur.
4. **Cross-Tenant Object Storage Scope**:
   - Attempt to request presigned download URL for an attachment belonging to `tenant_alpha` while authenticated in `tenant_beta` -> Assert `404` / `403`.
5. **WhatsApp Sender Isolation**:
   - Trigger notification for `tenant_alpha` and assert it exclusively uses `tenant_alpha`'s `phone_number_id` and credentials, never `tenant_beta`'s.
