package application

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

// UserRepository defines consumer-side persistence for platform users and memberships.
type UserRepository interface {
	FindByEmail(ctx context.Context, email string) (*domain.User, error)
	FindByID(ctx context.Context, userID string) (*domain.User, error)
	ListActiveMemberships(ctx context.Context, userID string) ([]domain.Membership, error)
	UpdatePassword(ctx context.Context, userID, passwordHash string, mustChange bool, changedAt time.Time) error
}

// SessionRepository defines consumer-side persistence for revocable rotating refresh sessions.
type SessionRepository interface {
	Create(ctx context.Context, session domain.Session) error
	FindByID(ctx context.Context, sessionID string) (*domain.Session, error)
	FindByRefreshTokenHash(ctx context.Context, hash string) (*domain.Session, error)
	Rotate(ctx context.Context, oldSessionID string, rotatedAt time.Time, newSession domain.Session) error
	RevokeByID(ctx context.Context, sessionID string, revokedAt time.Time) error
	RevokeByTokenFamily(ctx context.Context, familyID string, revokedAt time.Time) error
	RevokeAllByUser(ctx context.Context, userID string, revokedAt time.Time) error
	RevokeOtherByUser(ctx context.Context, userID, keepSessionID string, revokedAt time.Time) error
	RevokeByOrganization(ctx context.Context, organizationID string, revokedAt time.Time) error
	RevokeByUserAndOrganization(ctx context.Context, userID, organizationID string, revokedAt time.Time) error
}

// SessionActivityRepository atomically records trusted server-time activity only
// while the session remains active and inside its current idle window.
type SessionActivityRepository interface {
	TouchActivity(ctx context.Context, sessionID string, now time.Time, idleTimeout time.Duration) (bool, error)
	// MarkUsed records the first authenticated request of a session.
	MarkUsed(ctx context.Context, sessionID string, now time.Time) error
}

// OrganizationStatusChecker resolves the current lifecycle status of an organization
// ("ACTIVE", "TRIAL", "SUSPENDED", "ARCHIVED", etc.) for auth enforcement.
type OrganizationStatusChecker interface {
	GetOrganizationStatus(ctx context.Context, organizationID string) (string, error)
}

// PasswordHasher verifies and hashes passwords using Argon2id.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(password, encodedHash string) (bool, error)
}

// TokenIssuer issues and verifies short-lived JWT access tokens.
type TokenIssuer interface {
	Issue(identity domain.Identity) (token string, expiresInSeconds int, err error)
	Verify(token string) (domain.Identity, error)
}

// PasswordResetTokenRepository persists hashed single-use password reset tokens.
type PasswordResetTokenRepository interface {
	CreateAndSupersede(ctx context.Context, token domain.PasswordResetToken, supersededAt time.Time) error
	ConsumeValid(ctx context.Context, tokenHash string, audience domain.Audience, now time.Time) (*domain.PasswordResetToken, error)
}

// EmailSender sends password recovery emails without exposing raw tokens to logs.
type EmailSender interface {
	Enabled() bool
	SendPasswordReset(ctx context.Context, toEmail, fullName, resetURL string, expiresIn time.Duration) error
}

// AuthAuditEntry captures security-sensitive authentication events for platform.audit_logs.
type AuthAuditEntry struct {
	ActorUserID   string
	ActorEmail    string
	ActorAudience string
	Action        string
	ResourceType  string
	ResourceID    string
	AfterJSON     map[string]any
	RequestID     string
	// Result is "SUCCESS" (default when empty) or "FAILURE" for rejected attempts.
	Result string
}

// AuthAuditLogger records authentication audit events.
type AuthAuditLogger interface {
	RecordAuthAudit(ctx context.Context, entry AuthAuditEntry) error
}

// ForgotPasswordInput holds inputs for initiating password recovery.
type ForgotPasswordInput struct {
	Email       string
	Audience    domain.Audience
	RequestedIP string
	RequestID   string
}

// ResetPasswordInput holds inputs for completing password recovery.
type ResetPasswordInput struct {
	Token       string
	Audience    domain.Audience
	NewPassword string
	RequestID   string
}

// LoginInput holds validated credentials and requested audience for login.
type LoginInput struct {
	Email            string
	Password         string
	Audience         domain.Audience
	OrganizationID   string
	SessionPolicyKey domain.SessionPolicyKey
}

