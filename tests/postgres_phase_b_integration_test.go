//go:build integration

package tests

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

type phaseBTestEnv struct {
	t         *testing.T
	ctx       context.Context
	db        *sql.DB
	rt        *postgres.Runtime
	server    *httptest.Server
	client    *http.Client
	hasher    *security.Argon2Hasher
	runSuffix string

	createdSchemas    []string
	createdOrgIDs     []string
	createdUserEmails []string
}

func setupPhaseBTestEnv(t *testing.T, adminEmails []string, allowEnvFallback bool) *phaseBTestEnv {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv(testDatabaseURLEnv))
	if dsn == "" {
		t.Fatalf("%s is not set; start local PostgreSQL and export %s before running -tags=integration tests",
			testDatabaseURLEnv, testDatabaseURLEnv)
	}

	ctx := context.Background()
	db, err := tenant.OpenPostgresPool(ctx, dsn)
	if err != nil {
		t.Fatalf("open postgres pool: %v", err)
	}

	starter, err := tenant.NewSQLTxStarter(db)
	if err != nil {
		_ = db.Close()
		t.Fatalf("create sql tx starter: %v", err)
	}
	ensureRolesAndPlatformBaseline(t, db, starter)

	fastArgon := security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	}

	rt, err := postgres.BuildAPIRuntime(db, postgres.RuntimeConfig{
		JWTSecret:             "pg-phase-b-integration-secret-key-32-bytes-min",
		AccessTokenTTL:        15 * time.Minute,
		RefreshTokenTTL:       7 * 24 * time.Hour,
		CookieSecure:          false,
		PlatformAdminEmails:   adminEmails,
		AllowEnvAdminFallback: allowEnvFallback,
		Argon2Params:          &fastArgon,
	}, discardLogger())
	if err != nil {
		_ = db.Close()
		t.Fatalf("BuildAPIRuntime: %v", err)
	}

	srv := httptest.NewServer(rt.Router)
	env := &phaseBTestEnv{
		t:         t,
		ctx:       ctx,
		db:        db,
		rt:        rt,
		server:    srv,
		client:    &http.Client{Timeout: 15 * time.Second},
		hasher:    security.NewArgon2Hasher(fastArgon),
		runSuffix: strings.ReplaceAll(testUUIDv7(t), "-", "")[:10],
	}

	t.Cleanup(func() {
		srv.Close()
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		for _, schema := range env.createdSchemas {
			if err := tenant.ValidateSchemaName(schema); err == nil {
				_, _ = db.ExecContext(cleanCtx, fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schema))
			}
		}
		for _, orgID := range env.createdOrgIDs {
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.audit_logs WHERE target_organization_id = $1`, orgID)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.sessions WHERE active_organization_id = $1`, orgID)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.organization_memberships WHERE organization_id = $1`, orgID)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.subscription_agreements WHERE organization_id = $1`, orgID)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.tenant_provisioning_runs WHERE organization_id = $1`, orgID)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.organizations WHERE id = $1`, orgID)
			// Shops with invoices cannot be deleted (financial records are immutable); retire them so
			// fleet migrations and HQ pages skip their dropped schema.
			_, _ = db.ExecContext(cleanCtx, `UPDATE platform.organizations SET status = 'ARCHIVED', provisioning_status = 'FAILED' WHERE id = $1`, orgID)
		}
		for _, email := range env.createdUserEmails {
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.audit_logs WHERE actor_user_id IN (SELECT id FROM platform.users WHERE email = $1)`, email)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.platform_admins WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, email)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.sessions WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, email)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.organization_memberships WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, email)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.users WHERE email = $1`, email)
		}
		_ = db.Close()
	})

	return env
}

func (e *phaseBTestEnv) seedPlatformAdmin(email, password string) string {
	e.t.Helper()
	e.createdUserEmails = append(e.createdUserEmails, email)
	hash, err := e.hasher.Hash(password)
	if err != nil {
		e.t.Fatalf("hash admin password: %v", err)
	}
	userID := testUUIDv7(e.t)
	if err := e.rt.Users.CreateUser(e.ctx, authdomain.User{
		ID:              userID,
		Email:           email,
		PasswordHash:    hash,
		FullName:        "Phase B Test Super Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
	}); err != nil {
		e.t.Fatalf("seed platform admin: %v", err)
	}
	return userID
}

