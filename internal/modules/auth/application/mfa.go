package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

// Two-step sign-in (TOTP, RFC 6238) for HQ platform administrators (SEC-T401-01).
//
// Flow: a correct password returns a short-lived challenge token instead of a session.
//   - Enrolled admin:  POST /auth/mfa/verify {challenge, code or recovery code} -> session.
//   - Not enrolled and MFA required: POST /auth/mfa/totp/enroll {challenge} -> secret, QR URI,
//     10 recovery codes; then POST /auth/mfa/totp/confirm {challenge, code} -> enabled + session.
// Challenges live in memory (single API instance), expire after 5 minutes and allow 5 wrong codes.

const (
	mfaChallengeTTL      = 5 * time.Minute
	mfaMaxAttempts       = 5
	mfaMaxChallenges     = 10000
	mfaPurposeVerify     = "verify"
	mfaPurposeEnroll     = "enroll"
	mfaIssuer            = "Tevvit HQ"
	AuditMFAEnabled      = "PLATFORM_ADMIN_MFA_ENABLED"
	AuditMFAVerifyFailed = "PLATFORM_ADMIN_MFA_VERIFY_FAILED"
	AuditMFARecoveryUsed = "PLATFORM_ADMIN_MFA_RECOVERY_USED"
	AuditMFAReset        = "PLATFORM_ADMIN_MFA_RESET"
)

// TOTPRecord is a stored authenticator secret.
type TOTPRecord struct {
	UserID           string
	SecretCiphertext []byte
	SecretNonce      []byte
	KeyVersion       int16
	VerifiedAt       *time.Time
	LastUsedStep     *int64
}

// MFAStore persists TOTP secrets and recovery codes.
type MFAStore interface {
	GetTOTP(ctx context.Context, userID string) (*TOTPRecord, error)
	// SavePendingTOTP stores an unverified secret and replaces all recovery codes. It must fail
	// with domain.ErrMFAAlreadyEnabled if a verified secret already exists.
	SavePendingTOTP(ctx context.Context, rec TOTPRecord, recoveryCodeHashes []string, now time.Time) error
	// ConfirmTOTP marks the secret verified, records step as used and sets users.mfa_enabled.
	ConfirmTOTP(ctx context.Context, userID string, step int64, now time.Time) error
	// UseTOTPStep atomically records step if it is greater than the last used step (anti-replay).
	UseTOTPStep(ctx context.Context, userID string, step int64, now time.Time) (bool, error)
	// UseRecoveryCode marks an unused code as used; false if no unused code matches.
	UseRecoveryCode(ctx context.Context, userID, codeHash string, now time.Time) (bool, error)
	CountUnusedRecoveryCodes(ctx context.Context, userID string) (int, error)
	// ResetMFA removes the secret and codes and clears users.mfa_enabled.
	ResetMFA(ctx context.Context, userID string, now time.Time) error
}

type mfaConfig struct {
	store      MFAStore
	cipher     *security.MFACipher
	required   bool
	mu         sync.Mutex
	challenges map[string]*mfaChallenge
}

type mfaChallenge struct {
	userID      string
	email       string
	role        domain.RoleKey
	activeOrgID string
	policyKey   domain.SessionPolicyKey
	purpose     string
	expiresAt   time.Time
	attempts    int
}

// WithPlatformMFA enables two-step sign-in for HQ admins. When required is true (staging and
// production), an admin without an authenticator must enroll before receiving any session.
func (s *Service) WithPlatformMFA(store MFAStore, cipher *security.MFACipher, required bool) *Service {
	if store != nil && cipher != nil {
		s.mfa = &mfaConfig{store: store, cipher: cipher, required: required, challenges: map[string]*mfaChallenge{}}
	}
	return s
}

// PlatformMFAEnabled reports whether the MFA endpoints are usable.
func (s *Service) PlatformMFAEnabled() bool { return s.mfa != nil }