// AuthResult holds the issued token pair and authenticated identity.
type AuthResult struct {
	AccessToken             string
	RefreshToken            string
	ExpiresInSeconds        int
	Identity                domain.Identity
	MustChangePassword      bool
	SessionExpiresAt        time.Time
	IdleExpiresAt           time.Time
	RefreshExpiresAt        time.Time
	RefreshExpiresInSeconds int
	SessionPolicyKey        domain.SessionPolicyKey

	// Set instead of tokens when the password was right but a second factor is still needed.
	MFARequired           bool
	MFAEnrollmentRequired bool
	MFAChallengeToken     string
	MFAChallengeExpiresAt time.Time
}

// MembershipSummary describes an organization membership returned by GET /api/v1/me.
type MembershipSummary struct {
	OrganizationID string         `json:"organization_id"`
	Role           domain.RoleKey `json:"role"`
	RoleKey        domain.RoleKey `json:"role_key"`
}

// MeProfile represents the authenticated user profile returned by GET /api/v1/me.
type MeProfile struct {
	UserID               string              `json:"user_id"`
	Email                string              `json:"email"`
	FullName             string              `json:"full_name"`
	Audience             domain.Audience     `json:"audience"`
	ActiveOrganizationID *string             `json:"active_organization_id"`
	Role                 domain.RoleKey      `json:"role"`
	RoleKey              domain.RoleKey      `json:"role_key"`
	MustChangePassword   bool                `json:"must_change_password"`
	Permissions          []domain.Permission `json:"permissions"`
	Memberships          []MembershipSummary `json:"memberships"`
}

// Service implements authentication, rotating refresh sessions, and identity resolution.
type Service struct {
	users           UserRepository
	sessions        SessionRepository
	resetTokens     PasswordResetTokenRepository
	emailSender     EmailSender
	auditLogger     AuthAuditLogger
	hasher          PasswordHasher
	tokens          TokenIssuer
	orgStatus       OrganizationStatusChecker
	refreshTTL      time.Duration
	sessionPolicies domain.SessionPolicies
	resetTokenTTL   time.Duration
	publicWebURL    string
	now             func() time.Time
	mfa             *mfaConfig
	admins          PlatformAdminStore
}

// NewService constructs an authentication application service.
func NewService(
	users UserRepository,
	sessions SessionRepository,
	hasher PasswordHasher,
	tokens TokenIssuer,
	refreshTTL time.Duration,
) *Service {
	if refreshTTL <= 0 {
		refreshTTL = 7 * 24 * time.Hour
	}
	svc := &Service{
		users:         users,
		sessions:      sessions,
		resetTokens:   NewInMemoryPasswordResetTokenRepository(),
		hasher:        hasher,
		tokens:        tokens,
		refreshTTL:    refreshTTL,
		resetTokenTTL: 15 * time.Minute,
		publicWebURL:  "http://localhost:3000",
		now:           time.Now,
	}
	return svc.WithSessionPolicies(domain.DefaultSessionPolicies())
}

// WithSessionPolicies configures immutable per-application session limits.
func (s *Service) WithSessionPolicies(policies domain.SessionPolicies) *Service {
	if policies == nil || policies.Validate() != nil {
		return s
	}
	copyPolicies := make(domain.SessionPolicies, len(policies))
	for key, policy := range policies {
		copyPolicies[key] = policy
	}
	s.sessionPolicies = copyPolicies
	if signer, ok := s.tokens.(*security.JWTSigner); ok {
		signer.WithAccessTokenTTLResolver(func(identity domain.Identity) time.Duration {
			policy, exists := copyPolicies[identity.SessionPolicyKey]
			if !exists {
				return copyPolicies[domain.SessionPolicyWorkspace].AccessTokenTTL
			}
			return policy.AccessTokenTTL
		})
	}
	return s
}

// WithClock overrides the clock function (for deterministic tests).
func (s *Service) WithClock(now func() time.Time) *Service {
	if now != nil {
		s.now = now
	}
	return s
}

// WithOrganizationStatusChecker wires an organization status checker for enforcing
// SUSPENDED/ARCHIVED rejections during login, refresh, and /me.
func (s *Service) WithOrganizationStatusChecker(c OrganizationStatusChecker) *Service {
	if c != nil {
		s.orgStatus = c
	}
	return s
}

// WithPasswordResetTokens wires a persistent PasswordResetTokenRepository.
func (s *Service) WithPasswordResetTokens(repo PasswordResetTokenRepository) *Service {
	if repo != nil {
		s.resetTokens = repo
	}
	return s
}

// WithEmailSender wires the email sender used for password recovery.
func (s *Service) WithEmailSender(sender EmailSender) *Service {
	s.emailSender = sender
	return s
}

// WithAuthAuditLogger wires an audit logger for password recovery events.
func (s *Service) WithAuthAuditLogger(logger AuthAuditLogger) *Service {
	if logger != nil {
		s.auditLogger = logger
	}
	return s
}

