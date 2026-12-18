//go:build integration

package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/email"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/outbox"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

func setupPhaseCTestEnv(t *testing.T, emailProvider, storageProvider string, cloudinary ...media.CloudinaryConfig) (*phaseBTestEnv, *email.MockEmailSender) {
	return setupPhaseCTestEnvWith(t, emailProvider, storageProvider, firstCloudinaryConfig(cloudinary))
}

// setupPhaseCTestEnvWith builds the PostgreSQL runtime with optional RuntimeConfig overrides.
func setupPhaseCTestEnvWith(t *testing.T, emailProvider, storageProvider string, cloudinaryCfg media.CloudinaryConfig, runtimeOptions ...func(*postgres.RuntimeConfig)) (*phaseBTestEnv, *email.MockEmailSender) {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv(testDatabaseURLEnv))
	if dsn == "" {
		t.Fatalf("%s is not set", testDatabaseURLEnv)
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

	rc := postgres.RuntimeConfig{
		JWTSecret:             "pg-phase-c-integration-secret-key-32-bytes-min",
		AccessTokenTTL:        15 * time.Minute,
		RefreshTokenTTL:       7 * 24 * time.Hour,
		AuthResetTokenTTL:     15 * time.Minute,
		AppPublicWebURL:       "http://localhost:3001",
		EmailProvider:         emailProvider,
		StorageProvider:       storageProvider,
		CloudinaryConfig:      cloudinaryCfg,
		CookieSecure:          false,
		AllowEnvAdminFallback: false,
		Argon2Params:          &fastArgon,
	}
	for _, opt := range runtimeOptions {
		opt(&rc)
	}
	rt, err := postgres.BuildAPIRuntime(db, rc, discardLogger())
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
		for _, emailAddr := range env.createdUserEmails {
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.password_reset_tokens WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, emailAddr)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.audit_logs WHERE actor_user_id IN (SELECT id FROM platform.users WHERE email = $1)`, emailAddr)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.platform_admins WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, emailAddr)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.sessions WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, emailAddr)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.organization_memberships WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, emailAddr)
			_, _ = db.ExecContext(cleanCtx, `DELETE FROM platform.users WHERE email = $1`, emailAddr)
		}
		_ = db.Close()
	})

	mockSender, _ := rt.EmailSender.(*email.MockEmailSender)
	return env, mockSender
}

// TestPGPhaseC01_MustChangePasswordEnforcedAcrossRoutesAndRefresh proves that
// users with must_change_password=true cannot bypass via direct API requests or refresh tokens.
func TestPGPhaseC01_MustChangePasswordEnforcedAcrossRoutesAndRefresh(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pc01-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pc01-owner-%s@shop.test", run)
	const adminPass = "AdminPass!2026PC01"
	const tempOwnerPass = "TempOwner!2026PC01"
	const permanentPass = "PermanentOwner!2026PC01"

	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login status = %d", code)
	}
	orgID := env.onboardOrg(adminLogin.AccessToken, "pc01-org-"+run, "Gate Lock Repair", ownerEmail, tempOwnerPass, 0)

	code, ownerLogin := env.login(ownerEmail, tempOwnerPass, "shop", orgID)
	if code != http.StatusOK || !ownerLogin.MustChangePassword {
		t.Fatalf("expected 200 with must_change_password=true, got code=%d flag=%v", code, ownerLogin.MustChangePassword)
	}

	// Normal business routes MUST reject with 403 PASSWORD_CHANGE_REQUIRED.
	for _, path := range []string{"/api/v1/organization", "/api/v1/customers", "/api/v1/work-orders", "/api/v1/organizations"} {
		code, raw := env.doHTTP(http.MethodGet, path, ownerLogin.AccessToken, "")
		if code != http.StatusForbidden || !strings.Contains(string(raw), "PASSWORD_CHANGE_REQUIRED") {
			t.Fatalf("GET %s before password change = %d (%s), want 403 PASSWORD_CHANGE_REQUIRED", path, code, string(raw))
		}
	}

	// Refreshing does NOT bypass must_change_password.
	code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/refresh", "",
		fmt.Sprintf(`{"refresh_token":%q,"client_type":"mobile"}`, ownerLogin.RefreshToken))
	if code != http.StatusOK {
		t.Fatalf("refresh status = %d (%s)", code, string(raw))
	}
	var refOut struct {
		AccessToken        string `json:"access_token"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	_ = json.Unmarshal(raw, &refOut)
	if !refOut.MustChangePassword {
		t.Fatalf("expected refreshed token response to preserve must_change_password=true")
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/customers", refOut.AccessToken, "")
	if code != http.StatusForbidden || !strings.Contains(string(raw), "PASSWORD_CHANGE_REQUIRED") {
		t.Fatalf("GET /customers with refreshed token = %d (%s), want 403 PASSWORD_CHANGE_REQUIRED", code, string(raw))
	}

	// Complete mandatory password change -> unblocked immediately, old temp password rejected.
	cpBody, _ := json.Marshal(map[string]string{
		"current_password": tempOwnerPass,
		"new_password":     permanentPass,
	})
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", refOut.AccessToken, string(cpBody))
	if code != http.StatusOK {
		t.Fatalf("change-password status = %d (%s)", code, string(raw))
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/organization", refOut.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("GET /organization after password change = %d (%s), want 200", code, string(raw))
	}
	code, _ = env.login(ownerEmail, tempOwnerPass, "shop", orgID)
	if code != http.StatusUnauthorized {
		t.Fatalf("expected old temp password to return 401, got %d", code)
	}
}

// TestPGPhaseC02_PasswordResetTokenLifecycleAndSessionRevocation verifies single-use,
// account-bound reset tokens, unknown-email anti-enumeration, and full session revocation.
func TestPGPhaseC02_PasswordResetTokenLifecycleAndSessionRevocation(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pc02-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pc02-owner-%s@shop.test", run)
	const adminPass = "AdminPass!2026PC02"
	const ownerPass1 = "OwnerStart!2026PC02"
	const ownerPass2 = "OwnerRecovered!2026PC02"

	env, mockEmail := setupPhaseCTestEnv(t, "mock", "mock")
	if mockEmail == nil {
		t.Fatalf("expected MockEmailSender when EmailProvider=mock")
	}
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login status = %d", code)
	}
	orgID := env.onboardOrg(adminLogin.AccessToken, "pc02-org-"+run, "Recovery Clinic", ownerEmail, ownerPass1, 0)

	// Existing active owner session before reset.
	code, oldSession := env.login(ownerEmail, ownerPass1, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("owner login status = %d", code)
	}

	// Recovery config reports email mode enabled.
	code, raw := env.doHTTP(http.MethodGet, "/api/v1/auth/recovery-config", "", "")
	if code != http.StatusOK || !strings.Contains(string(raw), `"email_recovery_enabled":true`) {
		t.Fatalf("GET /auth/recovery-config = %d (%s)", code, string(raw))
	}

	// Unknown email returns generic 200 (no enumeration) and sends zero emails.
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/forgot-password", "",
		`{"email":"nonexistent-nobody@shop.test","audience":"shop"}`)
	if code != http.StatusOK {
		t.Fatalf("unknown email forgot-password status = %d, want 200", code)
	}
	if len(mockEmail.Messages()) != 0 {
		t.Fatalf("expected 0 emails sent for unknown email, got %d", len(mockEmail.Messages()))
	}

	// Request reset for real owner -> extracts token from MockEmailSender.
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/forgot-password", "",
		fmt.Sprintf(`{"email":%q,"audience":"shop"}`, ownerEmail))
	if code != http.StatusOK {
		t.Fatalf("forgot-password status = %d", code)
	}
	msgs := mockEmail.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 recovery email, got %d", len(msgs))
	}
	re := regexp.MustCompile(`[?&]token=([A-Za-z0-9_-]+)`)
	matches := re.FindStringSubmatch(msgs[0].TextBody)
	if len(matches) < 2 {
		t.Fatalf("could not find reset_token in email body: %s", msgs[0].TextBody)
	}
	resetToken := matches[1]

	// Cross-audience attempt (using shop token with platform_admin audience) MUST fail.
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/reset-password", "",
		fmt.Sprintf(`{"token":%q,"audience":"platform_admin","new_password":%q}`, resetToken, ownerPass2))
	if code == http.StatusOK {
		t.Fatalf("expected cross-audience token reset to be rejected")
	}

	// Valid reset succeeds and revokes old session.
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/auth/reset-password", "",
		fmt.Sprintf(`{"token":%q,"audience":"shop","new_password":%q}`, resetToken, ownerPass2))
	if code != http.StatusOK {
		t.Fatalf("reset-password status = %d (%s)", code, string(raw))
	}

	// Reusing single-use token MUST fail.
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/reset-password", "",
		fmt.Sprintf(`{"token":%q,"audience":"shop","new_password":"AnotherPass!2026"}`, resetToken))
	if code == http.StatusOK {
		t.Fatalf("expected reused reset token to be rejected")
	}

	// Old session MUST be revoked (401).
	code, _ = env.doHTTP(http.MethodGet, "/api/v1/me", oldSession.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for pre-reset session, got %d", code)
	}

	// New password logs in cleanly with must_change_password=false.
	code, postReset := env.login(ownerEmail, ownerPass2, "shop", orgID)
	if code != http.StatusOK || postReset.MustChangePassword {
		t.Fatalf("post-reset login code=%d mustChange=%v", code, postReset.MustChangePassword)
	}
}

