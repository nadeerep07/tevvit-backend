package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

func newTestAuthService(t *testing.T, clock *time.Time) (*Service, *InMemoryUserRepository, *InMemorySessionRepository, *security.Argon2Hasher, *security.JWTSigner) {
	t.Helper()
	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("test-jwt-secret-key-must-be-32-bytes-long", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}
	signer.WithClock(func() time.Time { return *clock })

	users := NewInMemoryUserRepository()
	sessions := NewInMemorySessionRepository()
	svc := NewService(users, sessions, hasher, signer, 7*24*time.Hour).WithClock(func() time.Time { return *clock })
	return svc, users, sessions, hasher, signer
}

func seedTestUser(t *testing.T, users *InMemoryUserRepository, hasher *security.Argon2Hasher, id, email, password string, active, platformAdmin bool, orgID string, role domain.RoleKey) {
	t.Helper()
	hash, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	users.AddUser(domain.User{
		ID:              id,
		Email:           email,
		PasswordHash:    hash,
		FullName:        "Test User " + id,
		IsActive:        active,
		IsPlatformAdmin: platformAdmin,
	})
	if orgID != "" {
		users.AddMembership(domain.Membership{
			ID:             "mem-" + id + "-" + orgID,
			UserID:         id,
			OrganizationID: orgID,
			RoleKey:        role,
			Status:         domain.MembershipActive,
		})
	}
}

func TestService_LoginSuccessAndFailures(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, _, hasher, _ := newTestAuthService(t, &now)

	seedTestUser(t, users, hasher, "u-owner", "owner@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleOwner)
	seedTestUser(t, users, hasher, "u-inactive", "inactive@shop.test", "StrongPass!123", false, false, "org-1", domain.RoleTechnician)
	seedTestUser(t, users, hasher, "u-admin", "admin@tevvit.com", "AdminPass!123", true, true, "", "")

	ctx := context.Background()

	// 1. Valid shop login
	res, err := svc.Login(ctx, LoginInput{
		Email:    "OWNER@shop.test",
		Password: "StrongPass!123",
		Audience: domain.AudienceShop,
	})
	if err != nil {
		t.Fatalf("Login(shop) error = %v", err)
	}
	if res.AccessToken == "" || res.RefreshToken == "" || res.ExpiresInSeconds != 900 {
		t.Fatalf("unexpected Login result: %+v", res)
	}
	if res.Identity.ActiveOrganizationID != "org-1" || res.Identity.Role != domain.RoleOwner {
		t.Fatalf("unexpected identity: %+v", res.Identity)
	}

	// 2. Wrong password
	_, err = svc.Login(ctx, LoginInput{Email: "owner@shop.test", Password: "WrongPassword"})
	if !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong password err = %v, want ErrInvalidCredentials", err)
	}

	// 3. Inactive account
	_, err = svc.Login(ctx, LoginInput{Email: "inactive@shop.test", Password: "StrongPass!123"})
	if !errors.Is(err, domain.ErrAccountInactive) {
		t.Fatalf("inactive user err = %v, want ErrAccountInactive", err)
	}

	// 4. Shop user attempting platform_admin login -> audience mismatch
	_, err = svc.Login(ctx, LoginInput{
		Email:    "owner@shop.test",
		Password: "StrongPass!123",
		Audience: domain.AudiencePlatformAdmin,
	})
	if !errors.Is(err, domain.ErrAudienceMismatch) {
		t.Fatalf("shop user platform_admin login err = %v, want ErrAudienceMismatch", err)
	}

	// 5. Valid platform admin login
	adminRes, err := svc.Login(ctx, LoginInput{
		Email:    "admin@tevvit.com",
		Password: "AdminPass!123",
		Audience: domain.AudiencePlatformAdmin,
	})
	if err != nil {
		t.Fatalf("Login(platform_admin) error = %v", err)
	}
	if adminRes.Identity.Role != domain.RolePlatformAdmin || adminRes.Identity.ActiveOrganizationID != "" {
		t.Fatalf("unexpected platform admin identity: %+v", adminRes.Identity)
	}
}