// WithResetConfig configures the public web URL and password reset token TTL.
func (s *Service) WithResetConfig(publicWebURL string, ttl time.Duration) *Service {
	if trimmed := strings.TrimRight(strings.TrimSpace(publicWebURL), "/"); trimmed != "" {
		s.publicWebURL = trimmed
	}
	if ttl > 0 {
		s.resetTokenTTL = ttl
	}
	return s
}

// Login authenticates credentials, validates audience & organization membership, and establishes a session.
func (s *Service) Login(ctx context.Context, in LoginInput) (AuthResult, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" || in.Password == "" {
		return AuthResult{}, domain.ErrInvalidCredentials
	}

	aud := in.Audience
	if aud == "" {
		aud = domain.AudienceShop
	}
	if !aud.Valid() {
		return AuthResult{}, domain.ErrAudienceMismatch
	}
	policyKey, policy, err := s.sessionPolicy(aud, in.SessionPolicyKey)
	if err != nil {
		return AuthResult{}, err
	}

	user, err := s.users.FindByEmail(ctx, email)
	if err != nil {
		return AuthResult{}, err
	}
	if user == nil {
		return AuthResult{}, domain.ErrInvalidCredentials
	}

	ok, err := s.hasher.Verify(in.Password, user.PasswordHash)
	if err != nil || !ok {
		return AuthResult{}, domain.ErrInvalidCredentials
	}

	if !user.IsActive {
		return AuthResult{}, domain.ErrAccountInactive
	}

	role, activeOrgID, err := s.resolveAudienceAndRole(ctx, user, aud, in.OrganizationID)
	if err != nil {
		return AuthResult{}, err
	}

	if aud == domain.AudiencePlatformAdmin {
		if res, handled, err := s.beginPlatformMFA(user, role, activeOrgID, policyKey); handled || err != nil {
			return res, err
		}
	}

	return s.issueSession(ctx, user, aud, role, activeOrgID, policyKey, policy)
}

// issueSession creates the refresh session and access token once every login factor has passed.
func (s *Service) issueSession(
	ctx context.Context,
	user *domain.User,
	aud domain.Audience,
	role domain.RoleKey,
	activeOrgID string,
	policyKey domain.SessionPolicyKey,
	policy domain.SessionPolicy,
) (AuthResult, error) {
	now := s.now().UTC()
	sessionID, err := security.NewUUIDv4()
	if err != nil {
		return AuthResult{}, err
	}
	familyID, err := security.NewUUIDv4()
	if err != nil {
		return AuthResult{}, err
	}
	rawRefresh, err := security.GenerateOpaqueToken(security.DefaultRefreshTokenBytes)
	if err != nil {
		return AuthResult{}, err
	}

	absoluteExpiresAt := now.Add(policy.AbsoluteTimeout)
	refreshExpiresAt := now.Add(max(s.refreshTTL, policy.IdleTimeout))
	if absoluteExpiresAt.Before(refreshExpiresAt) {
		refreshExpiresAt = absoluteExpiresAt
	}
	session := domain.Session{
		ID:                   sessionID,
		UserID:               user.ID,
		Audience:             aud,
		ActiveOrganizationID: activeOrgID,
		TokenFamilyID:        familyID,
		RefreshTokenHash:     security.HashRefreshToken(rawRefresh),
		PolicyKey:            policyKey,
		AbsoluteExpiresAt:    absoluteExpiresAt,
		LastActivityAt:       now,
		PolicyIdleTimeout:    policy.IdleTimeout,
		ExpiresAt:            refreshExpiresAt,
		CreatedAt:            now,
	}
	if err := s.sessions.Create(ctx, session); err != nil {
		return AuthResult{}, err
	}

	identity := domain.Identity{
		UserID:               user.ID,
		SessionID:            session.ID,
		Audience:             aud,
		ActiveOrganizationID: activeOrgID,
		Role:                 role,
		Permissions:          domain.PermissionsForRole(role),
		SessionPolicyKey:     policyKey,
	}

	accessToken, expSec, err := s.tokens.Issue(identity)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:             accessToken,
		RefreshToken:            rawRefresh,
		ExpiresInSeconds:        expSec,
		Identity:                identity,
		MustChangePassword:      user.MustChangePassword,
		SessionExpiresAt:        session.AbsoluteExpiresAt,
		IdleExpiresAt:           session.LastActivityAt.Add(policy.IdleTimeout),
		RefreshExpiresAt:        session.ExpiresAt,
		RefreshExpiresInSeconds: max(0, int(refreshExpiresAt.Sub(now).Seconds())),
		SessionPolicyKey:        policyKey,
	}, nil
}

