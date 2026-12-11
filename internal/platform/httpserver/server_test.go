package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
)

type stubChecker struct {
	err error
}

func (s stubChecker) CheckReadiness(_ context.Context) error {
	return s.err
}

func TestHealthzAndReadyz(t *testing.T) {
	router := NewRouter(nil, stubChecker{err: nil})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing X-Content-Type-Options security header")
	}

	reqReady := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	recReady := httptest.NewRecorder()
	router.ServeHTTP(recReady, reqReady)
	if recReady.Code != http.StatusOK {
		t.Fatalf("GET /readyz status = %d, want 200", recReady.Code)
	}

	// Unhealthy dependency must return 503
	unhealthyRouter := NewRouter(nil, stubChecker{err: errors.New("db down")})
	recFail := httptest.NewRecorder()
	unhealthyRouter.ServeHTTP(recFail, reqReady)
	if recFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz when degraded status = %d, want 503", recFail.Code)
	}
}

func TestAppConfigEndpoint(t *testing.T) {
	router := NewRouter(nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/app-config?platform=android", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/app-config status = %d, want 200", rec.Code)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if body["platform"] != "android" {
		t.Errorf("got platform=%v, want android", body["platform"])
	}

	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/app-config?platform=unknown", nil)
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid platform, got %d", badRec.Code)
	}
}

func TestAuthenticatedProductTourRoutes(t *testing.T) {
	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("router-test-secret-key-at-least-32-chars", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}

	users := authapp.NewInMemoryUserRepository()
	pwHash, _ := hasher.Hash("TourPass!123")
	users.AddUser(authdomain.User{
		ID:           "user-tour-1",
		Email:        "tour@shop.test",
		PasswordHash: pwHash,
		FullName:     "Tour User",
		IsActive:     true,
	})
	users.AddMembership(authdomain.Membership{
		ID:             "mem-tour-1",
		UserID:         "user-tour-1",
		OrganizationID: "org-tour-1",
		RoleKey:        authdomain.RoleOwner,
		Status:         authdomain.MembershipActive,
	})

	authSvc := authapp.NewService(users, authapp.NewInMemorySessionRepository(), hasher, signer, 7*24*time.Hour)
	router := NewRouterWithDeps(Dependencies{
		AuthService:   authSvc,
		TokenVerifier: signer,
		RefreshTTL:    7 * 24 * time.Hour,
	})

	// 1. Unauthenticated request to product-tours MUST fail with 401
	unauthRec := httptest.NewRecorder()
	router.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/api/v1/product-tours/progress", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/v1/product-tours/progress = %d, want 401", unauthRec.Code)
	}

	// 2. Login and obtain Bearer token
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		bytes.NewBufferString(`{"email":"tour@shop.test","password":"TourPass!123"}`)))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200; body=%s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginResp)

	// 3. Authenticated PUT saves tour progress scoped to user-tour-1 + org-tour-1
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/product-tours/shop.introduction/progress",
		bytes.NewBufferString(`{"app_id":"shop_web","tour_version":1,"status":"COMPLETED","last_completed_step_id":"dashboard.overview"}`))
	putReq.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
	putRec := httptest.NewRecorder()
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT product tour status = %d, want 200; body=%s", putRec.Code, putRec.Body.String())
	}

	// 4. Authenticated GET returns saved tour progress
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/product-tours/progress?app_id=shop_web", nil)
	getReq.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET product tour status = %d, want 200; body=%s", getRec.Code, getRec.Body.String())
	}
	var progressResp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &progressResp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(progressResp.Items) != 1 {
		t.Fatalf("expected 1 tour progress item, got %d", len(progressResp.Items))
	}
	if progressResp.Items[0]["organization_id"] != "org-tour-1" || progressResp.Items[0]["user_id"] != "user-tour-1" {
		t.Fatalf("unexpected tour scope: %+v", progressResp.Items[0])
	}
}

type testMembershipDir struct {
	users *authapp.InMemoryUserRepository
}

