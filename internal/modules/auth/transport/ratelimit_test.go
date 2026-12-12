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

func TestClientIPProxySafety(t *testing.T) {
	t.Run("ignores X-Forwarded-For from untrusted remote address", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "198.51.100.10:54321"
		req.Header.Set("X-Forwarded-For", "203.0.113.99")

		got := ClientIP(req, []string{"10.0.0.0/8"})
		if got != "198.51.100.10" {
			t.Fatalf("ClientIP() = %q, want 198.51.100.10", got)
		}
	})

	t.Run("resolves real client IP when RemoteAddr is trusted proxy CIDR", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "10.0.1.5:44321"
		req.Header.Set("X-Forwarded-For", "203.0.113.42, 10.0.0.2")

		got := ClientIP(req, []string{"10.0.0.0/8"})
		if got != "203.0.113.42" {
			t.Fatalf("ClientIP() = %q, want 203.0.113.42", got)
		}
	})
}

func TestAuthRateLimiter_PerIPAndPerEmail(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	limiter := NewAuthRateLimiter(3, 2, time.Minute, nil).WithClock(func() time.Time { return now })

	next := limiter.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 2 requests for same email succeed; 3rd for same email returns 429 RATE_LIMITED with Retry-After.
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"owner@shop.ae","password":"x"}`))
		req.RemoteAddr = "198.51.100.1:1000"
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("attempt %d: status = %d, want 200", i+1, rec.Code)
		}
	}

	// 3rd attempt for same email from a DIFFERENT IP still hits per-email limit
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"owner@shop.ae","password":"x"}`))
	req.RemoteAddr = "198.51.100.2:1000"
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("per-email 3rd attempt status = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429 response")
	}

	// Different email from original IP: 3rd IP hit succeeds, 4th IP hit returns 429.
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"other@shop.ae","password":"x"}`))
	req3.RemoteAddr = "198.51.100.1:1000"
	rec3 := httptest.NewRecorder()
	next.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("3rd IP hit status = %d, want 200", rec3.Code)
	}

	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"third@shop.ae","password":"x"}`))
	req4.RemoteAddr = "198.51.100.1:1000"
	rec4 := httptest.NewRecorder()
	next.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusTooManyRequests {
		t.Fatalf("4th IP hit status = %d, want 429", rec4.Code)
	}
}