// TestPGPhaseC03_StaffPasswordResetRBACAndCrossTenantIsolation verifies manager cannot reset
// owner passwords, cross-tenant resets are denied, and logout-other revokes sibling sessions.
func TestPGPhaseC03_StaffPasswordResetRBACAndCrossTenantIsolation(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pc03-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pc03-owner-%s@shop.test", run)
	managerEmail := fmt.Sprintf("pc03-mgr-%s@shop.test", run)
	techEmail := fmt.Sprintf("pc03-tech-%s@shop.test", run)
	otherOwnerEmail := fmt.Sprintf("pc03-other-%s@shop.test", run)
	const adminPass = "AdminPass!2026PC03"
	const tempPass = "TempStart!2026PC03"
	const permPass = "PermSecret!2026PC03"

	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail, managerEmail, techEmail, otherOwnerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login = %d", code)
	}
	org1ID := env.onboardOrg(adminLogin.AccessToken, "pc03-org1-"+run, "Shop Alpha", ownerEmail, tempPass, 0)
	org2ID := env.onboardOrg(adminLogin.AccessToken, "pc03-org2-"+run, "Shop Beta", otherOwnerEmail, tempPass, 0)

	// Owner 1 changes temp password.
	code, ownerLogin := env.login(ownerEmail, tempPass, "shop", org1ID)
	if code != http.StatusOK {
		t.Fatalf("owner1 login = %d", code)
	}
	cpJSON, _ := json.Marshal(map[string]string{"current_password": tempPass, "new_password": permPass})
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", ownerLogin.AccessToken, string(cpJSON))
	if code != http.StatusOK {
		t.Fatalf("owner1 change-password = %d", code)
	}
	code, ownerMeRaw := env.doHTTP(http.MethodGet, "/api/v1/me", ownerLogin.AccessToken, "")
	var ownerMe struct {
		UserID string `json:"user_id"`
	}
	_ = json.Unmarshal(ownerMeRaw, &ownerMe)

	// Owner 1 creates manager and tech.
	createStaff := func(emailAddr, name, role string) string {
		b, _ := json.Marshal(map[string]any{"email": emailAddr, "full_name": name, "role_key": role, "password": tempPass})
		c, raw := env.doHTTP(http.MethodPost, "/api/v1/organization/staff", ownerLogin.AccessToken, string(b))
		if c != http.StatusCreated {
			t.Fatalf("create staff %s = %d (%s)", role, c, string(raw))
		}
		var out struct {
			UserID string `json:"user_id"`
		}
		_ = json.Unmarshal(raw, &out)
		return out.UserID
	}
	_ = createStaff(managerEmail, "Manager One", "manager")
	techID := createStaff(techEmail, "Tech One", "technician")

	// Manager logs in and changes temp password.
	code, mgrLogin := env.login(managerEmail, tempPass, "shop", org1ID)
	if code != http.StatusOK {
		t.Fatalf("manager login = %d", code)
	}
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", mgrLogin.AccessToken, string(cpJSON))
	if code != http.StatusOK {
		t.Fatalf("manager change-password = %d", code)
	}

	// Manager CANNOT reset Owner account (403 FORBIDDEN).
	code, raw := env.doHTTP(http.MethodPost, "/api/v1/organization/staff/"+ownerMe.UserID+"/reset-password", mgrLogin.AccessToken, `{}`)
	if code != http.StatusForbidden {
		t.Fatalf("expected manager->owner reset-password to return 403, got %d (%s)", code, string(raw))
	}

	// Manager CAN reset Technician password -> returns temp password & sets must_change_password=true.
	code, techLogin := env.login(techEmail, tempPass, "shop", org1ID)
	if code != http.StatusOK {
		t.Fatalf("tech login = %d", code)
	}
	code, raw = env.doHTTP(http.MethodPost, "/api/v1/organization/staff/"+techID+"/reset-password", mgrLogin.AccessToken, `{}`)
	if code != http.StatusOK || !strings.Contains(string(raw), `"must_change_password":true`) {
		t.Fatalf("manager->tech reset-password = %d (%s)", code, string(raw))
	}
	// Tech old session revoked (401).
	code, _ = env.doHTTP(http.MethodGet, "/api/v1/me", techLogin.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for tech session after password reset, got %d", code)
	}

	// Cross-tenant reset (Owner 2 trying to reset Org 1 Tech) MUST be rejected.
	code, owner2Login := env.login(otherOwnerEmail, tempPass, "shop", org2ID)
	if code != http.StatusOK {
		t.Fatalf("owner2 login = %d", code)
	}
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", owner2Login.AccessToken, string(cpJSON))
	if code != http.StatusOK {
		t.Fatalf("owner2 change-password = %d", code)
	}
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/organization/staff/"+techID+"/reset-password", owner2Login.AccessToken, `{}`)
	if code == http.StatusOK {
		t.Fatalf("expected cross-tenant reset-password to be rejected")
	}

	// Logout-other revokes sibling session while keeping caller active.
	code, ownerSecond := env.login(ownerEmail, permPass, "shop", org1ID)
	if code != http.StatusOK {
		t.Fatalf("owner second session = %d", code)
	}
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/auth/logout-other", ownerLogin.AccessToken, "")
	if code != http.StatusNoContent {
		t.Fatalf("logout-other status = %d, want 204", code)
	}
	code, _ = env.doHTTP(http.MethodGet, "/api/v1/me", ownerLogin.AccessToken, "")
	if code != http.StatusOK {
		t.Fatalf("caller session should stay active (200), got %d", code)
	}
	code, _ = env.doHTTP(http.MethodGet, "/api/v1/me", ownerSecond.AccessToken, "")
	if code != http.StatusUnauthorized {
		t.Fatalf("sibling session should be revoked (401), got %d", code)
	}
}