func (d testMembershipDir) ListActiveMemberships(ctx context.Context, userID string) ([]orgapp.UserMembership, error) {
	mems, err := d.users.ListActiveMemberships(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]orgapp.UserMembership, 0, len(mems))
	for _, m := range mems {
		out = append(out, orgapp.UserMembership{
			OrganizationID: m.OrganizationID,
			RoleKey:        string(m.RoleKey),
		})
	}
	return out, nil
}

func TestOrganizationsBrandingSubscriptionsAndRBAC(t *testing.T) {
	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("org-sub-router-test-secret-key-32-bytes", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}

	users := authapp.NewInMemoryUserRepository()
	pwHash, _ := hasher.Hash("StrongPass!123")

	// Seed Platform Super Admin
	users.AddUser(authdomain.User{
		ID:              "platform-admin-1",
		Email:           "admin@tevvit.com",
		PasswordHash:    pwHash,
		FullName:        "Tevvit Super Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
	})

	subSvc := subapp.NewService(subapp.NewInMemorySubscriptionRepository())
	orgSvc := orgapp.NewService(
		orgapp.NewInMemoryOrganizationRepository(),
		orgapp.WithSubscriptionService(subSvc),
		orgapp.WithMembershipDirectory(testMembershipDir{users: users}),
	)

	authSvc := authapp.NewService(users, authapp.NewInMemorySessionRepository(), hasher, signer, 7*24*time.Hour)
	router := NewRouterWithDeps(Dependencies{
		AuthService:   authSvc,
		TokenVerifier: signer,
		RefreshTTL:    7 * 24 * time.Hour,
		OrgService:    orgSvc,
		SubService:    subSvc,
	})

	login := func(email, audience string) string {
		t.Helper()
		payload := map[string]string{"email": email, "password": "StrongPass!123"}
		if audience != "" {
			payload["audience"] = audience
		}
		raw, _ := json.Marshal(payload)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(raw)))
		if rec.Code != http.StatusOK {
			t.Fatalf("login(%s, %s) status = %d, want 200; body=%s", email, audience, rec.Code, rec.Body.String())
		}
		var out struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.AccessToken
	}

	adminToken := login("admin@tevvit.com", "platform_admin")

	// 1. PLATFORM_ADMIN onboards a new organization with custom negotiated subscription
	onboardBody := `{
		"business_name": "Al Madina Electronics",
		"slug": "al-madina-electronics",
		"country_code": "AE",
		"currency": "AED",
		"timezone": "Asia/Dubai",
		"locale": "en-AE",
		"reference_prefix": "AME",
		"owner_email": "owner@almadina.ae",
		"owner_full_name": "Ahmed Al Mansoori",
		"primary_color": "#0F766E",
		"secondary_color": "#14B8A6",
		"initial_subscription": {
			"plan_name": "Custom UAE Launch",
			"status": "ACTIVE",
			"billing_cycle": "MONTHLY",
			"price": {"amount_minor": 49900, "currency": "AED"},
			"setup_fee_minor": 15000,
			"starts_at": "2026-01-01T00:00:00Z",
			"ends_at": "2099-01-01T00:00:00Z",
			"grace_period_days": 7,
			"entitlements": {"custom_branding": true, "whatsapp_automation": true},
			"usage_limits": {"max_staff_users": 15, "max_branches": 2, "max_storage_mb": 4096, "max_whatsapp_messages_monthly": 1500}
		}
	}`
	onboardReq := httptest.NewRequest(http.MethodPost, "/api/v1/platform/organizations", bytes.NewBufferString(onboardBody))
	onboardReq.Header.Set("Authorization", "Bearer "+adminToken)
	onboardRec := httptest.NewRecorder()
	router.ServeHTTP(onboardRec, onboardReq)
	if onboardRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/platform/organizations = %d, want 201; body=%s", onboardRec.Code, onboardRec.Body.String())
	}
	var onboarded struct {
		ID                       string `json:"id"`
		Status                   string `json:"status"`
		ProvisioningStatus       string `json:"provisioning_status"`
		ActiveSubscriptionStatus string `json:"active_subscription_status"`
	}
	if err := json.Unmarshal(onboardRec.Body.Bytes(), &onboarded); err != nil {
		t.Fatalf("decode onboard response: %v", err)
	}
	if onboarded.ID == "" || onboarded.Status != "ACTIVE" || onboarded.ProvisioningStatus != "READY" || onboarded.ActiveSubscriptionStatus != "ACTIVE" {
		t.Fatalf("unexpected onboarded org: %+v", onboarded)
	}

	// 2. PLATFORM_ADMIN lists organizations and creates a v2 custom subscription agreement
	listOrgReq := httptest.NewRequest(http.MethodGet, "/api/v1/platform/organizations?q=madina", nil)
	listOrgReq.Header.Set("Authorization", "Bearer "+adminToken)
	listOrgRec := httptest.NewRecorder()
	router.ServeHTTP(listOrgRec, listOrgReq)
	if listOrgRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/platform/organizations = %d, want 200", listOrgRec.Code)
	}

	createSubBody := `{
		"plan_name": "Custom UAE Growth",
		"status": "ACTIVE",
		"billing_cycle": "ANNUAL",
		"price": {"amount_minor": 499000, "currency": "AED"},
		"starts_at": "2026-01-01T00:00:00Z",
		"ends_at": "2099-12-31T00:00:00Z",
		"grace_period_days": 14,
		"entitlements": {"custom_branding": true, "whatsapp_automation": true, "exports": true},
		"usage_limits": {"max_staff_users": 30, "max_branches": 5}
	}`
	createSubReq := httptest.NewRequest(http.MethodPost, "/api/v1/platform/organizations/"+onboarded.ID+"/subscriptions", bytes.NewBufferString(createSubBody))
	createSubReq.Header.Set("Authorization", "Bearer "+adminToken)
	createSubRec := httptest.NewRecorder()
	router.ServeHTTP(createSubRec, createSubReq)
	if createSubRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/platform/organizations/{id}/subscriptions = %d, want 201; body=%s", createSubRec.Code, createSubRec.Body.String())
	}
	var createdSub struct {
		Version int `json:"version"`
	}
	_ = json.Unmarshal(createSubRec.Body.Bytes(), &createdSub)
	if createdSub.Version != 2 {
		t.Fatalf("expected subscription version 2, got %d", createdSub.Version)
	}

	listSubReq := httptest.NewRequest(http.MethodGet, "/api/v1/platform/organizations/"+onboarded.ID+"/subscriptions", nil)
	listSubReq.Header.Set("Authorization", "Bearer "+adminToken)
	listSubRec := httptest.NewRecorder()
	router.ServeHTTP(listSubRec, listSubReq)
	if listSubRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/platform/organizations/{id}/subscriptions = %d, want 200", listSubRec.Code)
	}

	// Register shop users (OWNER, TECHNICIAN, RECEPTIONIST) for the onboarded org
	for _, u := range []struct {
		id   string
		mail string
		role authdomain.RoleKey
	}{
		{"owner-1", "owner@almadina.ae", authdomain.RoleOwner},
		{"tech-1", "tech@almadina.ae", authdomain.RoleTechnician},
		{"recep-1", "recep@almadina.ae", authdomain.RoleReceptionist},
	} {
		users.AddUser(authdomain.User{
			ID:           u.id,
			Email:        u.mail,
			PasswordHash: pwHash,
			FullName:     u.id,
			IsActive:     true,
		})
		users.AddMembership(authdomain.Membership{
			ID:             "mem-" + u.id,
			UserID:         u.id,
			OrganizationID: onboarded.ID,
			RoleKey:        u.role,
			Status:         authdomain.MembershipActive,
		})
	}

	ownerToken := login("owner@almadina.ae", "shop")
	techToken := login("tech@almadina.ae", "shop")
	recepToken := login("recep@almadina.ae", "shop")

	// 3. OWNER CAN read /api/v1/me (with optional organization summary), /api/v1/organizations, /api/v1/organization, /api/v1/organization/entitlements
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+ownerToken)
	meRec := httptest.NewRecorder()
	router.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me = %d, want 200; body=%s", meRec.Code, meRec.Body.String())
	}
	var meBody map[string]any
	_ = json.Unmarshal(meRec.Body.Bytes(), &meBody)
	if meBody["user_id"] != "owner-1" || meBody["organization"] == nil {
		t.Fatalf("expected /api/v1/me with preserved user_id and organization bootstrap, got %+v", meBody)
	}

	orgsReq := httptest.NewRequest(http.MethodGet, "/api/v1/organizations", nil)
	orgsReq.Header.Set("Authorization", "Bearer "+ownerToken)
	orgsRec := httptest.NewRecorder()
	router.ServeHTTP(orgsRec, orgsReq)
	if orgsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/organizations = %d, want 200", orgsRec.Code)
	}

	entReq := httptest.NewRequest(http.MethodGet, "/api/v1/organization/entitlements", nil)
	entReq.Header.Set("Authorization", "Bearer "+ownerToken)
	entRec := httptest.NewRecorder()
	router.ServeHTTP(entRec, entReq)
	if entRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/organization/entitlements = %d, want 200; body=%s", entRec.Code, entRec.Body.String())
	}
	var entBody struct {
		SubscriptionStatus string          `json:"subscription_status"`
		ReadOnlyMode       bool            `json:"read_only_mode"`
		Features           map[string]bool `json:"features"`
	}
	_ = json.Unmarshal(entRec.Body.Bytes(), &entBody)
	if entBody.SubscriptionStatus != "ACTIVE" || entBody.ReadOnlyMode || !entBody.Features["whatsapp_automation"] {
		t.Fatalf("unexpected entitlements response: %+v", entBody)
	}

	// 4. OWNER CAN update branding via PATCH /api/v1/organization (increments config_version)
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/organization",
		bytes.NewBufferString(`{"primary_color":"#1D4ED8","secondary_color":"#60A5FA","expected_config_version":1}`))
	patchReq.Header.Set("Authorization", "Bearer "+ownerToken)
	patchRec := httptest.NewRecorder()
	router.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("OWNER PATCH /api/v1/organization = %d, want 200; body=%s", patchRec.Code, patchRec.Body.String())
	}
	var updatedBranding struct {
		PrimaryColor  string `json:"primary_color"`
		ConfigVersion int    `json:"config_version"`
	}
	_ = json.Unmarshal(patchRec.Body.Bytes(), &updatedBranding)
	if updatedBranding.PrimaryColor != "#1D4ED8" || updatedBranding.ConfigVersion != 2 {
		t.Fatalf("unexpected updated branding: %+v", updatedBranding)
	}

	// 5. OWNER CANNOT modify subscription pricing, limits, or entitlements via PATCH /api/v1/organization
	for _, forbiddenPayload := range []string{
		`{"primary_color":"#1D4ED8","recurring_price_minor":0}`,
		`{"entitlements":{"whatsapp_automation":true}}`,
		`{"usage_limits":{"max_staff_users":999}}`,
		`{"plan_name":"Free Forever"}`,
	} {
		forbReq := httptest.NewRequest(http.MethodPatch, "/api/v1/organization", bytes.NewBufferString(forbiddenPayload))
		forbReq.Header.Set("Authorization", "Bearer "+ownerToken)
		forbRec := httptest.NewRecorder()
		router.ServeHTTP(forbRec, forbReq)
		if forbRec.Code != http.StatusForbidden {
			t.Fatalf("PATCH with forbidden payload %s = %d, want 403; body=%s", forbiddenPayload, forbRec.Code, forbRec.Body.String())
		}
	}

	// 6. OWNER CANNOT access /api/v1/platform/organizations (403 audience mismatch)
	platReq := httptest.NewRequest(http.MethodGet, "/api/v1/platform/organizations", nil)
	platReq.Header.Set("Authorization", "Bearer "+ownerToken)
	platRec := httptest.NewRecorder()
	router.ServeHTTP(platRec, platReq)
	if platRec.Code != http.StatusForbidden {
		t.Fatalf("shop OWNER GET /api/v1/platform/organizations = %d, want 403", platRec.Code)
	}

	// 7. TECHNICIAN and RECEPTIONIST CANNOT update branding (403 RBAC)
	for _, tc := range []struct {
		role  string
		token string
	}{
		{"TECHNICIAN", techToken},
		{"RECEPTIONIST", recepToken},
	} {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/organization", bytes.NewBufferString(`{"primary_color":"#111827"}`))
		req.Header.Set("Authorization", "Bearer "+tc.token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s PATCH /api/v1/organization = %d, want 403; body=%s", tc.role, rec.Code, rec.Body.String())
		}
	}
}