func TestAudienceIsolatedCookiesAndOwnerAdminProfile(t *testing.T) {
	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("test-secret-key-at-least-32-bytes-long", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner: %v", err)
	}

	users := application.NewInMemoryUserRepository()
	sessions := application.NewInMemorySessionRepository()
	svc := application.NewService(users, sessions, hasher, signer, 7*24*time.Hour)

	ownerHash, _ := hasher.Hash("OwnerPass123!")
	users.AddUser(domain.User{
		ID:                 "user-owner-1",
		Email:              "owner@apex.ae",
		PasswordHash:       ownerHash,
		FullName:           "Apex Owner",
		IsActive:           true,
		MustChangePassword: true,
	})
	users.AddMembership(domain.Membership{
		ID:             "mem-owner-1",
		UserID:         "user-owner-1",
		OrganizationID: "org-apex-1",
		RoleKey:        domain.RoleOwner,
		Status:         domain.MembershipActive,
	})

	adminHash, _ := hasher.Hash("AdminPass123!")
	users.AddUser(domain.User{
		ID:              "user-admin-1",
		Email:           "admin@tevvit.com",
		PasswordHash:    adminHash,
		FullName:        "Platform Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
	})

	h := Handler{Service: svc, CookieSecure: false, RefreshTTL: 7 * 24 * time.Hour}

	// 1. Owner Admin login sets tevvit_owner_refresh & tevvit_owner_csrf and returns must_change_password=true.
	ownerReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"owner@apex.ae","password":"OwnerPass123!","audience":"shop","client_type":"web"}`))
	ownerReq.Header.Set("X-Tevvit-App", "owner-admin")
	ownerRec := httptest.NewRecorder()
	h.Login(ownerRec, ownerReq)
	if ownerRec.Code != http.StatusOK {
		t.Fatalf("owner login status = %d: %s", ownerRec.Code, ownerRec.Body.String())
	}

	var ownerLoginResp struct {
		AccessToken        string `json:"access_token"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	if err := json.Unmarshal(ownerRec.Body.Bytes(), &ownerLoginResp); err != nil {
		t.Fatalf("decode owner login: %v", err)
	}
	if !ownerLoginResp.MustChangePassword {
		t.Fatalf("expected must_change_password=true on owner login")
	}

	var ownerRefreshCookie, ownerCSRFCookie *http.Cookie
	for _, c := range ownerRec.Result().Cookies() {
		if c.Name == OwnerRefreshCookieName {
			ownerRefreshCookie = c
		}
		if c.Name == OwnerCSRFCookieName {
			ownerCSRFCookie = c
		}
	}
	if ownerRefreshCookie == nil || ownerCSRFCookie == nil {
		t.Fatalf("expected owner-admin scoped cookies %s and %s", OwnerRefreshCookieName, OwnerCSRFCookieName)
	}

	// 2. Super Admin login sets tevvit_platform_refresh & tevvit_platform_csrf (does NOT collide with owner-admin).
	adminReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"admin@tevvit.com","password":"AdminPass123!","audience":"platform_admin","client_type":"web"}`))
	adminReq.Header.Set("X-Tevvit-App", "super-admin")
	adminRec := httptest.NewRecorder()
	h.Login(adminRec, adminReq)
	if adminRec.Code != http.StatusOK {
		t.Fatalf("admin login status = %d: %s", adminRec.Code, adminRec.Body.String())
	}
	var platRefreshCookie *http.Cookie
	for _, c := range adminRec.Result().Cookies() {
		if c.Name == PlatformRefreshCookieName {
			platRefreshCookie = c
		}
	}
	if platRefreshCookie == nil {
		t.Fatalf("expected super-admin scoped cookie %s", PlatformRefreshCookieName)
	}

	// 3. Owner Admin /api/v1/me returns canonical role_key="OWNER", role="OWNER", memberships[0].role_key="OWNER", must_change_password=true.
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+ownerLoginResp.AccessToken)
	meRec := httptest.NewRecorder()
	Authenticate(signer, svc)(http.HandlerFunc(h.Me)).ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me status = %d: %s", meRec.Code, meRec.Body.String())
	}
	var meResp struct {
		Role               string `json:"role"`
		RoleKey            string `json:"role_key"`
		MustChangePassword bool   `json:"must_change_password"`
		Memberships        []struct {
			OrganizationID string `json:"organization_id"`
			Role           string `json:"role"`
			RoleKey        string `json:"role_key"`
		} `json:"memberships"`
	}
	if err := json.Unmarshal(meRec.Body.Bytes(), &meResp); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if meResp.Role != "OWNER" || meResp.RoleKey != "OWNER" || !meResp.MustChangePassword {
		t.Fatalf("unexpected /me owner fields: %+v", meResp)
	}
	if len(meResp.Memberships) != 1 || meResp.Memberships[0].RoleKey != "OWNER" {
		t.Fatalf("unexpected /me memberships: %+v", meResp.Memberships)
	}

	// 4. Owner Admin refreshes using scoped cookie + CSRF header.
	refReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	refReq.Header.Set("X-Tevvit-App", "owner-admin")
	refReq.Header.Set(CSRFHeaderName, ownerCSRFCookie.Value)
	refReq.AddCookie(ownerRefreshCookie)
	refReq.AddCookie(ownerCSRFCookie)
	refRec := httptest.NewRecorder()
	h.Refresh(refRec, refReq)
	if refRec.Code != http.StatusOK {
		t.Fatalf("owner scoped cookie refresh status = %d: %s", refRec.Code, refRec.Body.String())
	}
	var refreshedResp struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(refRec.Body.Bytes(), &refreshedResp)

	// 5. ChangePassword clears must_change_password and revokes other sessions.
	// Create a second session first to prove it gets revoked while current session survives.
	secondLogin, err := svc.Login(t.Context(), application.LoginInput{
		Email:    "owner@apex.ae",
		Password: "OwnerPass123!",
		Audience: domain.AudienceShop,
	})
	if err != nil {
		t.Fatalf("second login: %v", err)
	}

	cpReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", bytes.NewBufferString(`{"current_password":"OwnerPass123!","new_password":"NewStrongPass456"}`))
	cpReq.Header.Set("Authorization", "Bearer "+refreshedResp.AccessToken)
	cpRec := httptest.NewRecorder()
	Authenticate(signer, svc)(http.HandlerFunc(h.ChangePassword)).ServeHTTP(cpRec, cpReq)
	if cpRec.Code != http.StatusOK {
		t.Fatalf("change-password status = %d: %s", cpRec.Code, cpRec.Body.String())
	}

	// Other session must now be revoked.
	if err := svc.ValidateSession(t.Context(), secondLogin.Identity.SessionID); err == nil {
		t.Fatalf("expected second session to be revoked after password change")
	}

	// Current user must now have must_change_password=false.
	u, _ := users.FindByID(t.Context(), "user-owner-1")
	if u.MustChangePassword {
		t.Fatalf("expected must_change_password=false after password change")
	}
}

func TestAuthRateLimiter_BoundedMemoryAndTTLEviction(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	limiter := NewAuthRateLimiter(5, 5, time.Minute, nil).
		WithClock(func() time.Time { return now }).
		WithMaxKeys(50)

	// Spray 200 distinct IPs and emails within the same window: maps must remain bounded at <= 50.
	for i := 0; i < 200; i++ {
		ip := "198.51.100." + string(rune('a'+(i%26))) + string(rune('0'+(i/26)))
		email := "user" + string(rune('a'+(i%26))) + string(rune('0'+(i/26))) + "@spray.test"
		allowed, _ := limiter.allow(ip, email)
		if !allowed {
			t.Fatalf("expected first request for unique key %d to be allowed", i)
		}
	}

	limiter.mu.Lock()
	ipLen := len(limiter.ipHits)
	emailLen := len(limiter.emailHits)
	limiter.mu.Unlock()
	if ipLen > 50 || emailLen > 50 {
		t.Fatalf("expected maps bounded <= 50, got ipHits=%d emailHits=%d", ipLen, emailLen)
	}

	// Advance clock past window TTL: next request triggers stale-entry sweep, leaving only the new key.
	now = now.Add(2 * time.Minute)
	allowed, _ := limiter.allow("203.0.113.1", "fresh@shop.ae")
	if !allowed {
		t.Fatalf("expected fresh request after window expiry to be allowed")
	}

	limiter.mu.Lock()
	ipLenAfter := len(limiter.ipHits)
	emailLenAfter := len(limiter.emailHits)
	limiter.mu.Unlock()
	if ipLenAfter != 1 || emailLenAfter != 1 {
		t.Fatalf("expected stale entries swept after TTL, got ipHits=%d emailHits=%d", ipLenAfter, emailLenAfter)
	}
}