// MFAEnrollment is returned once, at enrollment. The secret and codes are never shown again.
type MFAEnrollment struct {
	Secret          string   `json:"secret"`
	ProvisioningURI string   `json:"otpauth_uri"`
	RecoveryCodes   []string `json:"recovery_codes"`
}

func hashChallenge(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// beginPlatformMFA returns handled=true with a challenge result when a second factor is needed.
func (s *Service) beginPlatformMFA(user *domain.User, role domain.RoleKey, activeOrgID string, policyKey domain.SessionPolicyKey) (AuthResult, bool, error) {
	if s.mfa == nil {
		if user.MFAEnabled {
			return AuthResult{}, true, domain.ErrMFAUnavailable
		}
		return AuthResult{}, false, nil
	}
	purpose := mfaPurposeVerify
	if !user.MFAEnabled {
		if !s.mfa.required {
			return AuthResult{}, false, nil
		}
		purpose = mfaPurposeEnroll
	}
	token, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return AuthResult{}, true, err
	}
	now := s.now().UTC()
	ch := &mfaChallenge{
		userID: user.ID, email: user.Email, role: role, activeOrgID: activeOrgID,
		policyKey: policyKey, purpose: purpose, expiresAt: now.Add(mfaChallengeTTL),
	}
	s.mfa.mu.Lock()
	if len(s.mfa.challenges) >= mfaMaxChallenges {
		for k, c := range s.mfa.challenges {
			if !now.Before(c.expiresAt) {
				delete(s.mfa.challenges, k)
			}
		}
	}
	if len(s.mfa.challenges) >= mfaMaxChallenges {
		s.mfa.mu.Unlock()
		return AuthResult{}, true, domain.ErrMFAChallengeInvalid
	}
	s.mfa.challenges[hashChallenge(token)] = ch
	s.mfa.mu.Unlock()

	return AuthResult{
		MFARequired:           purpose == mfaPurposeVerify,
		MFAEnrollmentRequired: purpose == mfaPurposeEnroll,
		MFAChallengeToken:     token,
		MFAChallengeExpiresAt: ch.expiresAt,
	}, true, nil
}

// challenge returns a copy of a live challenge with the given purpose.
func (s *Service) challenge(token, purpose string) (mfaChallenge, error) {
	if s.mfa == nil {
		return mfaChallenge{}, domain.ErrMFAUnavailable
	}
	key := hashChallenge(strings.TrimSpace(token))
	s.mfa.mu.Lock()
	defer s.mfa.mu.Unlock()
	ch, ok := s.mfa.challenges[key]
	if !ok || ch.purpose != purpose {
		return mfaChallenge{}, domain.ErrMFAChallengeInvalid
	}
	if !s.now().UTC().Before(ch.expiresAt) {
		delete(s.mfa.challenges, key)
		return mfaChallenge{}, domain.ErrMFAChallengeInvalid
	}
	return *ch, nil
}

func (s *Service) consumeChallenge(token string) {
	s.mfa.mu.Lock()
	delete(s.mfa.challenges, hashChallenge(strings.TrimSpace(token)))
	s.mfa.mu.Unlock()
}

// failChallenge counts a wrong code; the challenge is destroyed after mfaMaxAttempts.
func (s *Service) failChallenge(ctx context.Context, token string, ch mfaChallenge, requestID string) error {
	key := hashChallenge(strings.TrimSpace(token))
	s.mfa.mu.Lock()
	exhausted := false
	if live, ok := s.mfa.challenges[key]; ok {
		live.attempts++
		if live.attempts >= mfaMaxAttempts {
			delete(s.mfa.challenges, key)
			exhausted = true
		}
	}
	s.mfa.mu.Unlock()
	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID: ch.userID, ActorEmail: ch.email, ActorAudience: string(domain.AudiencePlatformAdmin),
		Action: AuditMFAVerifyFailed, ResourceType: "user", ResourceID: ch.userID, RequestID: requestID, Result: "FAILURE",
		AfterJSON: map[string]any{"challenge_exhausted": exhausted},
	})
	if exhausted {
		return domain.ErrMFAChallengeInvalid
	}
	return domain.ErrMFACodeInvalid
}