// Refresh validates a refresh token, enforces reuse detection by revoking the entire token family
// if a rotated or revoked token is replayed, and atomically rotates the session.
func (s *Service) Refresh(ctx context.Context, rawRefreshToken string) (AuthResult, error) {
	return s.refresh(ctx, rawRefreshToken, false)
}

// RefreshSeparate gives an iPhone home screen app its own sign-in. iOS starts it with a copy of the
// browser's cookies; if both used the same token, the second one would look like a thief. The
// browser's token stays valid, and the new sign-in keeps the original time limits.
func (s *Service) RefreshSeparate(ctx context.Context, rawRefreshToken string) (AuthResult, error) {
	return s.refresh(ctx, rawRefreshToken, true)
}

func (s *Service) refresh(ctx context.Context, rawRefreshToken string, separate bool) (AuthResult, error) {
	if strings.TrimSpace(rawRefreshToken) == "" {
		return AuthResult{}, domain.ErrInvalidToken
	}

	hash := security.HashRefreshToken(rawRefreshToken)
	session, err := s.sessions.FindByRefreshTokenHash(ctx, hash)
	if err != nil {
		return AuthResult{}, err
	}
	if session == nil {
		return AuthResult{}, domain.ErrInvalidToken
	}

	now := s.now().UTC()
	policyKey, policy, err := s.sessionPolicy(session.Audience, session.PolicyKey)
	if err != nil {
		return AuthResult{}, err
	}

	// Reuse detection: a revoked token, or one replaced longer ago than the app's short grace period
	// (a page reloaded before the new cookie arrived), revokes the entire family.
	separate = separate && policy.PhoneBrowser
	if separate && (session.RotatedAt != nil || session.RevokedAt != nil) {
		// An outdated copy: this app signs in again, the browser's sign-in is left alone.
		return AuthResult{}, domain.ErrInvalidToken
	}
	// Rotate decides about a replaced token in phone browsers: its successor may never have arrived.
	if session.RevokedAt != nil || (!policy.PhoneBrowser && session.Reused(now, policy.RotationGrace)) {
		_ = s.sessions.RevokeByTokenFamily(ctx, session.TokenFamilyID, now)
		return AuthResult{}, domain.ErrRefreshTokenReused
	}

	unrotated := *session
	unrotated.RotatedAt = nil // within the grace period only the time limits matter
	if err := unrotated.ExpiryError(now, policy); err != nil {
		return AuthResult{}, err
	}
	if !now.Before(session.ExpiresAt) {
		return AuthResult{}, domain.ErrTokenExpired
	}

	user, err := s.users.FindByID(ctx, session.UserID)
	if err != nil {
		return AuthResult{}, err
	}
	if user == nil || !user.IsActive {
		_ = s.sessions.RevokeByTokenFamily(ctx, session.TokenFamilyID, now)
		return AuthResult{}, domain.ErrAccountInactive
	}

	role, activeOrgID, err := s.resolveAudienceAndRole(ctx, user, session.Audience, session.ActiveOrganizationID)
	if err != nil {
		_ = s.sessions.RevokeByTokenFamily(ctx, session.TokenFamilyID, now)
		return AuthResult{}, err
	}

	newSessionID, err := security.NewUUIDv4()
	if err != nil {
		return AuthResult{}, err
	}
	newRawRefresh, err := security.GenerateOpaqueToken(security.DefaultRefreshTokenBytes)
	if err != nil {
		return AuthResult{}, err
	}

	refreshExpiresAt := now.Add(max(s.refreshTTL, policy.IdleTimeout))
	if session.AbsoluteExpiresAt.Before(refreshExpiresAt) {
		refreshExpiresAt = session.AbsoluteExpiresAt
	}
	newSession := domain.Session{
		ID:                   newSessionID,
		UserID:               user.ID,
		Audience:             session.Audience,
		ActiveOrganizationID: activeOrgID,
		TokenFamilyID:        session.TokenFamilyID,
		RefreshTokenHash:     security.HashRefreshToken(newRawRefresh),
		PolicyKey:            policyKey,
		AbsoluteExpiresAt:    session.AbsoluteExpiresAt,
		LastActivityAt:       session.LastActivityAt,
		RotationGrace:        policy.RotationGrace,
		RecoverLostRefresh:   policy.PhoneBrowser,
		PolicyIdleTimeout:    policy.IdleTimeout,
		ExpiresAt:            refreshExpiresAt,
		CreatedAt:            now,
	}

	if separate {
		if newSession.TokenFamilyID, err = security.NewUUIDv4(); err != nil {
			return AuthResult{}, err
		}
		if err := s.sessions.Create(ctx, newSession); err != nil {
			return AuthResult{}, err
		}
		s.recordAuthAudit(ctx, AuthAuditEntry{
			ActorUserID: user.ID, ActorEmail: user.Email, ActorAudience: string(session.Audience),
			Action: "HOME_SCREEN_APP_SIGNED_IN", ResourceType: "session", ResourceID: newSession.ID,
		})
	} else if err := s.sessions.Rotate(ctx, session.ID, now, newSession); err != nil {
		return AuthResult{}, err
	}

	identity := domain.Identity{
		UserID:               user.ID,
		SessionID:            newSession.ID,
		Audience:             session.Audience,
		ActiveOrganizationID: activeOrgID,
		Role:                 role,
		Permissions:          domain.PermissionsForRole(role),
		SessionPolicyKey:     policyKey,
	}

	accessToken, expSec, err := s.tokens.Issue(identity)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:             accessToken,
		RefreshToken:            newRawRefresh,
		ExpiresInSeconds:        expSec,
		Identity:                identity,
		MustChangePassword:      user.MustChangePassword,
		SessionExpiresAt:        session.AbsoluteExpiresAt,
		IdleExpiresAt:           session.LastActivityAt.Add(policy.IdleTimeout),
		RefreshExpiresAt:        newSession.ExpiresAt,
		RefreshExpiresInSeconds: max(0, int(refreshExpiresAt.Sub(now).Seconds())),
		SessionPolicyKey:        policyKey,
	}, nil
}

