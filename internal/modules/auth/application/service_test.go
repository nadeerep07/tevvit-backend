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
	if adminRes.ExpiresInSeconds != 300 {
		t.Fatalf("HQ access token lifetime = %d seconds, want 300", adminRes.ExpiresInSeconds)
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

	// The new session is in use, so the old token cannot be a refresh whose answer got lost.
	if err := svc.ValidateSession(ctx, refreshRes.Identity.SessionID); err != nil {
		t.Fatalf("ValidateSession(): %v", err)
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

func TestService_ConcurrentRefreshCannotKeepReplayedFamilyAlive(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, _, hasher, _ := newTestAuthService(t, &now)
	seedTestUser(t, users, hasher, "u-concurrent", "concurrent@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleTechnician)
	login, err := svc.Login(context.Background(), LoginInput{Email: "concurrent@shop.test", Password: "StrongPass!123", SessionPolicyKey: domain.SessionPolicyMobile})
	if err != nil {
		t.Fatalf("Login(): %v", err)
	}

	start := make(chan struct{})
	type refreshOutcome struct {
		result AuthResult
		err    error
	}
	results := make(chan refreshOutcome, 2)
	for range 2 {
		go func() {
			<-start
			result, refreshErr := svc.Refresh(context.Background(), login.RefreshToken)
			results <- refreshOutcome{result: result, err: refreshErr}
		}()
	}
	close(start)

	var successful []AuthResult
	var reused int
	for range 2 {
		outcome := <-results
		if outcome.err == nil {
			successful = append(successful, outcome.result)
		} else if errors.Is(outcome.err, domain.ErrRefreshTokenReused) {
			reused++
		} else {
			t.Fatalf("concurrent refresh error = %v, want success or reuse detection", outcome.err)
		}
	}
	if reused != 1 || len(successful) != 1 {
		t.Fatalf("concurrent refresh results: successes=%d reused=%d, want 1 each", len(successful), reused)
	}
	if err := svc.ValidateSession(context.Background(), successful[0].Identity.SessionID); err == nil {
		t.Fatal("winning response's session must be revoked after the sibling replay is detected")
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

	// The original session absolute deadline prevents an 8-day refresh.
	now = now.Add(8 * 24 * time.Hour)
	_, err = svc.Refresh(ctx, loginRes.RefreshToken)
	if !errors.Is(err, domain.ErrSessionAbsoluteExpired) {
		t.Fatalf("expired Refresh() err = %v, want ErrSessionAbsoluteExpired", err)
	}
}

func TestService_RefreshPreservesIdleAndAbsoluteDeadlines(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, sessions, hasher, _ := newTestAuthService(t, &now)
	seedTestUser(t, users, hasher, "u-1", "tech@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleTechnician)
	ctx := context.Background()
	login, err := svc.Login(ctx, LoginInput{Email: "tech@shop.test", Password: "StrongPass!123"})
	if err != nil {
		t.Fatalf("Login(): %v", err)
	}
	initial, err := sessions.FindByID(ctx, login.Identity.SessionID)
	if err != nil || initial == nil {
		t.Fatalf("load initial session: session=%+v err=%v", initial, err)
	}
	now = now.Add(20 * time.Minute)
	refreshed, err := svc.Refresh(ctx, login.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh() before idle timeout: %v", err)
	}
	rotated, err := sessions.FindByID(ctx, refreshed.Identity.SessionID)
	if err != nil || rotated == nil {
		t.Fatalf("load rotated session: session=%+v err=%v", rotated, err)
	}
	if !rotated.AbsoluteExpiresAt.Equal(initial.AbsoluteExpiresAt) {
		t.Fatalf("rotation changed absolute deadline: got %s, want %s", rotated.AbsoluteExpiresAt, initial.AbsoluteExpiresAt)
	}
	if !rotated.LastActivityAt.Equal(initial.LastActivityAt) {
		t.Fatalf("refresh changed last activity: got %s, want %s", rotated.LastActivityAt, initial.LastActivityAt)
	}
	if !refreshed.IdleExpiresAt.Equal(initial.LastActivityAt.Add(2 * time.Hour)) {
		t.Fatalf("refresh idle deadline = %s, want original idle deadline %s", refreshed.IdleExpiresAt, initial.LastActivityAt.Add(2*time.Hour))
	}
	now = initial.LastActivityAt.Add(2 * time.Hour)
	if _, err := svc.Refresh(ctx, refreshed.RefreshToken); !errors.Is(err, domain.ErrSessionIdleExpired) {
		t.Fatalf("refresh after idle timeout = %v, want ErrSessionIdleExpired", err)
	}
}

func TestService_QualifyingActivityDoesNotBypassAbsoluteDeadline(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, users, _, hasher, _ := newTestAuthService(t, &now)
	seedTestUser(t, users, hasher, "u-1", "tech@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleTechnician)
	policies := domain.DefaultSessionPolicies()
	policies[domain.SessionPolicyWorkspace] = domain.SessionPolicy{AccessTokenTTL: time.Minute, IdleTimeout: 2 * time.Minute, AbsoluteTimeout: 5 * time.Minute}
	svc.WithSessionPolicies(policies)
	ctx := context.Background()
	login, err := svc.Login(ctx, LoginInput{Email: "tech@shop.test", Password: "StrongPass!123"})
	if err != nil {
		t.Fatalf("Login(): %v", err)
	}
	if login.ExpiresInSeconds != 60 {
		t.Fatalf("workspace access token TTL = %d, want 60", login.ExpiresInSeconds)
	}
	deadline := login.SessionExpiresAt
	refreshToken := login.RefreshToken
	sessionID := login.Identity.SessionID
	for minute := 1; minute < 5; minute++ {
		now = now.Add(time.Minute)
		if err := svc.ValidateSessionActivity(ctx, sessionID, true); err != nil {
			t.Fatalf("qualifying activity at minute %d: %v", minute, err)
		}
		refreshed, err := svc.Refresh(ctx, refreshToken)
		if err != nil {
			t.Fatalf("refresh at minute %d: %v", minute, err)
		}
		if !refreshed.SessionExpiresAt.Equal(deadline) {
			t.Fatalf("refresh at minute %d extended absolute deadline to %s (want %s)", minute, refreshed.SessionExpiresAt, deadline)
		}
		refreshToken, sessionID = refreshed.RefreshToken, refreshed.Identity.SessionID
	}
	now = deadline
	if _, err := svc.Refresh(ctx, refreshToken); !errors.Is(err, domain.ErrSessionAbsoluteExpired) {
		t.Fatalf("refresh at absolute deadline = %v, want ErrSessionAbsoluteExpired", err)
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

// Staff who reload the page twice quickly send the same refresh token twice. Workspace accepts that
// for ten seconds; afterwards, or once signed out, the token is treated as stolen.
func TestService_WorkspaceAcceptsAQuickDoubleRefreshOnly(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*Service, *time.Time, AuthResult) {
		now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
		svc, users, _, hasher, _ := newTestAuthService(t, &now)
		seedTestUser(t, users, hasher, "u-1", "tech@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleTechnician)
		login, err := svc.Login(ctx, LoginInput{Email: "tech@shop.test", Password: "StrongPass!123"})
		if err != nil {
			t.Fatalf("Login(): %v", err)
		}
		return svc, &now, login
	}

	t.Run("quick second refresh keeps both sessions", func(t *testing.T) {
		svc, now, login := setup(t)
		first, err := svc.Refresh(ctx, login.RefreshToken)
		if err != nil {
			t.Fatal(err)
		}
		*now = now.Add(9 * time.Second)
		second, err := svc.Refresh(ctx, login.RefreshToken)
		if err != nil {
			t.Fatalf("second refresh after 9s: %v", err)
		}
		for _, r := range []AuthResult{first, second} {
			if err := svc.ValidateSession(ctx, r.Identity.SessionID); err != nil {
				t.Fatalf("session should still be valid: %v", err)
			}
		}
		// The second use does not extend the ten seconds, and a late replay ends everything.
		*now = now.Add(2 * time.Second)
		if _, err := svc.Refresh(ctx, login.RefreshToken); !errors.Is(err, domain.ErrRefreshTokenReused) {
			t.Fatalf("third refresh after 11s = %v, want ErrRefreshTokenReused", err)
		}
		for _, r := range []AuthResult{first, second} {
			if err := svc.ValidateSession(ctx, r.Identity.SessionID); err == nil {
				t.Fatal("a late replay must end every session of this sign-in")
			}
		}
	})

	t.Run("signing out cannot be undone", func(t *testing.T) {
		svc, now, login := setup(t)
		first, err := svc.Refresh(ctx, login.RefreshToken)
		if err != nil {
			t.Fatal(err)
		}
		second, err := svc.Refresh(ctx, login.RefreshToken)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Logout(ctx, second.Identity.SessionID); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Second)
		for _, token := range []string{login.RefreshToken, first.RefreshToken, second.RefreshToken} {
			if _, err := svc.Refresh(ctx, token); !errors.Is(err, domain.ErrRefreshTokenReused) {
				t.Fatalf("refresh after sign-out = %v, want ErrRefreshTokenReused", err)
			}
		}
	})
}

func TestService_PhoneBrowserSessions(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T, key domain.SessionPolicyKey) (*Service, *time.Time, AuthResult) {
		now := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
		svc, users, _, hasher, _ := newTestAuthService(t, &now)
		seedTestUser(t, users, hasher, "u-1", "tech@shop.test", "StrongPass!123", true, false, "org-1", domain.RoleOwner)
		login, err := svc.Login(ctx, LoginInput{Email: "tech@shop.test", Password: "StrongPass!123", SessionPolicyKey: key})
		if err != nil {
			t.Fatalf("Login(): %v", err)
		}
		if err := svc.ValidateSession(ctx, login.Identity.SessionID); err != nil {
			t.Fatal(err)
		}
		return svc, &now, login
	}
	use := func(t *testing.T, svc *Service, r AuthResult) {
		t.Helper()
		if err := svc.ValidateSession(ctx, r.Identity.SessionID); err != nil {
			t.Fatalf("session should be valid: %v", err)
		}
	}

	for _, key := range []domain.SessionPolicyKey{domain.SessionPolicyWorkspaceDevice, domain.SessionPolicyWorkspace, domain.SessionPolicyOwner} {
		// The exact sequence from a real iPhone on 19 December 2026: sign in with the browser, open the
		// new home screen app a minute later, go back to the browser after three more.
		t.Run("home screen app and browser stay signed in: "+string(key), func(t *testing.T) {
			svc, now, browser := setup(t, key)
			*now = now.Add(time.Minute)
			app, err := svc.RefreshSeparate(ctx, browser.RefreshToken)
			if err != nil {
				t.Fatalf("home screen app: %v", err)
			}
			use(t, svc, app)
			*now = now.Add(3 * time.Minute)
			use(t, svc, browser)
			browser, err = svc.Refresh(ctx, browser.RefreshToken)
			if err != nil {
				t.Fatalf("browser refresh: %v", err)
			}
			if app, err = svc.Refresh(ctx, app.RefreshToken); err != nil {
				t.Fatalf("app refresh: %v", err)
			}
			use(t, svc, browser)
			use(t, svc, app)
			if app.SessionExpiresAt != browser.SessionExpiresAt {
				t.Fatal("the app's sign-in must not outlive the original one")
			}
			// Signing out of one leaves the other.
			if err := svc.Logout(ctx, browser.Identity.SessionID); err != nil {
				t.Fatal(err)
			}
			use(t, svc, app)
		})

		t.Run("a refresh whose answer got lost is repeated: "+string(key), func(t *testing.T) {
			svc, now, login := setup(t, key)
			lost, err := svc.Refresh(ctx, login.RefreshToken)
			if err != nil {
				t.Fatal(err)
			}
			*now = now.Add(5 * time.Minute)
			again, err := svc.Refresh(ctx, login.RefreshToken)
			if err != nil {
				t.Fatalf("repeat after 5 minutes: %v", err)
			}
			use(t, svc, again)
			if err := svc.ValidateSession(ctx, lost.Identity.SessionID); err == nil {
				t.Fatal("the lost session must no longer work")
			}
			// Now the successor is in use, so the old token is a replay.
			*now = now.Add(time.Minute)
			if _, err := svc.Refresh(ctx, login.RefreshToken); !errors.Is(err, domain.ErrRefreshTokenReused) {
				t.Fatalf("replay = %v, want ErrRefreshTokenReused", err)
			}
			if err := svc.ValidateSession(ctx, again.Identity.SessionID); err == nil {
				t.Fatal("a replay must end the sign-in")
			}
		})
	}

	t.Run("an outdated copy does not disturb the browser", func(t *testing.T) {
		svc, now, login := setup(t, domain.SessionPolicyWorkspaceDevice)
		browser, err := svc.Refresh(ctx, login.RefreshToken)
		if err != nil {
			t.Fatal(err)
		}
		use(t, svc, browser)
		*now = now.Add(time.Hour)
		if _, err := svc.RefreshSeparate(ctx, login.RefreshToken); !errors.Is(err, domain.ErrInvalidToken) {
			t.Fatalf("outdated copy = %v, want ErrInvalidToken", err)
		}
		use(t, svc, browser)
	})

	t.Run("mobile and HQ rules stay strict", func(t *testing.T) {
		svc, now, login := setup(t, domain.SessionPolicyMobile)
		if _, err := svc.RefreshSeparate(ctx, login.RefreshToken); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Second)
		if _, err := svc.Refresh(ctx, login.RefreshToken); !errors.Is(err, domain.ErrRefreshTokenReused) {
			t.Fatalf("second use = %v, want ErrRefreshTokenReused", err)
		}
	})
}