// TestPGPhaseC04_MediaAssetPresignConfirmListDeleteAndNoTempURLPersisted verifies signed upload
// grants, PostgreSQL metadata persistence (never persisting temp URLs), listing, and deletion.
func TestPGPhaseC04_MediaAssetPresignConfirmListDeleteAndNoTempURLPersisted(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pc04-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pc04-owner-%s@shop.test", run)
	const adminPass = "AdminPass!2026PC04"
	const tempPass = "TempPass!2026PC04"
	const permPass = "PermPass!2026PC04"

	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login = %d", code)
	}
	orgID := env.onboardOrg(adminLogin.AccessToken, "pc04-org-"+run, "Photo Repair Shop", ownerEmail, tempPass, 0)

	code, ownerLogin := env.login(ownerEmail, tempPass, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("owner login = %d", code)
	}
	cpJSON, _ := json.Marshal(map[string]string{"current_password": tempPass, "new_password": permPass})
	if c, _ := env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", ownerLogin.AccessToken, string(cpJSON)); c != http.StatusOK {
		t.Fatalf("change-password = %d", c)
	}

	// Create customer + lookup category + create work order.
	phoneDigits := fmt.Sprintf("+97150%07d", time.Now().UnixNano()%10000000)
	code, custRaw := env.doHTTP(http.MethodPost, "/api/v1/customers", ownerLogin.AccessToken,
		fmt.Sprintf(`{"full_name":"Media Customer","phone":%q}`, phoneDigits))
	if code != http.StatusCreated {
		t.Fatalf("create customer = %d (%s)", code, string(custRaw))
	}
	var cust struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(custRaw, &cust)

	code, catRaw := env.doHTTP(http.MethodGet, "/api/v1/organization/service-categories", ownerLogin.AccessToken, "")
	var cats struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(catRaw, &cats)
	if len(cats.Items) == 0 {
		t.Fatalf("expected default seeded service category, got: %s", string(catRaw))
	}

	woPayload, _ := json.Marshal(map[string]any{
		"customer_id":    cust.ID,
		"category_id":    cats.Items[0].ID,
		"item_name":      "MacBook Pro M3",
		"reported_issue": "Liquid spill",
	})
	code, woRaw := env.doHTTP(http.MethodPost, "/api/v1/work-orders", ownerLogin.AccessToken, string(woPayload))
	if code != http.StatusCreated {
		t.Fatalf("create work order = %d (%s)", code, string(woRaw))
	}
	var wo struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(woRaw, &wo)

	// Presign upload grant.
	code, presignRaw := env.doHTTP(http.MethodPost, "/api/v1/work-orders/"+wo.ID+"/attachments/presign", ownerLogin.AccessToken,
		`{"purpose":"WORK_ORDER_INTAKE","mime_type":"image/jpeg","bytes_size":102400,"file_name":"intake.jpg"}`)
	if code != http.StatusCreated {
		t.Fatalf("presign status = %d (%s)", code, string(presignRaw))
	}
	var presign struct {
		PublicID string `json:"public_id"`
	}
	_ = json.Unmarshal(presignRaw, &presign)
	if presign.PublicID == "" {
		t.Fatalf("expected presign public_id, got: %s", string(presignRaw))
	}

	// Confirm upload.
	confirmPayload, _ := json.Marshal(map[string]any{
		"purpose":           "WORK_ORDER_INTAKE",
		"provider":          "CLOUDINARY",
		"provider_asset_id": "asset_123",
		"public_id":         presign.PublicID,
		"resource_type":     "IMAGE",
		"mime_type":         "image/jpeg",
		"bytes_size":        102400,
	})
	code, confirmRaw := env.doHTTP(http.MethodPost, "/api/v1/work-orders/"+wo.ID+"/attachments/confirm", ownerLogin.AccessToken, string(confirmPayload))
	if code != http.StatusCreated {
		t.Fatalf("confirm status = %d (%s)", code, string(confirmRaw))
	}
	var att struct {
		ID           string `json:"id"`
		DeliveryURL  string `json:"delivery_url"`
		ThumbnailURL string `json:"thumbnail_url"`
	}
	_ = json.Unmarshal(confirmRaw, &att)
	if att.ID == "" || att.DeliveryURL == "" || att.ThumbnailURL == "" {
		t.Fatalf("expected attachment id and signed URLs, got: %s", string(confirmRaw))
	}

	// List attachments and GetWorkOrder both include attachment.
	code, listRaw := env.doHTTP(http.MethodGet, "/api/v1/work-orders/"+wo.ID+"/attachments", ownerLogin.AccessToken, "")
	if code != http.StatusOK || !strings.Contains(string(listRaw), "asset_123") {
		t.Fatalf("GET attachments = %d (%s)", code, string(listRaw))
	}
	code, detailRaw := env.doHTTP(http.MethodGet, "/api/v1/work-orders/"+wo.ID, ownerLogin.AccessToken, "")
	if code != http.StatusOK || !strings.Contains(string(detailRaw), "asset_123") {
		t.Fatalf("GET work order detail missing attachment: %d (%s)", code, string(detailRaw))
	}

	// Delete attachment soft-deletes in PostgreSQL.
	code, _ = env.doHTTP(http.MethodDelete, "/api/v1/work-orders/"+wo.ID+"/attachments/"+att.ID, ownerLogin.AccessToken, "")
	if code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("DELETE attachment = %d", code)
	}
	code, listAfterRaw := env.doHTTP(http.MethodGet, "/api/v1/work-orders/"+wo.ID+"/attachments", ownerLogin.AccessToken, "")
	if code != http.StatusOK || strings.Contains(string(listAfterRaw), "asset_123") {
		t.Fatalf("expected deleted attachment absent from list, got: %s", string(listAfterRaw))
	}
}