// ValidateSession verifies that the server-side session referenced by a JWT is still active.
// For platform_admin sessions, it also verifies that the user is still an active platform administrator
// so deactivating a row in platform.platform_admins immediately rejects existing unexpired JWTs.
func (s *Service) ValidateSession(ctx context.Context, sessionID string) error {
	return s.ValidateSessionActivity(ctx, sessionID, false)
}

// ValidateSessionActivity enforces server-time idle/absolute limits and optionally
// advances activity for requests explicitly classified as user-driven.
func (s *Service) ValidateSessionActivity(ctx context.Context, sessionID string, qualifyingActivity bool) error {
	if strings.TrimSpace(sessionID) == "" {
		return domain.ErrInvalidToken
	}
	session, err := s.sessions.FindByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return domain.ErrInvalidToken
	}
	now := s.now().UTC()
	_, policy, err := s.sessionPolicy(session.Audience, session.PolicyKey)
	if err != nil {
		return err
	}
	if err := session.ExpiryError(now, policy); err != nil {
		return err
	}
	activityRepo, ok := s.sessions.(SessionActivityRepository)
	if !ok {
		return errors.New("session repository does not support activity tracking")
	}
	if session.FirstUsedAt == nil {
		if err := activityRepo.MarkUsed(ctx, sessionID, now); err != nil {
			return err
		}
	}
	if qualifyingActivity {
		touched, err := activityRepo.TouchActivity(ctx, sessionID, now, policy.IdleTimeout)
		if err != nil {
			return err
		}
		if !touched {
			// Reload to report the authoritative expiry reason after a concurrent timeout.
			latest, findErr := s.sessions.FindByID(ctx, sessionID)
			if findErr != nil {
				return findErr
			}
			if latest == nil {
				return domain.ErrInvalidToken
			}
			if expiryErr := latest.ExpiryError(now, policy); expiryErr != nil {
				return expiryErr
			}
			return domain.ErrInvalidToken
		}
	}
	if session.Audience == domain.AudiencePlatformAdmin {
		user, err := s.users.FindByID(ctx, session.UserID)
		if err != nil {
			return err
		}
		if user == nil || !user.IsActive || !user.IsPlatformAdmin {
			return domain.ErrInvalidToken
		}
	}
	return nil
}

func (s *Service) sessionPolicy(audience domain.Audience, requested domain.SessionPolicyKey) (domain.SessionPolicyKey, domain.SessionPolicy, error) {
	key := requested
	if audience == domain.AudiencePlatformAdmin {
		key = domain.SessionPolicyHQ
	} else if key == "" {
		key = domain.SessionPolicyWorkspace
	}
	policy, ok := s.sessionPolicies.For(key)
	if !ok {
		return "", domain.SessionPolicy{}, domain.ErrAudienceMismatch
	}
	return key, policy, nil
}