func (s *Service) finishMFALogin(ctx context.Context, ch mfaChallenge) (AuthResult, error) {
	user, err := s.users.FindByID(ctx, ch.userID)
	if err != nil {
		return AuthResult{}, err
	}
	if user == nil || !user.IsActive || !user.IsPlatformAdmin {
		return AuthResult{}, domain.ErrInvalidCredentials
	}
	policyKey, policy, err := s.sessionPolicy(domain.AudiencePlatformAdmin, ch.policyKey)
	if err != nil {
		return AuthResult{}, err
	}
	return s.issueSession(ctx, user, domain.AudiencePlatformAdmin, ch.role, ch.activeOrgID, policyKey, policy)
}

// EnrollTOTP creates (or recreates, until confirmed) the admin's authenticator secret.
func (s *Service) EnrollTOTP(ctx context.Context, challengeToken string) (MFAEnrollment, error) {
	ch, err := s.challenge(challengeToken, mfaPurposeEnroll)
	if err != nil {
		return MFAEnrollment{}, err
	}
	secret, err := security.NewTOTPSecret()
	if err != nil {
		return MFAEnrollment{}, err
	}
	codes, err := security.NewRecoveryCodes(security.RecoveryCodes)
	if err != nil {
		return MFAEnrollment{}, err
	}
	ct, nonce, err := s.mfa.cipher.Encrypt(ch.userID, secret)
	if err != nil {
		return MFAEnrollment{}, err
	}
	hashes := make([]string, len(codes))
	for i, c := range codes {
		hashes[i] = s.mfa.cipher.HashRecoveryCode(ch.userID, c)
	}
	if err := s.mfa.store.SavePendingTOTP(ctx, TOTPRecord{
		UserID: ch.userID, SecretCiphertext: ct, SecretNonce: nonce, KeyVersion: s.mfa.cipher.KeyVersion,
	}, hashes, s.now().UTC()); err != nil {
		return MFAEnrollment{}, err
	}
	return MFAEnrollment{
		Secret:          secret,
		ProvisioningURI: security.TOTPProvisioningURI(mfaIssuer, ch.email, secret),
		RecoveryCodes:   codes,
	}, nil
}

// ConfirmTOTP checks the first code from the authenticator, enables MFA and signs the admin in.
func (s *Service) ConfirmTOTP(ctx context.Context, challengeToken, code, requestID string) (AuthResult, error) {
	ch, err := s.challenge(challengeToken, mfaPurposeEnroll)
	if err != nil {
		return AuthResult{}, err
	}
	rec, err := s.mfa.store.GetTOTP(ctx, ch.userID)
	if err != nil {
		return AuthResult{}, err
	}
	if rec == nil {
		return AuthResult{}, domain.ErrMFACodeInvalid
	}
	if rec.VerifiedAt != nil {
		return AuthResult{}, domain.ErrMFAAlreadyEnabled
	}
	secret, err := s.mfa.cipher.Decrypt(ch.userID, rec.SecretCiphertext, rec.SecretNonce)
	if err != nil {
		return AuthResult{}, err
	}
	now := s.now().UTC()
	step, ok := security.MatchTOTP(secret, code, now)
	if !ok {
		return AuthResult{}, s.failChallenge(ctx, challengeToken, ch, requestID)
	}
	if err := s.mfa.store.ConfirmTOTP(ctx, ch.userID, step, now); err != nil {
		return AuthResult{}, err
	}
	s.consumeChallenge(challengeToken)
	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID: ch.userID, ActorEmail: ch.email, ActorAudience: string(domain.AudiencePlatformAdmin),
		Action: AuditMFAEnabled, ResourceType: "user", ResourceID: ch.userID, RequestID: requestID,
	})
	return s.finishMFALogin(ctx, ch)
}

