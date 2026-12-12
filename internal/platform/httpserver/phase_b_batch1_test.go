package httpserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

func setupPhaseBTestRouter(t *testing.T) (http.Handler, *authapp.InMemoryUserRepository, *orgapp.InMemoryOrganizationRepository, *subapp.Service, string, string) {
	t.Helper()

	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("phase-b-batch-1-jwt-secret-key-32bytes!", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner: %v", err)
	}

	users := authapp.NewInMemoryUserRepository()
	sessions := authapp.NewInMemorySessionRepository()
	authSvc := authapp.NewService(users, sessions, hasher, signer, 7*24*time.Hour)

	subSvc := subapp.NewService(subapp.NewInMemorySubscriptionRepository())
	orgRepo := orgapp.NewInMemoryOrganizationRepository()
	orgSvc := orgapp.NewService(
		orgRepo,
		orgapp.WithSubscriptionService(subSvc),
		orgapp.WithSessionRevoker(httpSessionRevokerAdapter{auth: authSvc}),
		orgapp.WithStaffDirectory(NewInMemoryStaffDirectory(users)),
		orgapp.WithPasswordHasher(hasher),
	)
	authSvc.WithOrganizationStatusChecker(orgSvc)

	now := time.Now().UTC()
	orgA := orgdomain.Organization{
		ID:                 "11111111-1111-4111-8111-111111111111",
		Slug:               "alpha-repair",
		SchemaName:         "tenant_aaaaaaaaaaaa",
		BusinessName:       "Alpha Electronics Repair",
		Status:             orgdomain.OrgStatusActive,
		ProvisioningStatus: orgdomain.ProvisioningReady,
		SchemaVersion:      3,
		CountryCode:        "AE",
		CurrencyCode:       "AED",
		Timezone:           "Asia/Dubai",
		Locale:             "en-AE",
		RefPrefix:          "ALP",
		RefPadding:         6,
		OwnerUserID:        "22222222-2222-4222-8222-222222222222",
		OwnerEmail:         "owner@alpha.ae",
		Branding: orgdomain.Branding{
			PrimaryColor:    "#4F46E5",
			SecondaryColor:  "#818CF8",
			BrandingVersion: 1,
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	orgB := orgA
	orgB.ID = "33333333-3333-4333-8333-333333333333"
	orgB.Slug = "beta-repair"
	orgB.SchemaName = "tenant_bbbbbbbbbbbb"
	orgB.BusinessName = "Beta Repair Hub"
	_ = orgRepo.Create(t.Context(), orgA)
	_ = orgRepo.Create(t.Context(), orgB)

	// Subscription for Org A with max_staff_users = 2 (owner + 1 staff)
	_, err = subSvc.CreateAgreement(t.Context(), subapp.CreateAgreementInput{
		OrganizationID:             orgA.ID,
		PlanName:                   "Starter",
		Status:                     subdomain.StatusActive,
		BillingInterval:            subdomain.IntervalMonthly,
		RecurringPriceMinor:        29900,
		CurrencyCode:               "AED",
		MaxStaffUsers:              2,
		MaxBranches:                1,
		MaxStorageMB:               1024,
		MaxWhatsAppMessagesMonthly: 100,
		EffectiveFrom:              now.Add(-time.Hour),
		CurrentPeriodEnd:           now.Add(30 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateAgreement: %v", err)
	}

	adminHash, _ := hasher.Hash("SuperAdminPass123!")
	users.AddUser(authdomain.User{
		ID:              "99999999-9999-4999-8999-999999999999",
		Email:           "superadmin@tevvit.com",
		PasswordHash:    adminHash,
		FullName:        "Tevvit Super Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
		CreatedAt:       now,
		UpdatedAt:       now,
	})

	ownerHash, _ := hasher.Hash("OwnerPass123!")
	users.AddUser(authdomain.User{
		ID:           orgA.OwnerUserID,
		Email:        "owner@alpha.ae",
		PasswordHash: ownerHash,
		FullName:     "Alpha Owner",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	users.AddMembership(authdomain.Membership{
		ID:             "mem-a",
		UserID:         orgA.OwnerUserID,
		OrganizationID: orgA.ID,
		RoleKey:        authdomain.RoleOwner,
		Status:         authdomain.MembershipActive,
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	users.AddMembership(authdomain.Membership{
		ID:             "mem-b",
		UserID:         orgA.OwnerUserID,
		OrganizationID: orgB.ID,
		RoleKey:        authdomain.RoleOwner,
		Status:         authdomain.MembershipActive,
		CreatedAt:      now,
		UpdatedAt:      now,
	})

	router := NewRouterWithDeps(Dependencies{
		AuthService:        authSvc,
		TokenVerifier:      signer,
		OrgService:         orgSvc,
		SubService:         subSvc,
		CORSAllowedOrigins: []string{"http://localhost:3000", "http://localhost:3001", "http://localhost:3002"},
	})

	return router, users, orgRepo, subSvc, orgA.ID, orgB.ID
}

func loginHelper(t *testing.T, router http.Handler, email, password, audience, orgID string) (string, string) {
	t.Helper()
	payload := map[string]any{
		"email":    email,
		"password": password,
		"audience": audience,
	}
	if orgID != "" {
		payload["organization_id"] = orgID
	}
	b, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login(%s, %s) status = %d: %s", email, audience, rec.Code, rec.Body.String())
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.AccessToken, out.RefreshToken
}

func TestPhaseB_OrgSuspensionRevokesOrgSessionsAndBlocksActiveJWT(t *testing.T) {
	router, _, _, _, orgAID, orgBID := setupPhaseBTestRouter(t)

	adminToken, _ := loginHelper(t, router, "superadmin@tevvit.com", "SuperAdminPass123!", "platform_admin", "")
	ownerTokenA, ownerRefreshA := loginHelper(t, router, "owner@alpha.ae", "OwnerPass123!", "shop", orgAID)
	ownerTokenB, ownerRefreshB := loginHelper(t, router, "owner@alpha.ae", "OwnerPass123!", "shop", orgBID)

	// 1. Before suspension, Org A token accesses /api/v1/customers -> 200.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/customers", nil)
	req.Header.Set("Authorization", "Bearer "+ownerTokenA)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("pre-suspend GET /customers status = %d, want 200", rec.Code)
	}

	// 2. Super Admin suspends Org A with a reason.
	suspReq := httptest.NewRequest(http.MethodPost, "/api/v1/platform/organizations/"+orgAID+"/suspend", bytes.NewBufferString(`{"reason":"Non-payment of invoice"}`))
	suspReq.Header.Set("Authorization", "Bearer "+adminToken)
	suspRec := httptest.NewRecorder()
	router.ServeHTTP(suspRec, suspReq)
	if suspRec.Code != http.StatusOK {
		t.Fatalf("suspend org status = %d: %s", suspRec.Code, suspRec.Body.String())
	}

	// 3. Org A's existing JWT is IMMEDIATELY rejected (401 SESSION_REVOKED or 403 ORGANIZATION_SUSPENDED).
	reqAfter := httptest.NewRequest(http.MethodGet, "/api/v1/customers", nil)
	reqAfter.Header.Set("Authorization", "Bearer "+ownerTokenA)
	recAfter := httptest.NewRecorder()
	router.ServeHTTP(recAfter, reqAfter)
	if recAfter.Code != http.StatusUnauthorized && recAfter.Code != http.StatusForbidden {
		t.Fatalf("post-suspend GET /customers with Org A token status = %d, want 401/403", recAfter.Code)
	}

	// 4. Org A refresh token is revoked.
	refA := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", bytes.NewBufferString(`{"refresh_token":"`+ownerRefreshA+`"}`))
	refARec := httptest.NewRecorder()
	router.ServeHTTP(refARec, refA)
	if refARec.Code != http.StatusUnauthorized {
		t.Fatalf("post-suspend refresh Org A status = %d, want 401", refARec.Code)
	}

	// 5. Login into suspended Org A is rejected with 403 ORGANIZATION_SUSPENDED.
	loginSuspended := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"owner@alpha.ae","password":"OwnerPass123!","audience":"shop","organization_id":"`+orgAID+`"}`))
	loginSuspendedRec := httptest.NewRecorder()
	router.ServeHTTP(loginSuspendedRec, loginSuspended)
	if loginSuspendedRec.Code != http.StatusForbidden || !strings.Contains(loginSuspendedRec.Body.String(), "ORGANIZATION_SUSPENDED") {
		t.Fatalf("login to suspended org = %d: %s, want 403 ORGANIZATION_SUSPENDED", loginSuspendedRec.Code, loginSuspendedRec.Body.String())
	}

	// 6. Multi-org isolation: Org B's session & refresh token MUST STILL WORK!
	reqB := httptest.NewRequest(http.MethodGet, "/api/v1/customers", nil)
	reqB.Header.Set("Authorization", "Bearer "+ownerTokenB)
	recB := httptest.NewRecorder()
	router.ServeHTTP(recB, reqB)
	if recB.Code != http.StatusOK {
		t.Fatalf("Org B token after Org A suspend status = %d, want 200 (multi-org session must be preserved)", recB.Code)
	}
	refB := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", bytes.NewBufferString(`{"refresh_token":"`+ownerRefreshB+`"}`))
	refBRec := httptest.NewRecorder()
	router.ServeHTTP(refBRec, refB)
	if refBRec.Code != http.StatusOK {
		t.Fatalf("Org B refresh after Org A suspend status = %d, want 200", refBRec.Code)
	}

	// 7. Super Admin reactivates Org A -> login works again!
	reactReq := httptest.NewRequest(http.MethodPost, "/api/v1/platform/organizations/"+orgAID+"/reactivate", nil)
	reactReq.Header.Set("Authorization", "Bearer "+adminToken)
	reactRec := httptest.NewRecorder()
	router.ServeHTTP(reactRec, reactReq)
	if reactRec.Code != http.StatusOK {
		t.Fatalf("reactivate org status = %d: %s", reactRec.Code, reactRec.Body.String())
	}

	_, _ = loginHelper(t, router, "owner@alpha.ae", "OwnerPass123!", "shop", orgAID)
}

func TestPhaseB_PlatformOrgDetailLifecycleAndResetOwnerPassword(t *testing.T) {
	router, _, _, _, orgAID, _ := setupPhaseBTestRouter(t)
	adminToken, _ := loginHelper(t, router, "superadmin@tevvit.com", "SuperAdminPass123!", "platform_admin", "")

	// 1. PATCH /api/v1/platform/organizations/{id}
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/platform/organizations/"+orgAID, bytes.NewBufferString(`{"business_name":"Alpha Repair Pro","trade_name":"Alpha Pro LLC","contact_phone":"+971501234567"}`))
	patchReq.Header.Set("Authorization", "Bearer "+adminToken)
	patchRec := httptest.NewRecorder()
	router.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH org status = %d: %s", patchRec.Code, patchRec.Body.String())
	}

	// 2. POST /api/v1/platform/organizations/{id}/reset-owner-password
	resetReq := httptest.NewRequest(http.MethodPost, "/api/v1/platform/organizations/"+orgAID+"/reset-owner-password", nil)
	resetReq.Header.Set("Authorization", "Bearer "+adminToken)
	resetRec := httptest.NewRecorder()
	router.ServeHTTP(resetRec, resetReq)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset-owner-password status = %d: %s", resetRec.Code, resetRec.Body.String())
	}
	var resetResp struct {
		TemporaryPassword  string `json:"temporary_password"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	_ = json.Unmarshal(resetRec.Body.Bytes(), &resetResp)
	if len(resetResp.TemporaryPassword) < 12 || !resetResp.MustChangePassword {
		t.Fatalf("unexpected reset-owner-password response: %+v", resetResp)
	}

	// Owner can login with the generated temporary password.
	_, _ = loginHelper(t, router, "owner@alpha.ae", resetResp.TemporaryPassword, "shop", orgAID)

	// 3. GET /api/v1/platform/organizations/{id} returns full detail workspace including recent audit logs!
	detailReq := httptest.NewRequest(http.MethodGet, "/api/v1/platform/organizations/"+orgAID, nil)
	detailReq.Header.Set("Authorization", "Bearer "+adminToken)
	detailRec := httptest.NewRecorder()
	router.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET org detail status = %d: %s", detailRec.Code, detailRec.Body.String())
	}
	var detail struct {
		Organization struct {
			BusinessName string `json:"business_name"`
			TradeName    string `json:"trade_name"`
		} `json:"organization"`
		Owner           map[string]any   `json:"owner"`
		Staff           []map[string]any `json:"staff"`
		RecentAuditLogs []map[string]any `json:"recent_audit_logs"`
	}
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detail)
	if detail.Organization.BusinessName != "Alpha Repair Pro" || detail.Organization.TradeName != "Alpha Pro LLC" {
		t.Fatalf("unexpected org detail: %+v", detail.Organization)
	}
	if detail.Owner == nil || len(detail.Staff) == 0 || len(detail.RecentAuditLogs) < 2 {
		t.Fatalf("expected owner, staff, and >=2 audit logs in detail workspace; got owner=%v staff=%d logs=%d",
			detail.Owner != nil, len(detail.Staff), len(detail.RecentAuditLogs))
	}

	// 4. POST /api/v1/platform/organizations/{id}/retry-provisioning (idempotent on READY)
	retryReq := httptest.NewRequest(http.MethodPost, "/api/v1/platform/organizations/"+orgAID+"/retry-provisioning", nil)
	retryReq.Header.Set("Authorization", "Bearer "+adminToken)
	retryRec := httptest.NewRecorder()
	router.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusOK {
		t.Fatalf("retry-provisioning status = %d: %s", retryRec.Code, retryRec.Body.String())
	}
}

func TestPhaseB_StaffManagementCRUDQuotaAndProtection(t *testing.T) {
	router, _, _, _, orgAID, _ := setupPhaseBTestRouter(t)
	ownerToken, _ := loginHelper(t, router, "owner@alpha.ae", "OwnerPass123!", "shop", orgAID)

	// 1. GET /api/v1/organization/staff -> 200 with owner listed (fixes live 404).
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/organization/staff", nil)
	listReq.Header.Set("Authorization", "Bearer "+ownerToken)
	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /organization/staff status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if listResp.Total != 1 {
		t.Fatalf("expected 1 initial staff (owner), got %d", listResp.Total)
	}

	// 2. POST /api/v1/organization/staff -> creates technician (reaches max_staff_users=2).
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/organization/staff", bytes.NewBufferString(`{"email":"tech@alpha.ae","full_name":"Sam Tech","role_key":"technician","password":"TechPassword123"}`))
	createReq.Header.Set("Authorization", "Bearer "+ownerToken)
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /organization/staff status = %d: %s", createRec.Code, createRec.Body.String())
	}
	var createdStaff struct {
		UserID             string `json:"user_id"`
		RoleKey            string `json:"role_key"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &createdStaff)
	if createdStaff.RoleKey != "TECHNICIAN" || !createdStaff.MustChangePassword {
		t.Fatalf("unexpected created staff: %+v", createdStaff)
	}

	// 3. Second staff creation hits max_staff_users=2 -> 403 STAFF_LIMIT_REACHED.
	quotaReq := httptest.NewRequest(http.MethodPost, "/api/v1/organization/staff", bytes.NewBufferString(`{"email":"rec@alpha.ae","full_name":"Rina Desk","role_key":"receptionist","password":"DeskPassword123"}`))
	quotaReq.Header.Set("Authorization", "Bearer "+ownerToken)
	quotaRec := httptest.NewRecorder()
	router.ServeHTTP(quotaRec, quotaReq)
	if quotaRec.Code != http.StatusForbidden || !strings.Contains(quotaRec.Body.String(), "STAFF_LIMIT_REACHED") {
		t.Fatalf("quota exceeded status = %d: %s, want 403 STAFF_LIMIT_REACHED", quotaRec.Code, quotaRec.Body.String())
	}

	// 4. PATCH /api/v1/organization/staff/{user_id} promotes technician to MANAGER.
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/organization/staff/"+createdStaff.UserID, bytes.NewBufferString(`{"full_name":"Sam Lead","role_key":"manager"}`))
	patchReq.Header.Set("Authorization", "Bearer "+ownerToken)
	patchRec := httptest.NewRecorder()
	router.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH staff status = %d: %s", patchRec.Code, patchRec.Body.String())
	}

	// 5. Cannot demote last active OWNER -> 409 LAST_OWNER_PROTECTED.
	demoteOwnerReq := httptest.NewRequest(http.MethodPatch, "/api/v1/organization/staff/22222222-2222-4222-8222-222222222222", bytes.NewBufferString(`{"role_key":"manager"}`))
	demoteOwnerReq.Header.Set("Authorization", "Bearer "+ownerToken)
	demoteOwnerRec := httptest.NewRecorder()
	router.ServeHTTP(demoteOwnerRec, demoteOwnerReq)
	if demoteOwnerRec.Code != http.StatusConflict || !strings.Contains(demoteOwnerRec.Body.String(), "LAST_OWNER_PROTECTED") {
		t.Fatalf("demote last owner = %d: %s, want 409 LAST_OWNER_PROTECTED", demoteOwnerRec.Code, demoteOwnerRec.Body.String())
	}

	// 6. Cannot deactivate self -> 400 CANNOT_DEACTIVATE_SELF.
	selfDeactReq := httptest.NewRequest(http.MethodPost, "/api/v1/organization/staff/22222222-2222-4222-8222-222222222222/deactivate", nil)
	selfDeactReq.Header.Set("Authorization", "Bearer "+ownerToken)
	selfDeactRec := httptest.NewRecorder()
	router.ServeHTTP(selfDeactRec, selfDeactReq)
	if selfDeactRec.Code != http.StatusBadRequest || !strings.Contains(selfDeactRec.Body.String(), "CANNOT_DEACTIVATE_SELF") {
		t.Fatalf("self deactivate = %d: %s, want 400 CANNOT_DEACTIVATE_SELF", selfDeactRec.Code, selfDeactRec.Body.String())
	}

	// 7. Deactivate staff member -> status=INACTIVE, then reactivate -> status=ACTIVE.
	deactReq := httptest.NewRequest(http.MethodPost, "/api/v1/organization/staff/"+createdStaff.UserID+"/deactivate", nil)
	deactReq.Header.Set("Authorization", "Bearer "+ownerToken)
	deactRec := httptest.NewRecorder()
	router.ServeHTTP(deactRec, deactReq)
	if deactRec.Code != http.StatusOK || !strings.Contains(deactRec.Body.String(), `"INACTIVE"`) {
		t.Fatalf("deactivate staff = %d: %s, want 200 INACTIVE", deactRec.Code, deactRec.Body.String())
	}

	reactReq := httptest.NewRequest(http.MethodPost, "/api/v1/organization/staff/"+createdStaff.UserID+"/reactivate", nil)
	reactReq.Header.Set("Authorization", "Bearer "+ownerToken)
	reactRec := httptest.NewRecorder()
	router.ServeHTTP(reactRec, reactReq)
	if reactRec.Code != http.StatusOK || !strings.Contains(reactRec.Body.String(), `"ACTIVE"`) {
		t.Fatalf("reactivate staff = %d: %s, want 200 ACTIVE", reactRec.Code, reactRec.Body.String())
	}
}

func TestPhaseB_CustomerEditAndCORSHeader(t *testing.T) {
	router, _, _, _, orgAID, _ := setupPhaseBTestRouter(t)

	// 1. CORS preflight allows X-Tevvit-App header.
	corsReq := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	corsReq.Header.Set("Origin", "http://localhost:3001")
	corsRec := httptest.NewRecorder()
	router.ServeHTTP(corsRec, corsReq)
	if !strings.Contains(corsRec.Header().Get("Access-Control-Allow-Headers"), "X-Tevvit-App") {
		t.Fatalf("expected X-Tevvit-App in Access-Control-Allow-Headers, got %q", corsRec.Header().Get("Access-Control-Allow-Headers"))
	}

	// 2. Customer create + PATCH edit + duplicate phone 409 CUSTOMER_PHONE_EXISTS.
	ownerToken, _ := loginHelper(t, router, "owner@alpha.ae", "OwnerPass123!", "shop", orgAID)

	c1Req := httptest.NewRequest(http.MethodPost, "/api/v1/customers", bytes.NewBufferString(`{"full_name":"Ali Hassan","phone":"+971501112222"}`))
	c1Req.Header.Set("Authorization", "Bearer "+ownerToken)
	c1Rec := httptest.NewRecorder()
	router.ServeHTTP(c1Rec, c1Req)
	if c1Rec.Code != http.StatusCreated {
		t.Fatalf("create c1 = %d: %s", c1Rec.Code, c1Rec.Body.String())
	}
	var c1 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(c1Rec.Body.Bytes(), &c1)

	c2Req := httptest.NewRequest(http.MethodPost, "/api/v1/customers", bytes.NewBufferString(`{"full_name":"Nadia Omar","phone":"+971503334444"}`))
	c2Req.Header.Set("Authorization", "Bearer "+ownerToken)
	c2Rec := httptest.NewRecorder()
	router.ServeHTTP(c2Rec, c2Req)
	if c2Rec.Code != http.StatusCreated {
		t.Fatalf("create c2 = %d: %s", c2Rec.Code, c2Rec.Body.String())
	}

	// Valid edit
	editReq := httptest.NewRequest(http.MethodPatch, "/api/v1/customers/"+c1.ID, bytes.NewBufferString(`{"full_name":"Ali Hassan Updated","notes":"VIP customer"}`))
	editReq.Header.Set("Authorization", "Bearer "+ownerToken)
	editRec := httptest.NewRecorder()
	router.ServeHTTP(editRec, editReq)
	if editRec.Code != http.StatusOK || !strings.Contains(editRec.Body.String(), "Ali Hassan Updated") {
		t.Fatalf("PATCH customer = %d: %s", editRec.Code, editRec.Body.String())
	}

	// Duplicate phone conflict
	dupReq := httptest.NewRequest(http.MethodPatch, "/api/v1/customers/"+c1.ID, bytes.NewBufferString(`{"phone":"+971503334444"}`))
	dupReq.Header.Set("Authorization", "Bearer "+ownerToken)
	dupRec := httptest.NewRecorder()
	router.ServeHTTP(dupRec, dupReq)
	if dupRec.Code != http.StatusConflict || !strings.Contains(dupRec.Body.String(), "CUSTOMER_PHONE_EXISTS") {
		t.Fatalf("duplicate phone PATCH = %d: %s, want 409 CUSTOMER_PHONE_EXISTS", dupRec.Code, dupRec.Body.String())
	}
}