// Logout ends this sign-in: the current session and every token it was refreshed from or into, so
// nothing can be refreshed back to life during the rotation grace period.
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	session, err := s.sessions.FindByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return nil
	}
	return s.sessions.RevokeByTokenFamily(ctx, session.TokenFamilyID, s.now().UTC())
}

// LogoutAll revokes all sessions belonging to the user.
func (s *Service) LogoutAll(ctx context.Context, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	return s.sessions.RevokeAllByUser(ctx, userID, s.now().UTC())
}

// LogoutOther revokes all active sessions for userID except keepSessionID.
func (s *Service) LogoutOther(ctx context.Context, userID, keepSessionID string) error {
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	return s.sessions.RevokeOtherByUser(ctx, strings.TrimSpace(userID), strings.TrimSpace(keepSessionID), s.now().UTC())
}

// CheckPasswordChanged enforces that userID does not have must_change_password=true.
func (s *Service) CheckPasswordChanged(ctx context.Context, userID string) error {
	user, err := s.users.FindByID(ctx, strings.TrimSpace(userID))
	if err != nil {
		return err
	}
	if user == nil {
		return domain.ErrInvalidToken
	}
	if !user.IsActive {
		return domain.ErrAccountInactive
	}
	if user.MustChangePassword {
		return domain.ErrPasswordChangeRequired
	}
	return nil
}

// EmailRecoveryEnabled reports whether automated email password recovery is available.
func (s *Service) EmailRecoveryEnabled() bool {
	return s.emailSender != nil && s.emailSender.Enabled() && s.resetTokens != nil
}

// ForgotPassword initiates password recovery by generating a hashed single-use token,
// superseding prior unused tokens for (user, audience), and dispatching an email.
// Never reveals whether an email exists when email recovery is enabled.
func (s *Service) ForgotPassword(ctx context.Context, in ForgotPasswordInput) error {
	if !s.EmailRecoveryEnabled() {
		return domain.ErrRecoveryEmailUnavailable
	}

	aud := in.Audience
	if aud == "" {
		aud = domain.AudienceShop
	}
	if !aud.Valid() {
		return domain.ErrAudienceMismatch
	}

	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" {
		return nil
	}

	user, err := s.users.FindByEmail(ctx, email)
	if err != nil {
		return err
	}
	if user == nil || !user.IsActive {
		return nil
	}

	if aud == domain.AudiencePlatformAdmin {
		if !user.IsPlatformAdmin {
			return nil
		}
	} else {
		memberships, err := s.users.ListActiveMemberships(ctx, user.ID)
		if err != nil || len(memberships) == 0 {
			return nil
		}
		hasAllowedOrg := false
		for _, m := range memberships {
			if err := s.checkOrganizationAllowed(ctx, m.OrganizationID); err == nil {
				hasAllowedOrg = true
				break
			}
		}
		if !hasAllowedOrg {
			return nil
		}
	}

	rawToken, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return err
	}
	tokID, err := security.NewUUIDv4()
	if err != nil {
		return err
	}

	now := s.now().UTC()
	ttl := s.resetTokenTTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}

	tok := domain.PasswordResetToken{
		ID:          tokID,
		UserID:      user.ID,
		Audience:    aud,
		TokenHash:   security.HashRefreshToken(rawToken),
		ExpiresAt:   now.Add(ttl),
		RequestedIP: strings.TrimSpace(in.RequestedIP),
		CreatedAt:   now,
	}
	if err := s.resetTokens.CreateAndSupersede(ctx, tok, now); err != nil {
		return err
	}

	baseURL := strings.TrimRight(strings.TrimSpace(s.publicWebURL), "/")
	if baseURL == "" {
		baseURL = "http://localhost:3000"
	}
	resetURL := fmt.Sprintf("%s/reset-password?token=%s&audience=%s",
		baseURL,
		url.QueryEscape(rawToken),
		url.QueryEscape(string(aud)),
	)

	// Send safely without exposing raw token or account existence on transient delivery errors.
	_ = s.emailSender.SendPasswordReset(ctx, user.Email, user.FullName, resetURL, ttl)

	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID:   user.ID,
		ActorEmail:    user.Email,
		ActorAudience: string(aud),
		Action:        "PASSWORD_RESET_REQUESTED",
		ResourceType:  "user",
		ResourceID:    user.ID,
		AfterJSON: map[string]any{
			"audience": string(aud),
			"token_id": tokID,
		},
		RequestID: in.RequestID,
	})
	return nil
}