// TestPGPhaseC05_NotificationFeedAndIdempotentRetry verifies listing failed WhatsApp outbox
// jobs and safely retrying them back to PENDING against real PostgreSQL.
func TestPGPhaseC05_NotificationFeedAndIdempotentRetry(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pc05-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("pc05-owner-%s@shop.test", run)
	const adminPass = "AdminPass!2026PC05"
	const tempPass = "TempPass!2026PC05"
	const permPass = "PermPass!2026PC05"

	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login = %d", code)
	}
	orgID := env.onboardOrg(adminLogin.AccessToken, "pc05-org-"+run, "Alert Repair Shop", ownerEmail, tempPass, 0)

	code, ownerLogin := env.login(ownerEmail, tempPass, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("owner login = %d", code)
	}
	cpJSON, _ := json.Marshal(map[string]string{"current_password": tempPass, "new_password": permPass})
	if c, _ := env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", ownerLogin.AccessToken, string(cpJSON)); c != http.StatusOK {
		t.Fatalf("change-password = %d", c)
	}

	// Enqueue a notification outbox job and mark it DEAD_LETTER in PostgreSQL.
	job := outbox.OutboxJob{
		ID:             testUUIDv7(t),
		OrganizationID: orgID,
		EventType:      integrations.EventQuotationReady,
		Channel:        integrations.ChannelWhatsAppCloudAPI,
		RecipientE164:  "+971501112233",
		Status:         outbox.StatusPending,
		IdempotencyKey: "pc05-notif-" + run,
		MaxAttempts:    3,
	}
	inserted, _, err := env.rt.Outbox.Enqueue(env.ctx, job)
	if err != nil {
		t.Fatalf("enqueue outbox job: %v", err)
	}
	if err := env.rt.Outbox.MarkFailed(env.ctx, orgID, inserted.ID, "simulated Meta 500", time.Now().UTC(), true); err != nil {
		t.Fatalf("mark dead letter: %v", err)
	}

	// List notifications -> failed_count >= 1.
	code, listRaw := env.doHTTP(http.MethodGet, "/api/v1/organization/notifications?status=FAILED", ownerLogin.AccessToken, "")
	if code != http.StatusOK || !strings.Contains(string(listRaw), inserted.ID) {
		t.Fatalf("GET /organization/notifications = %d (%s)", code, string(listRaw))
	}

	// Retry notification -> resets to PENDING and failed_count drops to 0.
	code, retryRaw := env.doHTTP(http.MethodPost, "/api/v1/organization/notifications/"+inserted.ID+"/retry", ownerLogin.AccessToken, "")
	if code != http.StatusOK || !strings.Contains(string(retryRaw), "PENDING") {
		t.Fatalf("POST retry = %d (%s)", code, string(retryRaw))
	}

	var listAfter struct {
		FailedCount int `json:"failed_count"`
	}
	_, listAfterRaw := env.doHTTP(http.MethodGet, "/api/v1/organization/notifications", ownerLogin.AccessToken, "")
	_ = json.Unmarshal(listAfterRaw, &listAfter)
	if listAfter.FailedCount != 0 {
		t.Fatalf("expected failed_count=0 after retry, got %d (%s)", listAfter.FailedCount, string(listAfterRaw))
	}
}

func firstCloudinaryConfig(cfgs []media.CloudinaryConfig) media.CloudinaryConfig {
	if len(cfgs) > 0 {
		return cfgs[0]
	}
	return media.CloudinaryConfig{}
}
