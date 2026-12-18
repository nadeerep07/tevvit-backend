package application

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

func newMFATestService(t *testing.T, clock *time.Time, required bool) (*Service, *InMemoryUserRepository, *InMemorySessionRepository) {
	t.Helper()
	svc, users, sessions, hasher, _ := newTestAuthService(t, clock)
	cipher, err := security.NewMFACipher(strings.Repeat("7f", 32))
	if err != nil {
		t.Fatal(err)
	}
	svc.WithPlatformMFA(NewInMemoryMFAStore(users), cipher, required)
	seedTestUser(t, users, hasher, "admin-1", "hq@tevvit.test", "HqPassword!2026", true, true, "", "")
	seedTestUser(t, users, hasher, "shop-1", "owner@shop.test", "ShopPassword!2026", true, false, "org-1", domain.RoleOwner)
	return svc, users, sessions
}

func secretFromURI(t *testing.T, uri string) string {
	t.Helper()
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("secret")
}

func TestMFAEnrollConfirmThenVerifyWithReplayProtection(t *testing.T) {
	clock := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc, _, _ := newMFATestService(t, &clock, true)
	ctx := context.Background()

	// Password only: no tokens, enrollment required.
	res, err := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	if err != nil || !res.MFAEnrollmentRequired || res.AccessToken != "" || res.RefreshToken != "" || res.MFAChallengeToken == "" {
		t.Fatalf("password step = %+v, %v; want enrollment challenge without tokens", res, err)
	}
	if _, err := svc.VerifyMFA(ctx, res.MFAChallengeToken, "000000", ""); !errors.Is(err, domain.ErrMFAChallengeInvalid) {
		t.Fatalf("enroll challenge must not be usable for verify, got %v", err)
	}
	enr, err := svc.EnrollTOTP(ctx, res.MFAChallengeToken)
	if err != nil || len(enr.RecoveryCodes) != 10 || !strings.HasPrefix(enr.ProvisioningURI, "otpauth://totp/") {
		t.Fatalf("enroll = %+v, %v", enr, err)
	}
	secret := secretFromURI(t, enr.ProvisioningURI)
	code, _ := security.TOTPCode(secret, security.TOTPStep(clock))
	done, err := svc.ConfirmTOTP(ctx, res.MFAChallengeToken, code, "req-1")
	if err != nil || done.AccessToken == "" || done.Identity.Audience != domain.AudiencePlatformAdmin {
		t.Fatalf("confirm = %+v, %v", done, err)
	}
	if _, err := svc.ConfirmTOTP(ctx, res.MFAChallengeToken, code, ""); !errors.Is(err, domain.ErrMFAChallengeInvalid) {
		t.Fatalf("challenge must be single-use, got %v", err)
	}

	// Next login needs the code. The code used at confirm (same step) is a replay.
	res2, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	if !res2.MFARequired || res2.AccessToken != "" {
		t.Fatalf("enrolled admin must get a verify challenge, got %+v", res2)
	}
	if _, err := svc.VerifyMFA(ctx, res2.MFAChallengeToken, code, ""); !errors.Is(err, domain.ErrMFACodeInvalid) {
		t.Fatalf("replayed code must be rejected, got %v", err)
	}
	clock = clock.Add(30 * time.Second)
	next, _ := security.TOTPCode(secret, security.TOTPStep(clock))
	ok, err := svc.VerifyMFA(ctx, res2.MFAChallengeToken, next, "")
	if err != nil || ok.AccessToken == "" {
		t.Fatalf("fresh code = %+v, %v", ok, err)
	}

	// Recovery code works once and signs out other sessions.
	res3, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	if _, err := svc.VerifyMFA(ctx, res3.MFAChallengeToken, strings.ToUpper(enr.RecoveryCodes[0]), ""); err != nil {
		t.Fatalf("recovery code = %v", err)
	}
	if err := svc.ValidateSession(ctx, ok.Identity.SessionID); err == nil {
		t.Fatalf("recovery login must revoke the admin's other sessions")
	}
	res4, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	if _, err := svc.VerifyMFA(ctx, res4.MFAChallengeToken, enr.RecoveryCodes[0], ""); !errors.Is(err, domain.ErrMFACodeInvalid) {
		t.Fatalf("used recovery code must be rejected, got %v", err)
	}
}