func (e *phaseBTestEnv) doHTTP(method, path, bearer, body string) (int, []byte) {
	e.t.Helper()
	var bodyReader io.Reader
	if body != "" {
		bodyReader = bytes.NewBufferString(body)
	}
	req, err := http.NewRequestWithContext(e.ctx, method, e.server.URL+path, bodyReader)
	if err != nil {
		e.t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("do request %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read response %s %s: %v", method, path, err)
	}
	return resp.StatusCode, raw
}

func (e *phaseBTestEnv) login(email, password, audience, orgID string) (int, struct {
	AccessToken        string `json:"access_token"`
	RefreshToken       string `json:"refresh_token"`
	MustChangePassword bool   `json:"must_change_password"`
}) {
	e.t.Helper()
	payload := map[string]any{
		"email":       email,
		"password":    password,
		"audience":    audience,
		"client_type": "mobile",
	}
	if orgID != "" {
		payload["organization_id"] = orgID
	}
	b, _ := json.Marshal(payload)
	code, raw := e.doHTTP(http.MethodPost, "/api/v1/auth/login", "", string(b))
	var out struct {
		AccessToken        string `json:"access_token"`
		RefreshToken       string `json:"refresh_token"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	_ = json.Unmarshal(raw, &out)
	return code, out
}

func (e *phaseBTestEnv) onboardOrg(adminToken, slug, name, ownerEmail, ownerPassword string, maxStaff int64) string {
	e.t.Helper()
	payload := map[string]any{
		"business_name":    name,
		"slug":             slug,
		"country_code":     "AE",
		"currency":         "AED",
		"timezone":         "Asia/Dubai",
		"locale":           "en-AE",
		"reference_prefix": "PB",
		"owner_email":      ownerEmail,
		"owner_full_name":  "Shop Owner",
		"owner_password":   ownerPassword,
	}
	if maxStaff > 0 {
		payload["initial_subscription"] = map[string]any{
			"plan_name":     "Phase B Plan",
			"status":        "ACTIVE",
			"billing_cycle": "MONTHLY",
			"price": map[string]any{
				"amount_minor": 49900,
				"currency":     "AED",
			},
			"starts_at": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
			"ends_at":   time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339),
			"usage_limits": map[string]any{
				"max_staff_users": maxStaff,
			},
		}
	}
	b, _ := json.Marshal(payload)
	code, raw := e.doHTTP(http.MethodPost, "/api/v1/platform/organizations", adminToken, string(b))
	if code != http.StatusCreated {
		e.t.Fatalf("onboard org %s: status=%d body=%s", slug, code, string(raw))
	}
	var res struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.ID == "" {
		e.t.Fatalf("decode onboard org response: %v (%s)", err, string(raw))
	}
	e.createdOrgIDs = append(e.createdOrgIDs, res.ID)

	var schema string
	if err := e.db.QueryRowContext(e.ctx, `SELECT schema_name FROM platform.organizations WHERE id = $1`, res.ID).Scan(&schema); err == nil && schema != "" {
		e.createdSchemas = append(e.createdSchemas, schema)
	}
	return res.ID
}

// TestPGPhaseB01_OrgLifecycleSuspendRejectJWTAndReactivate verifies organization edit persistence,
// suspension immediate JWT/refresh/login revocation, audit log persistence, multi-org isolation,
// and clean reactivation with data preservation against real PostgreSQL.
func TestPGPhaseB01_OrgLifecycleSuspendRejectJWTAndReactivate(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pb01-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pb01-owner-%s@shop.test", run)
	const adminPass = "AdminPass!2026PB01"
	const ownerPass = "OwnerPass!2026PB01"

	env := setupPhaseBTestEnv(t, nil, false)
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login status = %d, want 200", code)
	}

	org1ID := env.onboardOrg(adminLogin.AccessToken, "pb01-org1-"+run, "Al Noor Repairs One", ownerEmail, ownerPass, 0)
	org2ID := env.onboardOrg(adminLogin.AccessToken, "pb01-org2-"+run, "Al Noor Repairs Two", ownerEmail, ownerPass, 0)

	// Login multi-org owner into Org 1 and Org 2 independently.
	code, org1Login := env.login(ownerEmail, ownerPass, "shop", org1ID)
	if code != http.StatusOK {
		t.Fatalf("org1 login status = %d, want 200", code)
	}
	// Complete mandatory first-login password change so business routes are unlocked.
	const ownerPermanentPass = "OwnerPermanent!2026PB01"
	cpBody, _ := json.Marshal(map[string]string{
		"current_password": ownerPass,
		"new_password":     ownerPermanentPass,
	})
	code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", org1Login.AccessToken, string(cpBody))
	if code != http.StatusOK {
		t.Fatalf("org1 mandatory change-password status = %d body=%s", code, string(raw))
	}
	// Re-login into Org 1 and Org 2 after clearing must_change_password (since change-password revokes other sessions).
	code, org1Login = env.login(ownerEmail, ownerPermanentPass, "shop", org1ID)
	if code != http.StatusOK {
		t.Fatalf("org1 re-login status = %d, want 200", code)
	}
	code, org2Login := env.login(ownerEmail, ownerPermanentPass, "shop", org2ID)
	if code != http.StatusOK {
		t.Fatalf("org2 login status = %d, want 200", code)
	}

	// Edit Org 1 via PATCH and verify persistence.
	code, raw = env.doHTTP(http.MethodPatch, "/api/v1/platform/organizations/"+org1ID, adminLogin.AccessToken,
		`{"business_name":"Al Noor Precision Repairs","ref_prefix":"ANP"}`)
	if code != http.StatusOK {
		t.Fatalf("PATCH org1 status = %d body=%s", code, string(raw))
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/platform/organizations/"+org1ID, adminLogin.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("GET org1 detail status = %d body=%s", code, string(raw))
	}
	if !strings.Contains(string(raw), "Al Noor Precision Repairs") {
		t.Fatalf("expected updated business_name persisted in DB, got: %s", string(raw))
	}

	// Suspend Org 1 with reason.
	const suspendReason = "Non-payment past grace window"
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/platform/organizations/"+org1ID+"/suspend", adminLogin.AccessToken,
		fmt.Sprintf(`{"reason":%q}`, suspendReason))
	if code != http.StatusOK {
		t.Fatalf("POST suspend org1 status = %d body=%s", code, string(raw))
	}

	// Existing unexpired JWT for Org 1 MUST return 401.
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization", org1Login.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for existing org1 JWT after suspend, got %d: %s", code, string(raw))
	}

	// Refresh for Org 1 MUST return 401.
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/auth/refresh", "",
		fmt.Sprintf(`{"refresh_token":%q,"client_type":"mobile"}`, org1Login.RefreshToken))
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for org1 refresh after suspend, got %d: %s", code, string(raw))
	}

	// New login to Org 1 MUST return 403.
	code, _ = env.login(ownerEmail, ownerPermanentPass, "shop", org1ID)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 for org1 login while suspended, got %d", code)
	}

	// Audit log entry MUST be persisted in platform.audit_logs.
	var auditCount int
	if err := env.db.QueryRowContext(env.ctx, `
SELECT COUNT(*) FROM platform.audit_logs
WHERE target_organization_id = $1 AND action = 'ORGANIZATION_SUSPENDED' AND reason = $2`,
		org1ID, suspendReason,
	).Scan(&auditCount); err != nil {
		t.Fatalf("query audit_logs: %v", err)
	}
	if auditCount < 1 {
		t.Fatalf("expected ORGANIZATION_SUSPENDED audit log row in platform.audit_logs, found %d", auditCount)
	}

	// Unrelated Org 2 MUST still return 200 with its existing JWT!
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization", org2Login.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("expected unrelated org2 JWT to remain valid (200), got %d: %s", code, string(raw))
	}

	// Reactivate Org 1 -> login returns 200 and edited data is preserved.
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/platform/organizations/"+org1ID+"/reactivate", adminLogin.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("POST reactivate org1 status = %d body=%s", code, string(raw))
	}

	code, org1ReLogin := env.login(ownerEmail, ownerPermanentPass, "shop", org1ID)
	if code != http.StatusOK {
		t.Fatalf("expected 200 for org1 login after reactivation, got %d", code)
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization", org1ReLogin.AccessToken, "")
	if code != http.StatusOK || !strings.Contains(string(raw), "Al Noor Precision Repairs") {
		t.Fatalf("expected reactivated org1 data preserved, got status=%d body=%s", code, string(raw))
	}
}

// TestPGPhaseB02_OwnerPasswordResetAndMandatoryChangePassword verifies owner password reset
// revokes existing sessions, enforces must_change_password=true on login, and change-password
// clears the flag and revokes other sessions in PostgreSQL.
func TestPGPhaseB02_OwnerPasswordResetAndMandatoryChangePassword(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pb02-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pb02-owner-%s@shop.test", run)
	const adminPass = "AdminPass!2026PB02"
	const initialOwnerPass = "InitialOwner!2026"
	const newOwnerPass = "RotatedStrong!2026"

	env := setupPhaseBTestEnv(t, nil, false)
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login status = %d", code)
	}

	orgID := env.onboardOrg(adminLogin.AccessToken, "pb02-org-"+run, "Desert Fixers", ownerEmail, initialOwnerPass, 0)

	// Owner logs in and gets an active session.
	code, oldLogin := env.login(ownerEmail, initialOwnerPass, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("owner initial login status = %d", code)
	}

	// Super Admin resets owner password.
	code, raw := env.doHTTP(http.MethodPost, "/api/v1/platform/organizations/"+orgID+"/reset-owner-password", adminLogin.AccessToken, `{}`)
	if code != http.StatusOK {
		t.Fatalf("reset-owner-password status = %d body=%s", code, string(raw))
	}
	var resetResp struct {
		TemporaryPassword  string `json:"temporary_password"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	if err := json.Unmarshal(raw, &resetResp); err != nil || resetResp.TemporaryPassword == "" {
		t.Fatalf("decode reset-owner-password: %v (%s)", err, string(raw))
	}
	if !resetResp.MustChangePassword {
		t.Fatalf("expected must_change_password=true on reset response")
	}

	// Old JWT MUST be rejected immediately (401).
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization", oldLogin.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old owner JWT after password reset, got %d: %s", code, string(raw))
	}

	// Login with temporary password returns must_change_password=true.
	code, tempLogin1 := env.login(ownerEmail, resetResp.TemporaryPassword, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("login with temp password status = %d", code)
	}
	if !tempLogin1.MustChangePassword {
		t.Fatalf("expected must_change_password=true when logging in with temp password")
	}

	// Create a second session to verify change-password revokes other sessions.
	code, tempLogin2 := env.login(ownerEmail, resetResp.TemporaryPassword, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("second login with temp password status = %d", code)
	}

	// Call POST /api/v1/auth/change-password using session 1.
	cpBody, _ := json.Marshal(map[string]string{
		"current_password": resetResp.TemporaryPassword,
		"new_password":     newOwnerPass,
	})
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", tempLogin1.AccessToken, string(cpBody))
	if code != http.StatusOK {
		t.Fatalf("change-password status = %d body=%s", code, string(raw))
	}

	// Session 1 remains valid and /me shows must_change_password=false.
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/me", tempLogin1.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("GET /me after change-password status = %d body=%s", code, string(raw))
	}
	var meResp struct {
		MustChangePassword bool `json:"must_change_password"`
	}
	_ = json.Unmarshal(raw, &meResp)
	if meResp.MustChangePassword {
		t.Fatalf("expected must_change_password=false after change-password")
	}

	// Session 2 MUST be revoked (401).
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/me", tempLogin2.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for other session after change-password, got %d: %s", code, string(raw))
	}
}

