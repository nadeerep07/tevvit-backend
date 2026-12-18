package application

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

// Audit actions for HQ administrator management.
const (
	AuditPlatformAdminInvited     = "PLATFORM_ADMIN_INVITED"
	AuditPlatformAdminDeactivated = "PLATFORM_ADMIN_DEACTIVATED"
	AuditPlatformAdminReactivated = "PLATFORM_ADMIN_REACTIVATED"
)

// PlatformAdminSummary is one row of the HQ administrator roster.
type PlatformAdminSummary struct {
	UserID             string     `json:"user_id"`
	Email              string     `json:"email"`
	FullName           string     `json:"full_name"`
	AdminRole          string     `json:"admin_role"`
	IsActive           bool       `json:"is_active"`
	MFAEnabled         bool       `json:"mfa_enabled"`
	MustChangePassword bool       `json:"must_change_password"`
	LastSignInAt       *time.Time `json:"last_sign_in_at"`
	CreatedAt          time.Time  `json:"created_at"`
}

// NewPlatformAdmin is the record written when an HQ administrator is invited.
type NewPlatformAdmin struct {
	Email        string
	FullName     string
	PasswordHash string
	CreatedAt    time.Time
}

// PlatformAdminStore persists the HQ administrator roster.
type PlatformAdminStore interface {
	ListPlatformAdmins(ctx context.Context) ([]PlatformAdminSummary, error)
	// CreatePlatformAdmin returns domain.ErrEmailInUse when the email already has an account.
	CreatePlatformAdmin(ctx context.Context, in NewPlatformAdmin) (PlatformAdminSummary, error)
	// SetPlatformAdminActive must refuse (domain.ErrLastPlatformAdmin) to leave zero active
	// administrators, atomically with concurrent calls.
	SetPlatformAdminActive(ctx context.Context, userID string, active bool, now time.Time) (PlatformAdminSummary, error)
}

// WithPlatformAdminStore enables HQ administrator management.
func (s *Service) WithPlatformAdminStore(store PlatformAdminStore) *Service {
	s.admins = store
	return s
}

// ListPlatformAdmins returns every HQ administrator, active first.
func (s *Service) ListPlatformAdmins(ctx context.Context) ([]PlatformAdminSummary, error) {
	if s.admins == nil {
		return nil, domain.ErrAdminManagementDisabled
	}
	return s.admins.ListPlatformAdmins(ctx)
}

// InvitePlatformAdmin creates an HQ administrator with a one-time temporary password. The new
// admin must change it at first sign-in and (when MFA is required) set up two-step sign-in.
func (s *Service) InvitePlatformAdmin(ctx context.Context, actor domain.Identity, email, fullName, requestID string) (PlatformAdminSummary, string, error) {
	if s.admins == nil {
		return PlatformAdminSummary{}, "", domain.ErrAdminManagementDisabled
	}
	email = strings.ToLower(strings.TrimSpace(email))
	fullName = strings.TrimSpace(fullName)
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || len(email) > 254 {
		return PlatformAdminSummary{}, "", fmt.Errorf("%w: a valid email is required", domain.ErrInvalidInput)
	}
	if fullName == "" || len(fullName) > 120 {
		return PlatformAdminSummary{}, "", fmt.Errorf("%w: full name is required (max 120 characters)", domain.ErrInvalidInput)
	}
	temp, err := temporaryPassword(16)
	if err != nil {
		return PlatformAdminSummary{}, "", err
	}
	hash, err := s.hasher.Hash(temp)
	if err != nil {
		return PlatformAdminSummary{}, "", err
	}
	admin, err := s.admins.CreatePlatformAdmin(ctx, NewPlatformAdmin{
		Email: email, FullName: fullName, PasswordHash: hash, CreatedAt: s.now().UTC(),
	})
	if err != nil {
		return PlatformAdminSummary{}, "", err
	}
	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID: actor.UserID, ActorAudience: string(actor.Audience),
		Action: AuditPlatformAdminInvited, ResourceType: "platform_admin", ResourceID: admin.UserID, RequestID: requestID,
		AfterJSON: map[string]any{"email": admin.Email, "full_name": admin.FullName},
	})
	return admin, temp, nil
}

// SetPlatformAdminActive deactivates (signing them out everywhere) or reactivates an HQ
// administrator. Admins cannot deactivate themselves, and the last active admin always remains.
func (s *Service) SetPlatformAdminActive(ctx context.Context, actor domain.Identity, targetUserID string, active bool, reason, requestID string) (PlatformAdminSummary, error) {
	if s.admins == nil {
		return PlatformAdminSummary{}, domain.ErrAdminManagementDisabled
	}
	targetUserID = strings.TrimSpace(targetUserID)
	if targetUserID == "" {
		return PlatformAdminSummary{}, domain.ErrPlatformAdminNotFound
	}
	if !active && targetUserID == actor.UserID {
		return PlatformAdminSummary{}, fmt.Errorf("%w: you cannot deactivate your own account", domain.ErrForbidden)
	}
	reason = strings.TrimSpace(reason)
	if !active && reason == "" {
		return PlatformAdminSummary{}, fmt.Errorf("%w: a reason is required to deactivate an administrator", domain.ErrInvalidInput)
	}
	now := s.now().UTC()
	admin, err := s.admins.SetPlatformAdminActive(ctx, targetUserID, active, now)
	if err != nil {
		return PlatformAdminSummary{}, err
	}
	action := AuditPlatformAdminReactivated
	if !active {
		action = AuditPlatformAdminDeactivated
		if err := s.sessions.RevokeAllByUser(ctx, targetUserID, now); err != nil {
			return PlatformAdminSummary{}, err
		}
	}
	s.recordAuthAudit(ctx, AuthAuditEntry{
		ActorUserID: actor.UserID, ActorAudience: string(actor.Audience),
		Action: action, ResourceType: "platform_admin", ResourceID: targetUserID, RequestID: requestID,
		AfterJSON: map[string]any{"email": admin.Email, "reason": reason},
	})
	return admin, nil
}

// temporaryPassword returns a random password meeting the password policy (upper, lower, digit).
func temporaryPassword(length int) (string, error) {
	const (
		upper  = "ABCDEFGHJKLMNPQRSTUVWXYZ"
		lower  = "abcdefghijkmnopqrstuvwxyz"
		digits = "23456789"
		all    = upper + lower + digits + "!@#$%^&*"
	)
	pick := func(set string) (byte, error) {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return 0, fmt.Errorf("generate temporary password: %w", err)
		}
		return set[n.Int64()], nil
	}
	out := make([]byte, length)
	for i := range out {
		set := all
		switch i {
		case 0:
			set = upper
		case 1:
			set = lower
		case 2:
			set = digits
		}
		b, err := pick(set)
		if err != nil {
			return "", err
		}
		out[i] = b
	}
	// Shuffle so the required classes are not always first.
	for i := len(out) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", err
		}
		j := n.Int64()
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}