func TestMFAChallengeLimitsAndExpiry(t *testing.T) {
	clock := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc, _, _ := newMFATestService(t, &clock, true)
	ctx := context.Background()
	res, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	enr, _ := svc.EnrollTOTP(ctx, res.MFAChallengeToken)
	secret := secretFromURI(t, enr.ProvisioningURI)
	code, _ := security.TOTPCode(secret, security.TOTPStep(clock))
	if _, err := svc.ConfirmTOTP(ctx, res.MFAChallengeToken, code, ""); err != nil {
		t.Fatal(err)
	}

	ch, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	for i := 1; i <= 4; i++ {
		if _, err := svc.VerifyMFA(ctx, ch.MFAChallengeToken, "111111", ""); !errors.Is(err, domain.ErrMFACodeInvalid) {
			t.Fatalf("wrong code %d = %v", i, err)
		}
	}
	if _, err := svc.VerifyMFA(ctx, ch.MFAChallengeToken, "111111", ""); !errors.Is(err, domain.ErrMFAChallengeInvalid) {
		t.Fatalf("5th wrong code must destroy the challenge, got %v", err)
	}
	clock = clock.Add(time.Minute)
	good, _ := security.TOTPCode(secret, security.TOTPStep(clock))
	if _, err := svc.VerifyMFA(ctx, ch.MFAChallengeToken, good, ""); !errors.Is(err, domain.ErrMFAChallengeInvalid) {
		t.Fatalf("destroyed challenge must stay invalid, got %v", err)
	}

	late, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	clock = clock.Add(6 * time.Minute)
	good, _ = security.TOTPCode(secret, security.TOTPStep(clock))
	if _, err := svc.VerifyMFA(ctx, late.MFAChallengeToken, good, ""); !errors.Is(err, domain.ErrMFAChallengeInvalid) {
		t.Fatalf("expired challenge must be rejected, got %v", err)
	}
}

func TestMFAOnlyAffectsPlatformAdminsAndOptionalLocally(t *testing.T) {
	clock := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc, _, _ := newMFATestService(t, &clock, true)
	ctx := context.Background()
	shop, err := svc.Login(ctx, LoginInput{Email: "owner@shop.test", Password: "ShopPassword!2026", Audience: domain.AudienceShop})
	if err != nil || shop.AccessToken == "" || shop.MFARequired || shop.MFAEnrollmentRequired {
		t.Fatalf("shop login must be unaffected: %+v %v", shop, err)
	}

	local, _, _ := newMFATestService(t, &clock, false)
	res, err := local.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	if err != nil || res.AccessToken == "" {
		t.Fatalf("not-required mode should let an unenrolled admin in: %+v %v", res, err)
	}
}

func TestResetUserMFA(t *testing.T) {
	clock := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc, users, _ := newMFATestService(t, &clock, true)
	ctx := context.Background()
	res, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	enr, _ := svc.EnrollTOTP(ctx, res.MFAChallengeToken)
	code, _ := security.TOTPCode(secretFromURI(t, enr.ProvisioningURI), security.TOTPStep(clock))
	if _, err := svc.ConfirmTOTP(ctx, res.MFAChallengeToken, code, ""); err != nil {
		t.Fatal(err)
	}
	actor := domain.Identity{UserID: "admin-2", Audience: domain.AudiencePlatformAdmin}
	if err := svc.ResetUserMFA(ctx, domain.Identity{UserID: "admin-1"}, "admin-1", ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("admins must not reset their own MFA, got %v", err)
	}
	if err := svc.ResetUserMFA(ctx, actor, "admin-1", ""); err != nil {
		t.Fatal(err)
	}
	u, _ := users.FindByID(ctx, "admin-1")
	if u.MFAEnabled {
		t.Fatalf("reset must clear mfa_enabled")
	}
	again, _ := svc.Login(ctx, LoginInput{Email: "hq@tevvit.test", Password: "HqPassword!2026", Audience: domain.AudiencePlatformAdmin})
	if !again.MFAEnrollmentRequired {
		t.Fatalf("after reset the admin must enroll again")
	}
}