func TestCustomersServiceCategoriesWorkOrdersE2E(t *testing.T) {
	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("wo-e2e-router-test-secret-key-32-bytes!!", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}

	users := authapp.NewInMemoryUserRepository()
	pwHash, _ := hasher.Hash("StrongPass!123")
	users.AddUser(authdomain.User{
		ID:              "platform-admin-e2e",
		Email:           "admin@tevvit.com",
		PasswordHash:    pwHash,
		FullName:        "Platform Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
	})

	subSvc := subapp.NewService(subapp.NewInMemorySubscriptionRepository())
	orgSvc := orgapp.NewService(
		orgapp.NewInMemoryOrganizationRepository(),
		orgapp.WithSubscriptionService(subSvc),
		orgapp.WithMembershipDirectory(testMembershipDir{users: users}),
	)
	authSvc := authapp.NewService(users, authapp.NewInMemorySessionRepository(), hasher, signer, 7*24*time.Hour)

	router := NewRouterWithDeps(Dependencies{
		AuthService:   authSvc,
		TokenVerifier: signer,
		RefreshTTL:    7 * 24 * time.Hour,
		OrgService:    orgSvc,
		SubService:    subSvc,
	})

	login := func(email, audience string) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{
			"email":    email,
			"password": "StrongPass!123",
			"audience": audience,
		})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(raw)))
		if rec.Code != http.StatusOK {
			t.Fatalf("login(%s) = %d; body=%s", email, rec.Code, rec.Body.String())
		}
		var out struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.AccessToken
	}

	adminToken := login("admin@tevvit.com", "platform_admin")

	onboardOrg := func(name, slug, prefix, subStatus string) string {
		t.Helper()
		payload := map[string]any{
			"business_name":    name,
			"slug":             slug,
			"country_code":     "AE",
			"currency":         "AED",
			"timezone":         "Asia/Dubai",
			"reference_prefix": prefix,
			"owner_email":      "owner@" + slug + ".ae",
			"owner_full_name":  name + " Owner",
			"initial_subscription": map[string]any{
				"plan_name":     "Custom UAE",
				"status":        subStatus,
				"billing_cycle": "MONTHLY",
				"price":         map[string]any{"amount_minor": 49900, "currency": "AED"},
				"starts_at":     "2026-01-01T00:00:00Z",
				"ends_at":       "2099-01-01T00:00:00Z",
			},
		}
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/platform/organizations", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+adminToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("onboard(%s) = %d; body=%s", slug, rec.Code, rec.Body.String())
		}
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.ID
	}

	orgAID := onboardOrg("Al Madina Electronics", "al-madina", "AME", "ACTIVE")
	orgBID := onboardOrg("Star Fix Appliances", "star-fix", "SFX", "ACTIVE")
	orgExpiredID := onboardOrg("Expired Shop", "expired-shop", "EXP", "EXPIRED")

	seedUser := func(id, email, orgID string, role authdomain.RoleKey) string {
		t.Helper()
		users.AddUser(authdomain.User{
			ID:           id,
			Email:        email,
			PasswordHash: pwHash,
			FullName:     id,
			IsActive:     true,
		})
		users.AddMembership(authdomain.Membership{
			ID:             "mem-" + id,
			UserID:         id,
			OrganizationID: orgID,
			RoleKey:        role,
			Status:         authdomain.MembershipActive,
		})
		return login(email, "shop")
	}

	ownerA := seedUser("owner-a", "owner@al-madina.ae", orgAID, authdomain.RoleOwner)
	recepA := seedUser("recep-a", "recep@al-madina.ae", orgAID, authdomain.RoleReceptionist)
	techA := seedUser("tech-a", "tech@al-madina.ae", orgAID, authdomain.RoleTechnician)
	ownerB := seedUser("owner-b", "owner@star-fix.ae", orgBID, authdomain.RoleOwner)
	ownerExpired := seedUser("owner-exp", "owner@expired-shop.ae", orgExpiredID, authdomain.RoleOwner)

	doReq := func(method, path, token, body, idemKey string) *httptest.ResponseRecorder {
		t.Helper()
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if idemKey != "" {
			r.Header.Set("Idempotency-Key", idemKey)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		return rec
	}

	// 1. Customer intake (Receptionist creates, Technician cannot create -> 403, invalid E.164 -> 400)
	if rec := doReq(http.MethodPost, "/api/v1/customers", techA, `{"full_name":"No Access","phone":"+971501112233"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("technician POST /api/v1/customers = %d, want 403", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/customers", recepA, `{"full_name":"Bad Phone","phone":"0501234567"}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid E.164 POST /api/v1/customers = %d, want 400", rec.Code)
	}

	custRec := doReq(http.MethodPost, "/api/v1/customers", recepA, `{"full_name":"Rashid Al Nuaimi","phone":"+971501234567","email":"rashid@example.ae","whatsapp_consent":true}`, "cust-idem-1")
	if custRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/customers = %d, want 201; body=%s", custRec.Code, custRec.Body.String())
	}
	var custResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(custRec.Body.Bytes(), &custResp)

	// 2. Service category creation (Owner creates, Receptionist cannot -> 403)
	if rec := doReq(http.MethodPost, "/api/v1/organization/service-categories", recepA, `{"name":"AC Units","code":"HVAC"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("receptionist POST service-categories = %d, want 403", rec.Code)
	}
	catRec := doReq(http.MethodPost, "/api/v1/organization/service-categories", ownerA, `{"name":"Home Appliances","code":"APPLIANCE"}`, "")
	if catRec.Code != http.StatusCreated {
		t.Fatalf("POST service-categories = %d, want 201; body=%s", catRec.Code, catRec.Body.String())
	}
	var catResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(catRec.Body.Bytes(), &catResp)

	// 3. Work order creation (Receptionist creates with Idempotency-Key -> 201 AME-000001; Technician cannot -> 403)
	woPayload := `{"customer_id":"` + custResp.ID + `","category_id":"` + catResp.ID + `","item_name":"Coffee Machine","brand":"Breville","reported_issue":"Grinder jammed"}`
	if rec := doReq(http.MethodPost, "/api/v1/work-orders", techA, woPayload, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("technician POST /api/v1/work-orders = %d, want 403", rec.Code)
	}
	woRec := doReq(http.MethodPost, "/api/v1/work-orders", recepA, woPayload, "wo-create-1")
	if woRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/work-orders = %d, want 201; body=%s", woRec.Code, woRec.Body.String())
	}
	var woResp struct {
		ID          string `json:"id"`
		ReferenceID string `json:"reference_id"`
		Status      string `json:"status"`
		Version     int    `json:"version"`
	}
	_ = json.Unmarshal(woRec.Body.Bytes(), &woResp)
	if woResp.ReferenceID != "AME-000001" || woResp.Status != "RECEIVED" || woResp.Version != 1 {
		t.Fatalf("unexpected created work order: %+v", woResp)
	}

	// Idempotent retry returns identical work order ID & reference
	woDupRec := doReq(http.MethodPost, "/api/v1/work-orders", recepA, woPayload, "wo-create-1")
	if woDupRec.Code != http.StatusCreated {
		t.Fatalf("idempotent POST /api/v1/work-orders = %d, want 201", woDupRec.Code)
	}
	var woDupResp struct {
		ID          string `json:"id"`
		ReferenceID string `json:"reference_id"`
	}
	_ = json.Unmarshal(woDupRec.Body.Bytes(), &woDupResp)
	if woDupResp.ID != woResp.ID || woDupResp.ReferenceID != "AME-000001" {
		t.Fatalf("idempotent retry mismatch: got %+v", woDupResp)
	}

	// 4. Explicit state transitions + RBAC + stale version 409 + invalid transition 409
	// Invalid transition: CLOSE directly from RECEIVED -> 409
	if rec := doReq(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", ownerA, `{"action":"CLOSE","expected_version":1}`, ""); rec.Code != http.StatusConflict {
		t.Fatalf("invalid transition RECEIVED->CLOSE = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}

	// Technician executes START_INSPECTION (v1 -> v2)
	tr1 := doReq(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", techA, `{"action":"START_INSPECTION","expected_version":1,"notes":"Opened chassis"}`, "")
	if tr1.Code != http.StatusOK {
		t.Fatalf("START_INSPECTION = %d, want 200; body=%s", tr1.Code, tr1.Body.String())
	}

	// Stale expected_version (1 when current is 2) -> 409 Conflict
	if rec := doReq(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", techA, `{"action":"SEND_QUOTATION","expected_version":1}`, ""); rec.Code != http.StatusConflict {
		t.Fatalf("stale version transition = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}

	// Technician CANNOT CANCEL -> 403 Forbidden
	if rec := doReq(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", techA, `{"action":"CANCEL","expected_version":2,"reason":"Customer left"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("technician CANCEL = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}

	// Complete lifecycle: SEND_QUOTATION (tech) -> APPROVE_QUOTATION (recep) -> START_SERVICE (tech) -> MARK_READY_FOR_COLLECTION (tech) -> DELIVER (recep) -> CLOSE (recep)
	transitions := []struct {
		token   string
		action  string
		version string
		want    string
	}{
		{techA, "SEND_QUOTATION", "2", "AWAITING_CUSTOMER_APPROVAL"},
		{recepA, "APPROVE_QUOTATION", "3", "APPROVED_WAITING_FOR_SERVICE"},
		{techA, "START_SERVICE", "4", "SERVICE_IN_PROGRESS"},
		{techA, "MARK_READY_FOR_COLLECTION", "5", "READY_FOR_COLLECTION"},
		{recepA, "DELIVER", "6", "DELIVERED"},
		{recepA, "CLOSE", "7", "CLOSED"},
	}
	for _, tr := range transitions {
		rec := doReq(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", tr.token,
			`{"action":"`+tr.action+`","expected_version":`+tr.version+`}`, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("transition %s = %d, want 200; body=%s", tr.action, rec.Code, rec.Body.String())
		}
		var out struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out.Status != tr.want {
			t.Fatalf("after %s status = %s, want %s", tr.action, out.Status, tr.want)
		}
	}

	// GET /api/v1/work-orders/{id} returns full WorkOrderDetail with customer, category, and 8 timeline entries
	detailRec := doReq(http.MethodGet, "/api/v1/work-orders/"+woResp.ID, ownerA, "", "")
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/work-orders/{id} = %d, want 200; body=%s", detailRec.Code, detailRec.Body.String())
	}
	var detail struct {
		Status   string         `json:"status"`
		Version  int            `json:"version"`
		Customer map[string]any `json:"customer"`
		Category map[string]any `json:"category"`
		Timeline []any          `json:"timeline"`
	}
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detail)
	if detail.Status != "CLOSED" || detail.Version != 8 || detail.Customer == nil || detail.Category == nil || len(detail.Timeline) != 8 {
		t.Fatalf("unexpected work order detail: status=%s v=%d cust=%v cat=%v timeline=%d",
			detail.Status, detail.Version, detail.Customer != nil, detail.Category != nil, len(detail.Timeline))
	}

	// 5. Cross-tenant isolation: Tenant B CANNOT access Tenant A's customer or work order (404)
	if rec := doReq(http.MethodGet, "/api/v1/customers/"+custResp.ID, ownerB, "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant GET customer = %d, want 404", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/v1/work-orders/"+woResp.ID, ownerB, "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant GET work order = %d, want 404", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", ownerB, `{"action":"CANCEL","expected_version":8,"reason":"hack"}`, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant transition work order = %d, want 404", rec.Code)
	}

	// 6. Expired subscription blocks writes (403) while permitting reads (200)
	if rec := doReq(http.MethodPost, "/api/v1/customers", ownerExpired, `{"full_name":"Blocked","phone":"+971509998877"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("expired org POST /api/v1/customers = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/v1/organization/service-categories", ownerExpired, `{"name":"Blocked","code":"BLK"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("expired org POST service-categories = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, "/api/v1/work-orders", ownerExpired, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("expired org GET /api/v1/work-orders = %d, want 200", rec.Code)
	}
}