func TestService_RefreshRotationAndReuseDetectionRevokesFamily(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, _, hasher, _ := newTestAuthService(t, &now)
	seedTestUser(t, users, hasher, "u-1", "tech@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleTechnician)

	ctx := context.Background()

	// Step 1: Login -> gets refreshToken1 (session1)
	loginRes, err := svc.Login(ctx, LoginInput{
		Email:    "tech@shop.test",
		Password: "StrongPass!123",
		Audience: domain.AudienceShop,
	})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	refreshToken1 := loginRes.RefreshToken

	// Step 2: Legitimate refresh -> rotates to refreshToken2 (session2 in same family)
	now = now.Add(5 * time.Minute)
	refreshRes, err := svc.Refresh(ctx, refreshToken1)
	if err != nil {
		t.Fatalf("first Refresh() error = %v", err)
	}
	refreshToken2 := refreshRes.RefreshToken
	if refreshToken2 == refreshToken1 {
		t.Fatal("expected refresh token rotation to produce a new token")
	}
	if refreshRes.Identity.SessionID == loginRes.Identity.SessionID {
		t.Fatal("expected refresh token rotation to create a new session ID")
	}

	// Step 3: Attacker replays already-rotated refreshToken1 -> MUST detect reuse and revoke entire family!
	now = now.Add(1 * time.Minute)
	_, err = svc.Refresh(ctx, refreshToken1)
	if !errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Fatalf("replayed refresh token err = %v, want ErrRefreshTokenReused", err)
	}

	// Step 4: Legitimate user's refreshToken2 (in same family) MUST now also be revoked!
	_, err = svc.Refresh(ctx, refreshToken2)
	if !errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Fatalf("subsequent refresh on revoked family err = %v, want ErrRefreshTokenReused", err)
	}

	// Step 5: Session validation for session2 must also fail immediately
	if err := svc.ValidateSession(ctx, refreshRes.Identity.SessionID); err == nil {
		t.Fatal("expected ValidateSession to fail after token family revocation")
	}
}

func TestService_RefreshExpired(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, _, hasher, _ := newTestAuthService(t, &now)
	seedTestUser(t, users, hasher, "u-1", "mgr@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleManager)

	ctx := context.Background()
	loginRes, err := svc.Login(ctx, LoginInput{
		Email:    "mgr@shop.test",
		Password: "StrongPass!123",
	})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	// Advance past 7-day refresh TTL
	now = now.Add(8 * 24 * time.Hour)
	_, err = svc.Refresh(ctx, loginRes.RefreshToken)
	if !errors.Is(err, domain.ErrTokenExpired) {
		t.Fatalf("expired Refresh() err = %v, want ErrTokenExpired", err)
	}
}

func TestService_LogoutAndLogoutAll(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, _, hasher, _ := newTestAuthService(t, &now)
	seedTestUser(t, users, hasher, "u-1", "rec@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleReceptionist)

	ctx := context.Background()

	// Create two independent sessions (e.g. web + mobile)
	s1, err := svc.Login(ctx, LoginInput{Email: "rec@shop.test", Password: "StrongPass!123"})
	if err != nil {
		t.Fatalf("Login 1 error = %v", err)
	}
	s2, err := svc.Login(ctx, LoginInput{Email: "rec@shop.test", Password: "StrongPass!123"})
	if err != nil {
		t.Fatalf("Login 2 error = %v", err)
	}

	// Logout s1 only -> s1 invalid, s2 still valid
	if err := svc.Logout(ctx, s1.Identity.SessionID); err != nil {
		t.Fatalf("Logout(s1) error = %v", err)
	}
	if err := svc.ValidateSession(ctx, s1.Identity.SessionID); err == nil {
		t.Fatal("expected s1 session to be invalid after Logout")
	}
	if err := svc.ValidateSession(ctx, s2.Identity.SessionID); err != nil {
		t.Fatalf("expected s2 session to remain valid, got %v", err)
	}

	// LogoutAll -> s2 also invalid
	if err := svc.LogoutAll(ctx, "u-1"); err != nil {
		t.Fatalf("LogoutAll error = %v", err)
	}
	if err := svc.ValidateSession(ctx, s2.Identity.SessionID); err == nil {
		t.Fatal("expected s2 session to be invalid after LogoutAll")
	}
}

func TestService_Me(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, _, hasher, _ := newTestAuthService(t, &now)
	seedTestUser(t, users, hasher, "u-owner", "owner@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleOwner)

	ctx := context.Background()
	loginRes, err := svc.Login(ctx, LoginInput{Email: "owner@shop.test", Password: "StrongPass!123"})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	me, err := svc.Me(ctx, loginRes.Identity)
	if err != nil {
		t.Fatalf("Me() error = %v", err)
	}
	if me.UserID != "u-owner" || me.Email != "owner@shop.test" || me.Role != domain.RoleOwner {
		t.Fatalf("unexpected Me profile: %+v", me)
	}
	if me.ActiveOrganizationID == nil || *me.ActiveOrganizationID != "org-1" {
		t.Fatalf("unexpected ActiveOrganizationID: %v", me.ActiveOrganizationID)
	}
	if len(me.Memberships) != 1 || me.Memberships[0].OrganizationID != "org-1" {
		t.Fatalf("unexpected Memberships: %+v", me.Memberships)
	}
	if len(me.Permissions) == 0 {
		t.Fatal("expected non-empty permissions for OWNER")
	}
}