// VerifyMFA accepts a 6-digit authenticator code or a single-use recovery code.
// Using a recovery code signs out the admin's other sessions.
func (s *Service) VerifyMFA(ctx context.Context, challengeToken, code, requestID string) (AuthResult, error) {
	ch, err := s.challenge(challengeToken, mfaPurposeVerify)
	if err != nil {
		return AuthResult{}, err
	}
	now := s.now().UTC()
	code = strings.TrimSpace(code)

	if isSixDigits(code) {
		rec, err := s.mfa.store.GetTOTP(ctx, ch.userID)
		if err != nil {
			return AuthResult{}, err
		}
		if rec == nil || rec.VerifiedAt == nil {
			return AuthResult{}, s.failChallenge(ctx, challengeToken, ch, requestID)
		}
		secret, err := s.mfa.cipher.Decrypt(ch.userID, rec.SecretCiphertext, rec.SecretNonce)
		if err != nil {
			return AuthResult{}, err
		}
		step, ok := security.MatchTOTP(secret, code, now)
		if !ok {
			return AuthResult{}, s.failChallenge(ctx, challengeToken, ch, requestID)
		}
		fresh, err := s.mfa.store.UseTOTPStep(ctx, ch.userID, step, now)
		if err != nil {
			return AuthResult{}, err
		}
		if !fresh { // replayed code
			return AuthResult{}, s.failChallenge(ctx, challengeToken, ch, requestID)
		}
		s.consumeChallenge(challengeToken)
		return s.finishMFALogin(ctx, ch)
	}

	if len(security.NormalizeRecoveryCode(code)) != 10 {
		return AuthResult{}, s.failChallenge(ctx, challengeToken, ch, requestID)
	}
	used, err := s.mfa.store.UseRecoveryCode(ctx, ch.userID, s.mfa.cipher.HashRecoveryCode(ch.userID, code), now)
	if err != nil {
		return AuthResult{}, err
	}
	if !used {
		return AuthResult{}, s.failChallenge(ctx, challengeToken, ch, requestID)
	}
	s.consumeChallenge(challengeToken)
	if err := s.sessions.RevokeAllByUser(ctx, ch.userID, now); err != nil {
		return AuthResult{}, err
	}
	remaining, _ := s.mfa.store.CountUnusedRecoveryCodes(ctx, ch.userID)
	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID: ch.userID, ActorEmail: ch.email, ActorAudience: string(domain.AudiencePlatformAdmin),
		Action: AuditMFARecoveryUsed, ResourceType: "user", ResourceID: ch.userID, RequestID: requestID,
		AfterJSON: map[string]any{"recovery_codes_remaining": remaining},
	})
	return s.finishMFALogin(ctx, ch)
}

// ResetUserMFA removes another admin's authenticator (for a lost phone) and signs them out.
// Their next sign-in requires enrolling again.
func (s *Service) ResetUserMFA(ctx context.Context, actor domain.Identity, targetUserID, requestID string) error {
	if s.mfa == nil {
		return domain.ErrMFAUnavailable
	}
	if strings.TrimSpace(targetUserID) == "" || targetUserID == actor.UserID {
		return domain.ErrForbidden
	}
	now := s.now().UTC()
	if err := s.mfa.store.ResetMFA(ctx, targetUserID, now); err != nil {
		return err
	}
	if err := s.sessions.RevokeAllByUser(ctx, targetUserID, now); err != nil {
		return err
	}
	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID: actor.UserID, ActorAudience: string(actor.Audience),
		Action: AuditMFAReset, ResourceType: "user", ResourceID: targetUserID, RequestID: requestID,
	})
	return nil
}

func isSixDigits(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
