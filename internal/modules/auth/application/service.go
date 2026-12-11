package application

import (
	"context"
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

// LoginInput holds validated credentials and requested audience for login.
type LoginInput struct {
	Email          string
	Password       string
	Audience       domain.Audience
	OrganizationID string
}

// AuthResult holds the issued token pair and authenticated identity.
type AuthResult struct {
	AccessToken      string
	RefreshToken     string
	ExpiresInSeconds int
	Identity         domain.Identity
}

// MembershipSummary describes an organization membership returned by GET /api/v1/me.
type MembershipSummary struct {
	OrganizationID string         `json:"organization_id"`
	Role           domain.RoleKey `json:"role"`
}

// MeProfile represents the authenticated user profile returned by GET /api/v1/me.
type MeProfile struct {
	UserID               string              `json:"user_id"`
	Email                string              `json:"email"`
	FullName             string              `json:"full_name"`
	Audience             domain.Audience     `json:"audience"`
	ActiveOrganizationID *string             `json:"active_organization_id"`
	Role                 domain.RoleKey      `json:"role"`
	Permissions          []domain.Permission `json:"permissions"`
	Memberships          []MembershipSummary `json:"memberships"`
}

// Service implements authentication, rotating refresh sessions, and identity resolution.
type Service struct {
	users      UserRepository
	sessions   SessionRepository
	hasher     PasswordHasher
	tokens     TokenIssuer
	refreshTTL time.Duration
	now        func() time.Time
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
	return &Service{
		users:      users,
		sessions:   sessions,
		hasher:     hasher,
		tokens:     tokens,
		refreshTTL: refreshTTL,
		now:        time.Now,
	}
}

// WithClock overrides the clock function (for deterministic tests).
func (s *Service) WithClock(now func() time.Time) *Service {
	if now != nil {
		s.now = now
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

	session := domain.Session{
		ID:                   sessionID,
		UserID:               user.ID,
		Audience:             aud,
		ActiveOrganizationID: activeOrgID,
		TokenFamilyID:        familyID,
		RefreshTokenHash:     security.HashRefreshToken(rawRefresh),
		ExpiresAt:            now.Add(s.refreshTTL),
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
	}

	accessToken, expSec, err := s.tokens.Issue(identity)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:      accessToken,
		RefreshToken:     rawRefresh,
		ExpiresInSeconds: expSec,
		Identity:         identity,
	}, nil
}

// Refresh validates a refresh token, enforces reuse detection by revoking the entire token family
// if a rotated or revoked token is replayed, and atomically rotates the session.
func (s *Service) Refresh(ctx context.Context, rawRefreshToken string) (AuthResult, error) {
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

	// Reuse detection: any presentation of an already rotated or revoked token revokes the entire family.
	if session.RotatedAt != nil || session.RevokedAt != nil {
		_ = s.sessions.RevokeByTokenFamily(ctx, session.TokenFamilyID, now)
		return AuthResult{}, domain.ErrRefreshTokenReused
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

	newSession := domain.Session{
		ID:                   newSessionID,
		UserID:               user.ID,
		Audience:             session.Audience,
		ActiveOrganizationID: activeOrgID,
		TokenFamilyID:        session.TokenFamilyID,
		RefreshTokenHash:     security.HashRefreshToken(newRawRefresh),
		ExpiresAt:            now.Add(s.refreshTTL),
		CreatedAt:            now,
	}

	if err := s.sessions.Rotate(ctx, session.ID, now, newSession); err != nil {
		return AuthResult{}, err
	}

	identity := domain.Identity{
		UserID:               user.ID,
		SessionID:            newSession.ID,
		Audience:             session.Audience,
		ActiveOrganizationID: activeOrgID,
		Role:                 role,
		Permissions:          domain.PermissionsForRole(role),
	}

	accessToken, expSec, err := s.tokens.Issue(identity)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:      accessToken,
		RefreshToken:     newRawRefresh,
		ExpiresInSeconds: expSec,
		Identity:         identity,
	}, nil
}

// ValidateSession verifies that the server-side session referenced by a JWT is still active.
func (s *Service) ValidateSession(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return domain.ErrInvalidToken
	}
	session, err := s.sessions.FindByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil || !session.IsActive(s.now().UTC()) {
		return domain.ErrInvalidToken
	}
	return nil
}

// Logout revokes the current session.
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return s.sessions.RevokeByID(ctx, sessionID, s.now().UTC())
}

// LogoutAll revokes all sessions belonging to the user.
func (s *Service) LogoutAll(ctx context.Context, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	return s.sessions.RevokeAllByUser(ctx, userID, s.now().UTC())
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

	memberships, err := s.users.ListActiveMemberships(ctx, user.ID)
	if err != nil {
		return MeProfile{}, err
	}

	summaries := make([]MembershipSummary, 0, len(memberships))
	for _, m := range memberships {
		summaries = append(summaries, MembershipSummary{
			OrganizationID: m.OrganizationID,
			Role:           m.RoleKey,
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
		Permissions:          perms,
		Memberships:          summaries,
	}, nil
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
		if preferredOrgID != "" {
			for _, m := range memberships {
				if m.OrganizationID == preferredOrgID {
					return m.RoleKey, m.OrganizationID, nil
				}
			}
			return "", "", domain.ErrForbidden
		}
		return memberships[0].RoleKey, memberships[0].OrganizationID, nil

	default:
		return "", "", domain.ErrAudienceMismatch
	}
}
