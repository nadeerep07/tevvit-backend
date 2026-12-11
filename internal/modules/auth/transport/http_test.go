package transport

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

type testEnv struct {
	svc    *application.Service
	signer *security.JWTSigner
	mux    *http.ServeMux
}

func setupAuthTransportTest(t *testing.T) *testEnv {
	t.Helper()
	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("test-http-transport-secret-key-32-chars", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}

	users := application.NewInMemoryUserRepository()
	sessions := application.NewInMemorySessionRepository()

	ownerHash, _ := hasher.Hash("OwnerPass!123")
	users.AddUser(domain.User{
		ID:           "user-owner",
		Email:        "owner@shop.test",
		PasswordHash: ownerHash,
		FullName:     "Shop Owner",
		IsActive:     true,
	})
	users.AddMembership(domain.Membership{
		ID:             "mem-owner",
		UserID:         "user-owner",
		OrganizationID: "org-1",
		RoleKey:        domain.RoleOwner,
		Status:         domain.MembershipActive,
	})

	techHash, _ := hasher.Hash("TechPass!123")
	users.AddUser(domain.User{
		ID:           "user-tech",
		Email:        "tech@shop.test",
		PasswordHash: techHash,
		FullName:     "Shop Technician",
		IsActive:     true,
	})
	users.AddMembership(domain.Membership{
		ID:             "mem-tech",
		UserID:         "user-tech",
		OrganizationID: "org-1",
		RoleKey:        domain.RoleTechnician,
		Status:         domain.MembershipActive,
	})

	adminHash, _ := hasher.Hash("AdminPass!123")
	users.AddUser(domain.User{
		ID:              "user-admin",
		Email:           "admin@tevvit.com",
		PasswordHash:    adminHash,
		FullName:        "Tevvit Super Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
	})

	svc := application.NewService(users, sessions, hasher, signer, 7*24*time.Hour)
	h := Handler{
		Service:      svc,
		CookieSecure: false,
		RefreshTTL:   7 * 24 * time.Hour,
	}

	authMW := Authenticate(signer, svc)
	csrfMW := RequireCSRF()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.Refresh)
	mux.Handle("POST /api/v1/auth/logout", authMW(csrfMW(http.HandlerFunc(h.Logout))))
	mux.Handle("POST /api/v1/auth/logout-all", authMW(csrfMW(http.HandlerFunc(h.LogoutAll))))
	mux.Handle("GET /api/v1/me", authMW(http.HandlerFunc(h.Me)))

	// Protected routes for testing RBAC & audience isolation
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("POST /api/v1/shop/branding", authMW(RequireAudience(domain.AudienceShop)(RequirePermission(domain.PermBrandingManage)(okHandler))))
	mux.Handle("POST /api/v1/platform/orgs", authMW(RequireAudience(domain.AudiencePlatformAdmin)(RequirePermission(domain.PermPlatformOrganizationsManage)(okHandler))))
	mux.Handle("POST /api/v1/csrf-protected", csrfMW(okHandler))

	return &testEnv{svc: svc, signer: signer, mux: mux}
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestHTTP_LoginCookiesRefreshAndMe(t *testing.T) {
	env := setupAuthTransportTest(t)

	// 1. Login as shop owner
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		bytes.NewBufferString(`{"email":"owner@shop.test","password":"OwnerPass!123"}`))
	loginRec := httptest.NewRecorder()
	env.mux.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/login status = %d, want 200; body=%s", loginRec.Code, loginRec.Body.String())
	}

	var loginBody struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		ExpiresInSeconds int    `json:"expires_in_seconds"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginBody); err != nil {
		t.Fatalf("invalid login JSON: %v", err)
	}
	if loginBody.AccessToken == "" || loginBody.RefreshToken == "" || loginBody.ExpiresInSeconds != 900 {
		t.Fatalf("unexpected login response: %+v", loginBody)
	}

	refreshCookie := findCookie(loginRec.Result().Cookies(), RefreshCookieName)
	csrfCookie := findCookie(loginRec.Result().Cookies(), CSRFCookieName)
	if refreshCookie == nil || !refreshCookie.HttpOnly || refreshCookie.Path != "/api/v1/auth" || refreshCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected refresh cookie: %+v", refreshCookie)
	}
	if csrfCookie == nil || csrfCookie.HttpOnly || csrfCookie.Value == "" {
		t.Fatalf("unexpected csrf cookie: %+v", csrfCookie)
	}

	// 2. GET /api/v1/me with Bearer token
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+loginBody.AccessToken)
	meRec := httptest.NewRecorder()
	env.mux.ServeHTTP(meRec, meReq)

	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me status = %d, want 200; body=%s", meRec.Code, meRec.Body.String())
	}
	var meBody map[string]any
	if err := json.Unmarshal(meRec.Body.Bytes(), &meBody); err != nil {
		t.Fatalf("invalid /me JSON: %v", err)
	}
	if meBody["user_id"] != "user-owner" || meBody["active_organization_id"] != "org-1" || meBody["role"] != "OWNER" {
		t.Fatalf("unexpected /me body: %+v", meBody)
	}

	// 3. Refresh via HttpOnly cookie + CSRF double-submit
	cookieRefreshReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	cookieRefreshReq.AddCookie(refreshCookie)
	cookieRefreshReq.AddCookie(csrfCookie)
	cookieRefreshReq.Header.Set(CSRFHeaderName, csrfCookie.Value)
	cookieRefreshRec := httptest.NewRecorder()
	env.mux.ServeHTTP(cookieRefreshRec, cookieRefreshReq)

	if cookieRefreshRec.Code != http.StatusOK {
		t.Fatalf("cookie refresh status = %d, want 200; body=%s", cookieRefreshRec.Code, cookieRefreshRec.Body.String())
	}

	// 4. Refresh via JSON body (mobile client, new login)
	mobileLoginRec := httptest.NewRecorder()
	env.mux.ServeHTTP(mobileLoginRec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		bytes.NewBufferString(`{"email":"owner@shop.test","password":"OwnerPass!123","client_type":"mobile"}`)))
	var mobileLogin struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(mobileLoginRec.Body.Bytes(), &mobileLogin)

	bodyRefreshReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh",
		bytes.NewBufferString(`{"refresh_token":"`+mobileLogin.RefreshToken+`"}`))
	bodyRefreshRec := httptest.NewRecorder()
	env.mux.ServeHTTP(bodyRefreshRec, bodyRefreshReq)
	if bodyRefreshRec.Code != http.StatusOK {
		t.Fatalf("JSON body refresh status = %d, want 200; body=%s", bodyRefreshRec.Code, bodyRefreshRec.Body.String())
	}

	// 5. Logout revokes session -> subsequent /me with old access token returns 401
	var rotatedMobile struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(bodyRefreshRec.Body.Bytes(), &rotatedMobile)

	logoutReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+rotatedMobile.AccessToken)
	logoutRec := httptest.NewRecorder()
	env.mux.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("POST /api/v1/auth/logout status = %d, want 204", logoutRec.Code)
	}

	meAfterLogout := httptest.NewRecorder()
	meAfterReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meAfterReq.Header.Set("Authorization", "Bearer "+rotatedMobile.AccessToken)
	env.mux.ServeHTTP(meAfterLogout, meAfterReq)
	if meAfterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/me after logout status = %d, want 401", meAfterLogout.Code)
	}
}

func TestHTTP_CSRFProtection(t *testing.T) {
	env := setupAuthTransportTest(t)

	// 1. Unsafe POST with no Bearer and no CSRF cookie/header -> 403 CSRF_INVALID
	reqMissing := httptest.NewRequest(http.MethodPost, "/api/v1/csrf-protected", nil)
	recMissing := httptest.NewRecorder()
	env.mux.ServeHTTP(recMissing, reqMissing)
	if recMissing.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d, want 403", recMissing.Code)
	}

	// 2. Unsafe POST with mismatched CSRF cookie & header -> 403
	reqMismatch := httptest.NewRequest(http.MethodPost, "/api/v1/csrf-protected", nil)
	reqMismatch.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "token-a"})
	reqMismatch.Header.Set(CSRFHeaderName, "token-b")
	recMismatch := httptest.NewRecorder()
	env.mux.ServeHTTP(recMismatch, reqMismatch)
	if recMismatch.Code != http.StatusForbidden {
		t.Fatalf("mismatched CSRF status = %d, want 403", recMismatch.Code)
	}

	// 3. Unsafe POST with matching double-submit CSRF -> 200
	reqValid := httptest.NewRequest(http.MethodPost, "/api/v1/csrf-protected", nil)
	reqValid.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "matching-token"})
	reqValid.Header.Set(CSRFHeaderName, "matching-token")
	recValid := httptest.NewRecorder()
	env.mux.ServeHTTP(recValid, reqValid)
	if recValid.Code != http.StatusOK {
		t.Fatalf("valid CSRF status = %d, want 200", recValid.Code)
	}

	// 4. Unsafe POST with Authorization: Bearer (mobile client, no CSRF cookie) -> 200
	reqBearer := httptest.NewRequest(http.MethodPost, "/api/v1/csrf-protected", nil)
	reqBearer.Header.Set("Authorization", "Bearer some-mobile-jwt")
	recBearer := httptest.NewRecorder()
	env.mux.ServeHTTP(recBearer, reqBearer)
	if recBearer.Code != http.StatusOK {
		t.Fatalf("Bearer request status = %d, want 200", recBearer.Code)
	}
}

func TestHTTP_RBACAndAudienceIsolation(t *testing.T) {
	env := setupAuthTransportTest(t)

	login := func(payload string) string {
		rec := httptest.NewRecorder()
		env.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(payload)))
		if rec.Code != http.StatusOK {
			t.Fatalf("login failed (%d): %s", rec.Code, rec.Body.String())
		}
		var out struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.AccessToken
	}

	ownerToken := login(`{"email":"owner@shop.test","password":"OwnerPass!123","audience":"shop"}`)
	techToken := login(`{"email":"tech@shop.test","password":"TechPass!123","audience":"shop"}`)
	adminToken := login(`{"email":"admin@tevvit.com","password":"AdminPass!123","audience":"platform_admin"}`)

	// 1. Owner allowed on branding:manage (shop audience)
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/shop/branding", nil)
	req1.Header.Set("Authorization", "Bearer "+ownerToken)
	rec1 := httptest.NewRecorder()
	env.mux.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("OWNER on branding route = %d, want 200", rec1.Code)
	}

	// 2. Technician denied on branding:manage -> 403 FORBIDDEN
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/shop/branding", nil)
	req2.Header.Set("Authorization", "Bearer "+techToken)
	rec2 := httptest.NewRecorder()
	env.mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("TECHNICIAN on branding route = %d, want 403", rec2.Code)
	}

	// 3. Shop token rejected on platform_admin route -> 403 AUDIENCE_MISMATCH
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/platform/orgs", nil)
	req3.Header.Set("Authorization", "Bearer "+ownerToken)
	rec3 := httptest.NewRecorder()
	env.mux.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("shop token on platform route = %d, want 403", rec3.Code)
	}

	// 4. Platform admin token rejected on shop route -> 403 AUDIENCE_MISMATCH
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/shop/branding", nil)
	req4.Header.Set("Authorization", "Bearer "+adminToken)
	rec4 := httptest.NewRecorder()
	env.mux.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusForbidden {
		t.Fatalf("platform_admin token on shop route = %d, want 403", rec4.Code)
	}

	// 5. Platform admin allowed on platform_admin route -> 200
	req5 := httptest.NewRequest(http.MethodPost, "/api/v1/platform/orgs", nil)
	req5.Header.Set("Authorization", "Bearer "+adminToken)
	rec5 := httptest.NewRecorder()
	env.mux.ServeHTTP(rec5, req5)
	if rec5.Code != http.StatusOK {
		t.Fatalf("platform_admin on platform route = %d, want 200", rec5.Code)
	}
}