// ResetPassword atomically consumes a valid single-use reset token, verifies user and organization
// status, updates the Argon2id hash, clears must_change_password, revokes all sessions, and audits.
func (s *Service) ResetPassword(ctx context.Context, in ResetPasswordInput) error {
	if s.resetTokens == nil {
		return domain.ErrInvalidResetToken
	}

	aud := in.Audience
	if aud == "" {
		aud = domain.AudienceShop
	}
	if !aud.Valid() {
		return domain.ErrAudienceMismatch
	}

	rawToken := strings.TrimSpace(in.Token)
	if rawToken == "" {
		return domain.ErrInvalidResetToken
	}

	if err := domain.ValidatePasswordStrength(in.NewPassword); err != nil {
		return err
	}

	now := s.now().UTC()
	tok, err := s.resetTokens.ConsumeValid(ctx, security.HashRefreshToken(rawToken), aud, now)
	if err != nil {
		return err
	}
	if tok == nil {
		return domain.ErrInvalidResetToken
	}

	user, err := s.users.FindByID(ctx, tok.UserID)
	if err != nil {
		return err
	}
	if user == nil || !user.IsActive {
		return domain.ErrAccountInactive
	}

	if aud == domain.AudiencePlatformAdmin {
		if !user.IsPlatformAdmin {
			return domain.ErrForbidden
		}
	} else {
		memberships, err := s.users.ListActiveMemberships(ctx, user.ID)
		if err != nil {
			return err
		}
		if len(memberships) == 0 {
			return domain.ErrForbidden
		}
		var lastStatusErr error
		hasAllowedOrg := false
		for _, m := range memberships {
			if statusErr := s.checkOrganizationAllowed(ctx, m.OrganizationID); statusErr == nil {
				hasAllowedOrg = true
				break
			} else {
				lastStatusErr = statusErr
			}
		}
		if !hasAllowedOrg {
			if lastStatusErr != nil {
				return lastStatusErr
			}
			return domain.ErrForbidden
		}
	}

	hash, err := s.hasher.Hash(in.NewPassword)
	if err != nil {
		return err
	}
	if err := s.users.UpdatePassword(ctx, user.ID, hash, false, now); err != nil {
		return err
	}
	if err := s.sessions.RevokeAllByUser(ctx, user.ID, now); err != nil {
		return err
	}

	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID:   user.ID,
		ActorEmail:    user.Email,
		ActorAudience: string(aud),
		Action:        "PASSWORD_RESET_COMPLETED",
		ResourceType:  "user",
		ResourceID:    user.ID,
		AfterJSON: map[string]any{
			"audience":             string(aud),
			"must_change_password": false,
			"sessions_revoked":     true,
		},
		RequestID: in.RequestID,
	})
	return nil
}

func (s *Service) recordAuthAudit(ctx context.Context, entry AuthAuditEntry) {
	if s.auditLogger == nil {
		return
	}
	_ = s.auditLogger.RecordAuthAudit(ctx, entry)
}

// RevokeOrganizationSessions revokes all active refresh sessions scoped to organizationID,
// preserving unrelated organization sessions for multi-org users.
func (s *Service) RevokeOrganizationSessions(ctx context.Context, organizationID string) error {
	if strings.TrimSpace(organizationID) == "" {
		return nil
	}
	return s.sessions.RevokeByOrganization(ctx, organizationID, s.now().UTC())
}

// RevokeUserOrganizationSessions revokes all active refresh sessions for userID scoped to organizationID.
func (s *Service) RevokeUserOrganizationSessions(ctx context.Context, userID, organizationID string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(organizationID) == "" {
		return nil
	}
	return s.sessions.RevokeByUserAndOrganization(ctx, userID, organizationID, s.now().UTC())
}

// ChangePassword validates currentPassword, enforces strong password policy on newPassword,
// updates the Argon2id hash, clears must_change_password, and revokes all other sessions for the user.
func (s *Service) ChangePassword(ctx context.Context, userID, currentSessionID, currentPassword, newPassword string) error {
	user, err := s.users.FindByID(ctx, strings.TrimSpace(userID))
	if err != nil {
		return err
	}
	if user == nil {
		return domain.ErrInvalidToken
	}
	if !user.IsActive {
		return domain.ErrAccountInactive
	}
	ok, err := s.hasher.Verify(currentPassword, user.PasswordHash)
	if err != nil || !ok {
		return domain.ErrInvalidCredentials
	}
	if err := domain.ValidatePasswordStrength(newPassword); err != nil {
		return err
	}
	hash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	if err := s.users.UpdatePassword(ctx, user.ID, hash, false, now); err != nil {
		return err
	}
	if err := s.sessions.RevokeOtherByUser(ctx, user.ID, currentSessionID, now); err != nil {
		return err
	}
	return nil
}