// TestPGPhaseB03_StaffLifecycleRoleDowngradeAndQuota verifies staff creation, immediate JWT
// revocation upon role downgrade, deactivation/reactivation session controls, and max_staff_users quota.
func TestPGPhaseB03_StaffLifecycleRoleDowngradeAndQuota(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pb03-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pb03-owner-%s@shop.test", run)
	staff1Email := fmt.Sprintf("pb03-staff1-%s@shop.test", run)
	staff2Email := fmt.Sprintf("pb03-staff2-%s@shop.test", run)
	const adminPass = "AdminPass!2026PB03"
	const ownerPass = "OwnerPass!2026PB03"
	const staffPass = "StaffPass!2026PB03"

	env := setupPhaseBTestEnv(t, nil, false)
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail, staff1Email, staff2Email)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login status = %d", code)
	}

	// max_staff_users = 2 (1 owner + 1 staff = full quota).
	orgID := env.onboardOrg(adminLogin.AccessToken, "pb03-org-"+run, "Quota Workshop", ownerEmail, ownerPass, 2)

	code, ownerLogin := env.login(ownerEmail, ownerPass, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("owner login status = %d", code)
	}
	const ownerPermanentPass = "OwnerPermanent!2026PB03"
	cpBody, _ := json.Marshal(map[string]string{
		"current_password": ownerPass,
		"new_password":     ownerPermanentPass,
	})
	code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", ownerLogin.AccessToken, string(cpBody))
	if code != http.StatusOK {
		t.Fatalf("owner mandatory change-password status = %d body=%s", code, string(raw))
	}

	// Create staff member with manager role.
	createStaffBody, _ := json.Marshal(map[string]any{
		"email":     staff1Email,
		"full_name": "Tariq Manager",
		"role_key":  "manager",
		"password":  staffPass,
	})
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/organization/staff", ownerLogin.AccessToken, string(createStaffBody))
	if code != http.StatusCreated {
		t.Fatalf("create staff1 status = %d body=%s", code, string(raw))
	}
	var staff1Resp struct {
		UserID  string `json:"user_id"`
		RoleKey string `json:"role_key"`
	}
	if err := json.Unmarshal(raw, &staff1Resp); err != nil || staff1Resp.UserID == "" {
		t.Fatalf("decode staff1: %v (%s)", err, string(raw))
	}

	// Login as staff1 (manager), clear mandatory temp password, and confirm elevated access works.
	code, managerLogin := env.login(staff1Email, staffPass, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("staff1 manager login status = %d", code)
	}
	const staffPermanentPass = "StaffPermanent!2026PB03"
	staffCP, _ := json.Marshal(map[string]string{
		"current_password": staffPass,
		"new_password":     staffPermanentPass,
	})
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", managerLogin.AccessToken, string(staffCP))
	if code != http.StatusOK {
		t.Fatalf("staff1 change-password status = %d body=%s", code, string(raw))
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization/staff", managerLogin.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("manager GET /organization/staff status = %d body=%s", code, string(raw))
	}

	// Owner downgrades staff1 role from manager -> technician.
	code, raw = env.doHTTP(http.MethodPatch, "/api/v1/organization/staff/"+staff1Resp.UserID, ownerLogin.AccessToken, `{"role_key":"technician"}`)
	if code != http.StatusOK {
		t.Fatalf("downgrade staff1 status = %d body=%s", code, string(raw))
	}

	// Previously issued manager JWT MUST be immediately rejected (401 SESSION_REVOKED).
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization/staff", managerLogin.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for stale manager JWT after role downgrade, got %d: %s", code, string(raw))
	}

	// Audit log entry STAFF_ROLE_UPDATED must be persisted.
	var roleAuditCount int
	if err := env.db.QueryRowContext(env.ctx, `
SELECT COUNT(*) FROM platform.audit_logs
WHERE target_organization_id = $1 AND action = 'STAFF_ROLE_UPDATED' AND target_resource_id = $2`,
		orgID, staff1Resp.UserID,
	).Scan(&roleAuditCount); err != nil {
		t.Fatalf("query STAFF_ROLE_UPDATED audit log: %v", err)
	}
	if roleAuditCount < 1 {
		t.Fatalf("expected STAFF_ROLE_UPDATED audit log row, found %d", roleAuditCount)
	}

	// Re-login as technician: /me returns TECHNICIAN and staff listing is 403.
	code, techLogin := env.login(staff1Email, staffPermanentPass, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("staff1 technician re-login status = %d", code)
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization/staff", techLogin.AccessToken, "")
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 for technician calling /organization/staff, got %d: %s", code, string(raw))
	}

	// Deactivate staff1 -> existing technician JWT immediately rejected (401).
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/organization/staff/"+staff1Resp.UserID+"/deactivate", ownerLogin.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("deactivate staff1 status = %d body=%s", code, string(raw))
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/me", techLogin.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for deactivated staff JWT, got %d: %s", code, string(raw))
	}

	// Reactivate staff1 -> succeeds (active staff = 2 == max_staff_users).
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/organization/staff/"+staff1Resp.UserID+"/reactivate", ownerLogin.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("reactivate staff1 status = %d body=%s", code, string(raw))
	}

	// Attempt to add a 3rd active staff member -> 403 STAFF_LIMIT_REACHED.
	createStaff2Body, _ := json.Marshal(map[string]any{
		"email":     staff2Email,
		"full_name": "Extra Receptionist",
		"role_key":  "receptionist",
		"password":  staffPass,
	})
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/organization/staff", ownerLogin.AccessToken, string(createStaff2Body))
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 STAFF_LIMIT_REACHED when exceeding max_staff_users, got %d: %s", code, string(raw))
	}
	if !strings.Contains(string(raw), "STAFF_LIMIT_REACHED") {
		t.Fatalf("expected error code STAFF_LIMIT_REACHED, got: %s", string(raw))
	}
}

