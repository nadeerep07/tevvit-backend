//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

type mfaChallenge struct {
	MFARequired           bool   `json:"mfa_required"`
	MFAEnrollmentRequired bool   `json:"mfa_enrollment_required"`
	MFAChallengeToken     string `json:"mfa_challenge_token"`
	AccessToken           string `json:"access_token"`
}

// TestPGPlatformAdminMFA covers SEC-T401-01 acceptance criteria against PostgreSQL through the router.
func TestPGPlatformAdminMFA(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("mfa-admin-%s@tevvit.test", run)
	const adminPass = "AdminPass!2026MFA1"
	env, _ := setupPhaseCTestEnvWith(t, "none", "mock", media.CloudinaryConfig{}, func(rc *postgres.RuntimeConfig) {
		rc.MFAEncryptionKey = strings.Repeat("5a", 32)
		rc.RequirePlatformMFA = true
	})
	adminID := env.seedPlatformAdmin(adminEmail, adminPass)

	login := func() mfaChallenge {
		body, _ := json.Marshal(map[string]string{"email": adminEmail, "password": adminPass, "audience": "platform_admin", "client_type": "web"})
		code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/login", "", string(body))
		if code != http.StatusOK {
			t.Fatalf("login = %d (%s)", code, raw)
		}
		var c mfaChallenge
		_ = json.Unmarshal(raw, &c)
		if c.AccessToken != "" {
			t.Fatalf("password-only login must not return tokens: %s", raw)
		}
		return c
	}
	post := func(path, token, code string) (int, []byte) {
		body, _ := json.Marshal(map[string]string{"mfa_challenge_token": token, "code": code})
		return env.doHTTP(http.MethodPost, path, "", string(body))
	}
	accessFrom := func(raw []byte) string {
		var a struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.Unmarshal(raw, &a)
		return a.AccessToken
	}

	// 1. First sign-in: enrollment required; nothing on /platform is reachable.
	ch := login()
	if !ch.MFAEnrollmentRequired || ch.MFAChallengeToken == "" {
		t.Fatalf("expected enrollment challenge, got %+v", ch)
	}
	if code, _ := env.doHTTP(http.MethodGet, "/api/v1/platform/organizations", ch.MFAChallengeToken, ""); code != http.StatusUnauthorized {
		t.Fatalf("challenge token used as bearer = %d, want 401", code)
	}
	code, raw := post("/api/v1/auth/mfa/totp/enroll", ch.MFAChallengeToken, "")
	if code != http.StatusOK {
		t.Fatalf("enroll = %d (%s)", code, raw)
	}
	var enr struct {
		Secret        string   `json:"secret"`
		URI           string   `json:"otpauth_uri"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(raw, &enr)
	u, _ := url.Parse(enr.URI)
	if len(enr.RecoveryCodes) != 10 || u.Query().Get("secret") != enr.Secret {
		t.Fatalf("bad enrollment: %s", raw)
	}
	if code, raw := post("/api/v1/auth/mfa/totp/confirm", ch.MFAChallengeToken, "000000"); code != http.StatusUnauthorized || !strings.Contains(string(raw), "MFA_CODE_INVALID") {
		t.Fatalf("wrong confirm code = %d (%s)", code, raw)
	}
	now := time.Now()
	c0, _ := security.TOTPCode(enr.Secret, security.TOTPStep(now))
	code, raw = post("/api/v1/auth/mfa/totp/confirm", ch.MFAChallengeToken, c0)
	if code != http.StatusOK || accessFrom(raw) == "" {
		t.Fatalf("confirm = %d (%s)", code, raw)
	}
	if code, _ := env.doHTTP(http.MethodGet, "/api/v1/platform/organizations", accessFrom(raw), ""); code != http.StatusOK {
		t.Fatalf("platform access after MFA = %d", code)
	}

	// 2. Stored state: encrypted secret, hashed codes, flag set.
	var enabled bool
	var ciphertext []byte
	var unused int
	_ = env.db.QueryRowContext(env.ctx, `SELECT mfa_enabled FROM platform.users WHERE id=$1`, adminID).Scan(&enabled)
	_ = env.db.QueryRowContext(env.ctx, `SELECT secret_ciphertext FROM platform.user_mfa_totp WHERE user_id=$1`, adminID).Scan(&ciphertext)
	_ = env.db.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM platform.user_mfa_recovery_codes WHERE user_id=$1 AND used_at IS NULL AND code_hash NOT LIKE '%-%'`, adminID).Scan(&unused)
	if !enabled || len(ciphertext) == 0 || strings.Contains(string(ciphertext), enr.Secret) || unused != 10 {
		t.Fatalf("stored state: enabled=%v ciphertext=%d plaintext-leak=%v unused=%d", enabled, len(ciphertext), strings.Contains(string(ciphertext), enr.Secret), unused)
	}

	// 3. Later sign-in: replay rejected, next step accepted, then replay of that rejected.
	ch = login()
	if !ch.MFARequired {
		t.Fatalf("enrolled admin must get verify challenge: %+v", ch)
	}
	if code, _ := post("/api/v1/auth/mfa/verify", ch.MFAChallengeToken, c0); code != http.StatusUnauthorized {
		t.Fatalf("replayed code = %d, want 401", code)
	}
	c1, _ := security.TOTPCode(enr.Secret, security.TOTPStep(now)+1)
	if code, raw := post("/api/v1/auth/mfa/verify", ch.MFAChallengeToken, c1); code != http.StatusOK || accessFrom(raw) == "" {
		t.Fatalf("next-step code = %d (%s)", code, raw)
	}
	ch = login()
	if code, _ := post("/api/v1/auth/mfa/verify", ch.MFAChallengeToken, c1); code != http.StatusUnauthorized {
		t.Fatalf("replay of used step = %d, want 401", code)
	}

	// 4. Recovery code: works once.
	if code, raw := post("/api/v1/auth/mfa/verify", ch.MFAChallengeToken, enr.RecoveryCodes[3]); code != http.StatusOK || accessFrom(raw) == "" {
		t.Fatalf("recovery code = %d (%s)", code, raw)
	}
	ch = login()
	if code, _ := post("/api/v1/auth/mfa/verify", ch.MFAChallengeToken, enr.RecoveryCodes[3]); code != http.StatusUnauthorized {
		t.Fatalf("reused recovery code = %d, want 401", code)
	}

	// 5. Five wrong codes destroy the challenge (this one already has 1 failure).
	for i := 0; i < 3; i++ {
		post("/api/v1/auth/mfa/verify", ch.MFAChallengeToken, "123456")
	}
	if code, raw := post("/api/v1/auth/mfa/verify", ch.MFAChallengeToken, "123456"); code != http.StatusUnauthorized || !strings.Contains(string(raw), "MFA_CHALLENGE_INVALID") {
		t.Fatalf("5th failure = %d (%s), want MFA_CHALLENGE_INVALID", code, raw)
	}

	// 6. Audit trail; failed codes are recorded as failures.
	var failedAsFailure int
	_ = env.db.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM platform.audit_logs WHERE action='PLATFORM_ADMIN_MFA_VERIFY_FAILED' AND result='FAILURE' AND target_resource_id=$1`, adminID).Scan(&failedAsFailure)
	if failedAsFailure == 0 {
		t.Errorf("failed MFA attempts must be audited with result FAILURE")
	}
	for _, action := range []string{"PLATFORM_ADMIN_MFA_ENABLED", "PLATFORM_ADMIN_MFA_VERIFY_FAILED", "PLATFORM_ADMIN_MFA_RECOVERY_USED"} {
		var n int
		_ = env.db.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM platform.audit_logs WHERE action=$1 AND target_resource_id=$2`, action, adminID).Scan(&n)
		if n == 0 {
			t.Errorf("missing audit log %s", action)
		}
	}
}