// ResetUserPassword sets a new password for userID (used by platform admin owner password reset),
// marks must_change_password, and revokes all active sessions for that user.
func (s *Service) ResetUserPassword(ctx context.Context, userID, rawPassword string, mustChange bool) error {
	if err := domain.ValidatePasswordStrength(rawPassword); err != nil {
		return err
	}
	hash, err := s.hasher.Hash(rawPassword)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	if err := s.users.UpdatePassword(ctx, strings.TrimSpace(userID), hash, mustChange, now); err != nil {
		return err
	}
	return s.sessions.RevokeAllByUser(ctx, strings.TrimSpace(userID), now)
}

// Me returns the authenticated user's profile, active organization, role, permissions, and memberships.
func (s *Service) Me(ctx context.Context, identity domain.Identity) (MeProfile, error) {
	user, err := s.users.FindByID(ctx, identity.UserID)
	if err != nil {
		return MeProfile{}, err
	}
	if user == nil {
		return MeProfile{}, domain.ErrInvalidToken
	}
	if !user.IsActive {
		return MeProfile{}, domain.ErrAccountInactive
	}
	if identity.Audience == domain.AudiencePlatformAdmin && !user.IsPlatformAdmin {
		return MeProfile{}, domain.ErrForbidden
	}

	memberships, err := s.users.ListActiveMemberships(ctx, user.ID)
	if err != nil {
		return MeProfile{}, err
	}

	if identity.Audience == domain.AudienceShop && strings.TrimSpace(identity.ActiveOrganizationID) != "" {
		hasActiveMembership := false
		for _, m := range memberships {
			if m.OrganizationID == identity.ActiveOrganizationID {
				hasActiveMembership = true
				break
			}
		}
		if !hasActiveMembership {
			return MeProfile{}, domain.ErrForbidden
		}
		if err := s.checkOrganizationAllowed(ctx, identity.ActiveOrganizationID); err != nil {
			return MeProfile{}, err
		}
	}

	summaries := make([]MembershipSummary, 0, len(memberships))
	for _, m := range memberships {
		summaries = append(summaries, MembershipSummary{
			OrganizationID: m.OrganizationID,
			Role:           m.RoleKey,
			RoleKey:        m.RoleKey,
		})
	}

	var activeOrg *string
	if identity.ActiveOrganizationID != "" {
		org := identity.ActiveOrganizationID
		activeOrg = &org
	}

	perms := identity.Permissions
	if len(perms) == 0 {
		perms = domain.PermissionsForRole(identity.Role)
	}

	return MeProfile{
		UserID:               user.ID,
		Email:                user.Email,
		FullName:             user.FullName,
		Audience:             identity.Audience,
		ActiveOrganizationID: activeOrg,
		Role:                 identity.Role,
		RoleKey:              identity.Role,
		MustChangePassword:   user.MustChangePassword,
		Permissions:          perms,
		Memberships:          summaries,
	}, nil
}

func (s *Service) checkOrganizationAllowed(ctx context.Context, orgID string) error {
	if s.orgStatus == nil || strings.TrimSpace(orgID) == "" {
		return nil
	}
	status, err := s.orgStatus.GetOrganizationStatus(ctx, orgID)
	if err != nil {
		return err
	}
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "SUSPENDED":
		return domain.ErrOrganizationSuspended
	case "ARCHIVED":
		return domain.ErrOrganizationArchived
	default:
		return nil
	}
}

func (s *Service) resolveAudienceAndRole(
	ctx context.Context,
	user *domain.User,
	aud domain.Audience,
	preferredOrgID string,
) (domain.RoleKey, string, error) {
	switch aud {
	case domain.AudiencePlatformAdmin:
		if !user.IsPlatformAdmin {
			return "", "", domain.ErrAudienceMismatch
		}
		return domain.RolePlatformAdmin, "", nil

	case domain.AudienceShop:
		memberships, err := s.users.ListActiveMemberships(ctx, user.ID)
		if err != nil {
			return "", "", err
		}
		if len(memberships) == 0 {
			return "", "", domain.ErrForbidden
		}
		var chosen domain.Membership
		if preferredOrgID != "" {
			found := false
			for _, m := range memberships {
				if m.OrganizationID == preferredOrgID {
					chosen = m
					found = true
					break
				}
			}
			if !found {
				return "", "", domain.ErrForbidden
			}
		} else {
			chosen = memberships[0]
		}
		if err := s.checkOrganizationAllowed(ctx, chosen.OrganizationID); err != nil {
			return "", "", err
		}
		return chosen.RoleKey, chosen.OrganizationID, nil

	default:
		return "", "", domain.ErrAudienceMismatch
	}
}