// TestPGPhaseB04_PlatformAdminDBAuthorityAndDeactivation verifies platform.platform_admins is
// strictly authoritative: setting is_active=FALSE immediately rejects both existing unexpired JWTs
// and new logins even when the email is present in PLATFORM_ADMIN_EMAILS.
func TestPGPhaseB04_PlatformAdminDBAuthorityAndDeactivation(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pb04-admin-%s@tevvit.test", run)
	const adminPass = "AdminPass!2026PB04"

	// Explicitly supply adminEmail in PlatformAdminEmails AND allowEnvFallback=true to prove
	// that an is_active=FALSE row in platform.platform_admins STILL blocks authentication!
	env := setupPhaseBTestEnv(t, []string{adminEmail}, true)
	adminUserID := env.seedPlatformAdmin(adminEmail, adminPass)

	// Active row in platform.platform_admins allows login and /api/v1/platform/organizations.
	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("active platform admin login status = %d, want 200", code)
	}
	code, raw := env.doHTTP(http.MethodGet, "/api/v1/platform/organizations", adminLogin.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("active platform admin GET /platform/organizations status = %d body=%s", code, string(raw))
	}

	// Deactivate the row in platform.platform_admins directly in PostgreSQL.
	if _, err := env.db.ExecContext(env.ctx,
		`UPDATE platform.platform_admins SET is_active = FALSE, updated_at = NOW() WHERE user_id = $1`,
		adminUserID,
	); err != nil {
		t.Fatalf("deactivate platform_admins row: %v", err)
	}

	// Existing unexpired platform_admin JWT MUST be rejected immediately (401).
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/platform/organizations", adminLogin.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for existing platform_admin JWT after DB deactivation, got %d: %s", code, string(raw))
	}

	// New login MUST be rejected even though adminEmail is in PLATFORM_ADMIN_EMAILS.
	code, _ = env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 for deactivated platform_admin login even with env email configured, got %d", code)
	}
}
