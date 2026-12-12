package application

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

// ActorContext captures platform admin or shop actor metadata for audit logging.
type ActorContext struct {
	UserID    string
	Email     string
	Audience  string
	RequestID string
}

// OrganizationDetailWorkspace is the full Super Admin detail workspace payload for an organization.
type OrganizationDetailWorkspace struct {
	Organization       domain.Organization
	Owner              *domain.StaffMember
	Staff              []domain.StaffMember
	ActiveSubscription *subdomain.SubscriptionAgreement
	Entitlements       *subdomain.Entitlements
	RecentAuditLogs    []domain.PlatformAuditLog
}

// UpdatePlatformOrgInput holds Super Admin editable fields for PATCH /api/v1/platform/organizations/{id}.
type UpdatePlatformOrgInput struct {
	BusinessName    *string
	TradeName       *string
	ContactPhone    *string
	ContactEmail    *string
	CountryCode     *string
	CurrencyCode    *string
	Locale          *string
	Timezone        *string
	RefPrefix       *string
	PrimaryColor    *string
	SecondaryColor  *string
	AccentColor     *string
	LogoURL         *string
	WhatsAppEnabled *bool
}

// ResetOwnerPasswordResult returns the one-time temporary password (never logged).
type ResetOwnerPasswordResult struct {
	OwnerUserID        string
	OwnerEmail         string
	TemporaryPassword  string
	MustChangePassword bool
}

// ResetStaffPasswordResult returns the one-time temporary password for a staff member (never logged).
type ResetStaffPasswordResult struct {
	UserID             string
	Email              string
	TemporaryPassword  string
	MustChangePassword bool
}

// CreateOrganizationStaffInput holds inputs for POST /api/v1/organization/staff.
type CreateOrganizationStaffInput struct {
	Email    string
	FullName string
	Phone    string
	RoleKey  string
	Password string
}

// CreateOrganizationStaffResult returns the created/linked staff member and optional generated temp password.
type CreateOrganizationStaffResult struct {
	Staff             domain.StaffMember
	TemporaryPassword string
}

// GetOrganizationStatus returns the current lifecycle status string for orgID.
// Implements auth/application.OrganizationStatusChecker.
func (s *Service) GetOrganizationStatus(ctx context.Context, orgID string) (string, error) {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return "", err
	}
	if org == nil {
		return "", nil
	}
	return string(org.Status), nil
}

// GetOrganizationDetail assembles the full Super Admin organization workspace payload.
func (s *Service) GetOrganizationDetail(ctx context.Context, orgID string) (OrganizationDetailWorkspace, error) {
	org, err := s.GetOrganization(ctx, orgID)
	if err != nil {
		return OrganizationDetailWorkspace{}, err
	}

	ws := OrganizationDetailWorkspace{
		Organization:    org,
		Staff:           []domain.StaffMember{},
		RecentAuditLogs: []domain.PlatformAuditLog{},
	}

	if s.staffDir != nil {
		staff, err := s.staffDir.ListOrganizationStaff(ctx, org.ID)
		if err != nil {
			return OrganizationDetailWorkspace{}, err
		}
		ws.Staff = staff
		for i := range staff {
			if strings.EqualFold(staff[i].RoleKey, "OWNER") && strings.EqualFold(staff[i].Status, "ACTIVE") {
				cp := staff[i]
				ws.Owner = &cp
				break
			}
		}
		if ws.Owner == nil && org.OwnerUserID != "" {
			for i := range staff {
				if staff[i].UserID == org.OwnerUserID {
					cp := staff[i]
					ws.Owner = &cp
					break
				}
			}
		}
	}

	if s.subReader != nil {
		agreements, err := s.subReader.ListAgreements(ctx, org.ID)
		if err == nil && len(agreements) > 0 {
			latest := agreements[0]
			for _, ag := range agreements[1:] {
				if ag.Version > latest.Version {
					latest = ag
				}
			}
			ws.ActiveSubscription = &latest
		}
	}

	if s.entitlements != nil {
		if ent, err := s.entitlements.ResolveEntitlements(ctx, org.ID); err == nil {
			ws.Entitlements = &ent
		}
	}

	if s.auditRepo != nil {
		if logs, err := s.auditRepo.ListByOrganization(ctx, org.ID, 25); err == nil && logs != nil {
			ws.RecentAuditLogs = logs
		}
	}

	return ws, nil
}

// UpdatePlatformOrganization updates platform-editable organization metadata and branding, writing an audit log.
func (s *Service) UpdatePlatformOrganization(ctx context.Context, orgID string, in UpdatePlatformOrgInput, actor ActorContext) (domain.Organization, error) {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return domain.Organization{}, err
	}
	if org == nil {
		return domain.Organization{}, domain.ErrOrganizationNotFound
	}

	before := orgAuditSnapshot(*org)
	updated := *org

	if in.BusinessName != nil {
		updated.BusinessName = strings.TrimSpace(*in.BusinessName)
	}
	if in.TradeName != nil {
		updated.TradeName = strings.TrimSpace(*in.TradeName)
	}
	if in.ContactPhone != nil {
		updated.ContactPhone = strings.TrimSpace(*in.ContactPhone)
	}
	if in.ContactEmail != nil {
		updated.ContactEmail = strings.ToLower(strings.TrimSpace(*in.ContactEmail))
	}
	if in.CountryCode != nil {
		updated.CountryCode = strings.ToUpper(strings.TrimSpace(*in.CountryCode))
	}
	if in.CurrencyCode != nil {
		updated.CurrencyCode = strings.ToUpper(strings.TrimSpace(*in.CurrencyCode))
	}
	if in.Locale != nil {
		updated.Locale = strings.TrimSpace(*in.Locale)
	}
	if in.Timezone != nil {
		updated.Timezone = strings.TrimSpace(*in.Timezone)
	}
	if in.RefPrefix != nil {
		prefix := strings.ToUpper(strings.TrimSpace(*in.RefPrefix))
		if err := domain.ValidateRefPrefix(prefix); err != nil {
			return domain.Organization{}, err
		}
		updated.RefPrefix = prefix
	}
	brandingChanged := false
	if in.PrimaryColor != nil {
		updated.Branding.PrimaryColor = strings.TrimSpace(*in.PrimaryColor)
		brandingChanged = true
	}
	if in.SecondaryColor != nil {
		updated.Branding.SecondaryColor = strings.TrimSpace(*in.SecondaryColor)
		brandingChanged = true
	}
	if in.AccentColor != nil {
		updated.Branding.AccentColor = strings.TrimSpace(*in.AccentColor)
		brandingChanged = true
	}
	if in.LogoURL != nil {
		updated.Branding.LogoURL = strings.TrimSpace(*in.LogoURL)
		brandingChanged = true
	}
	if in.WhatsAppEnabled != nil {
		updated.WhatsAppEnabled = *in.WhatsAppEnabled
	}
	if brandingChanged {
		updated.Branding.BrandingVersion = org.Branding.BrandingVersion + 1
	}
	updated.UpdatedAt = s.now().UTC()

	if err := updated.Validate(); err != nil {
		return domain.Organization{}, err
	}
	if err := s.repo.Update(ctx, updated); err != nil {
		return domain.Organization{}, err
	}

	s.recordAudit(ctx, actor, "ORGANIZATION_UPDATED", updated.ID, "organization", updated.ID, "", before, orgAuditSnapshot(updated))
	return updated, nil
}

// SuspendOrganization transitions an organization to SUSPENDED, revokes all active sessions scoped to
// that organization, and writes an immutable audit log entry.
func (s *Service) SuspendOrganization(ctx context.Context, orgID, reason string, actor ActorContext) (domain.Organization, error) {
	trimmedReason := strings.TrimSpace(reason)
	if trimmedReason == "" {
		return domain.Organization{}, fmt.Errorf("%w: suspension reason is required", domain.ErrInvalidLifecycleAction)
	}

	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return domain.Organization{}, err
	}
	if org == nil {
		return domain.Organization{}, domain.ErrOrganizationNotFound
	}
	if org.Status == domain.OrgStatusArchived {
		return domain.Organization{}, fmt.Errorf("%w: cannot suspend an archived organization", domain.ErrInvalidLifecycleAction)
	}

	before := orgAuditSnapshot(*org)
	now := s.now().UTC()
	updated := *org
	updated.Status = domain.OrgStatusSuspended
	updated.SuspendedAt = &now
	updated.SuspendedReason = trimmedReason
	updated.UpdatedAt = now

	if err := s.repo.Update(ctx, updated); err != nil {
		return domain.Organization{}, err
	}

	if s.sessionRevoker != nil {
		if err := s.sessionRevoker.RevokeOrganizationSessions(ctx, updated.ID); err != nil {
			return domain.Organization{}, fmt.Errorf("revoke organization sessions: %w", err)
		}
	}

	s.recordAudit(ctx, actor, "ORGANIZATION_SUSPENDED", updated.ID, "organization", updated.ID, trimmedReason, before, orgAuditSnapshot(updated))
	return updated, nil
}

// ReactivateOrganization restores a SUSPENDED organization to ACTIVE, clears suspension fields,
// and writes an audit log entry.
func (s *Service) ReactivateOrganization(ctx context.Context, orgID string, actor ActorContext) (domain.Organization, error) {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return domain.Organization{}, err
	}
	if org == nil {
		return domain.Organization{}, domain.ErrOrganizationNotFound
	}
	if org.Status == domain.OrgStatusArchived {
		return domain.Organization{}, fmt.Errorf("%w: cannot reactivate an archived organization", domain.ErrInvalidLifecycleAction)
	}

	before := orgAuditSnapshot(*org)
	now := s.now().UTC()
	updated := *org
	updated.Status = domain.OrgStatusActive
	updated.SuspendedAt = nil
	updated.SuspendedReason = ""
	updated.UpdatedAt = now

	if err := s.repo.Update(ctx, updated); err != nil {
		return domain.Organization{}, err
	}

	s.recordAudit(ctx, actor, "ORGANIZATION_REACTIVATED", updated.ID, "organization", updated.ID, "", before, orgAuditSnapshot(updated))
	return updated, nil
}

// RetryProvisioning safely retries tenant schema provisioning when status is FAILED or PENDING.
// If provisioning is already READY, it returns the current organization idempotently.
func (s *Service) RetryProvisioning(ctx context.Context, orgID string, actor ActorContext) (domain.Organization, error) {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return domain.Organization{}, err
	}
	if org == nil {
		return domain.Organization{}, domain.ErrOrganizationNotFound
	}

	if org.ProvisioningStatus == domain.ProvisioningReady {
		return *org, nil
	}
	if org.ProvisioningStatus != domain.ProvisioningFailed && org.ProvisioningStatus != domain.ProvisioningPending {
		return domain.Organization{}, fmt.Errorf("%w: provisioning retry only allowed from FAILED or PENDING state (current: %s)", domain.ErrInvalidLifecycleAction, org.ProvisioningStatus)
	}

	before := orgAuditSnapshot(*org)
	provRes, err := s.provisioner.Provision(ctx, ProvisionInput{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		failed := *org
		failed.ProvisioningStatus = domain.ProvisioningFailed
		failed.UpdatedAt = s.now().UTC()
		_ = s.repo.Update(ctx, failed)
		return domain.Organization{}, fmt.Errorf("%w: %v", domain.ErrProvisioningFailed, err)
	}

	updated := *org
	updated.ProvisioningStatus = domain.ProvisioningReady
	if updated.Status == domain.OrgStatusProvisioning {
		updated.Status = domain.OrgStatusActive
	}
	updated.SchemaVersion = provRes.AppliedVersion
	updated.UpdatedAt = s.now().UTC()

	if err := s.repo.Update(ctx, updated); err != nil {
		return domain.Organization{}, err
	}

	s.recordAudit(ctx, actor, "ORGANIZATION_PROVISIONING_RETRIED", updated.ID, "organization", updated.ID, "", before, orgAuditSnapshot(updated))
	return updated, nil
}

// ResetOwnerPassword resets the organization owner's password, marks must_change_password=true,
// revokes all active sessions for the owner, and records an audit log entry (never logging the password).
func (s *Service) ResetOwnerPassword(ctx context.Context, orgID, temporaryPassword string, actor ActorContext) (ResetOwnerPasswordResult, error) {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return ResetOwnerPasswordResult{}, err
	}
	if org == nil {
		return ResetOwnerPasswordResult{}, domain.ErrOrganizationNotFound
	}
	if s.staffDir == nil {
		return ResetOwnerPasswordResult{}, errors.New("staff directory is not configured")
	}

	ownerUserID := strings.TrimSpace(org.OwnerUserID)
	ownerEmail := strings.TrimSpace(org.OwnerEmail)
	if ownerUserID == "" {
		staff, err := s.staffDir.ListOrganizationStaff(ctx, org.ID)
		if err != nil {
			return ResetOwnerPasswordResult{}, err
		}
		for _, m := range staff {
			if strings.EqualFold(m.RoleKey, "OWNER") {
				ownerUserID = m.UserID
				ownerEmail = m.Email
				break
			}
		}
	}
	if ownerUserID == "" {
		return ResetOwnerPasswordResult{}, domain.ErrStaffNotFound
	}

	tempPW := strings.TrimSpace(temporaryPassword)
	if tempPW == "" {
		tempPW, err = generateSecureTempPassword(14)
		if err != nil {
			return ResetOwnerPasswordResult{}, err
		}
	} else if len(tempPW) < 10 {
		return ResetOwnerPasswordResult{}, fmt.Errorf("%w: temporary_password must be at least 10 characters", domain.ErrInvalidOrganization)
	}

	hasher := s.hasher
	if hasher == nil {
		hasher = security.NewArgon2Hasher(security.DefaultArgon2Params())
	}
	hash, err := hasher.Hash(tempPW)
	if err != nil {
		return ResetOwnerPasswordResult{}, err
	}

	if err := s.staffDir.UpdateUserPasswordHash(ctx, ownerUserID, hash, true); err != nil {
		return ResetOwnerPasswordResult{}, err
	}
	if s.sessionRevoker != nil {
		if err := s.sessionRevoker.RevokeAllUserSessions(ctx, ownerUserID); err != nil {
			return ResetOwnerPasswordResult{}, err
		}
	}

	s.recordAudit(ctx, actor, "OWNER_PASSWORD_RESET", org.ID, "user", ownerUserID, "", nil, map[string]any{
		"owner_user_id":        ownerUserID,
		"owner_email":          ownerEmail,
		"must_change_password": true,
	})

	return ResetOwnerPasswordResult{
		OwnerUserID:        ownerUserID,
		OwnerEmail:         ownerEmail,
		TemporaryPassword:  tempPW,
		MustChangePassword: true,
	}, nil
}

// ---------------------------------------------------------------------------
// Organization Staff Management (/api/v1/organization/staff)
// ---------------------------------------------------------------------------

// ListOrganizationStaff lists all staff members/memberships for the authenticated organization.
func (s *Service) ListOrganizationStaff(ctx context.Context, orgID string) ([]domain.StaffMember, error) {
	if s.staffDir == nil {
		return []domain.StaffMember{}, nil
	}
	list, err := s.staffDir.ListOrganizationStaff(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return nil, err
	}
	if list == nil {
		return []domain.StaffMember{}, nil
	}
	return list, nil
}

// CreateOrganizationStaff creates or links a staff member inside orgID, enforcing role validation
// and max_staff_users entitlement quota.
func (s *Service) CreateOrganizationStaff(ctx context.Context, orgID string, in CreateOrganizationStaffInput) (CreateOrganizationStaffResult, error) {
	if s.staffDir == nil {
		return CreateOrganizationStaffResult{}, errors.New("staff directory is not configured")
	}

	orgID = strings.TrimSpace(orgID)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	fullName := strings.TrimSpace(in.FullName)
	if email == "" || !strings.Contains(email, "@") {
		return CreateOrganizationStaffResult{}, fmt.Errorf("%w: valid email is required", domain.ErrInvalidOrganization)
	}
	if len(fullName) < 2 {
		return CreateOrganizationStaffResult{}, fmt.Errorf("%w: full_name must be at least 2 characters", domain.ErrInvalidOrganization)
	}

	roleKey, err := normalizeStaffCreateRole(in.RoleKey)
	if err != nil {
		return CreateOrganizationStaffResult{}, err
	}

	if err := s.checkStaffQuota(ctx, orgID, email); err != nil {
		return CreateOrganizationStaffResult{}, err
	}

	rawPassword := strings.TrimSpace(in.Password)
	generatedTemp := ""
	if rawPassword == "" {
		generatedTemp, err = generateSecureTempPassword(14)
		if err != nil {
			return CreateOrganizationStaffResult{}, err
		}
		rawPassword = generatedTemp
	} else if len(rawPassword) < 8 {
		return CreateOrganizationStaffResult{}, fmt.Errorf("%w: password must be at least 8 characters", domain.ErrInvalidOrganization)
	}

	hasher := s.hasher
	if hasher == nil {
		hasher = security.NewArgon2Hasher(security.DefaultArgon2Params())
	}
	hash, err := hasher.Hash(rawPassword)
	if err != nil {
		return CreateOrganizationStaffResult{}, err
	}

	member, err := s.staffDir.CreateOrLinkStaffMember(ctx, CreateStaffRecordInput{
		OrganizationID:     orgID,
		Email:              email,
		FullName:           fullName,
		Phone:              strings.TrimSpace(in.Phone),
		RoleKey:            roleKey,
		PasswordHash:       hash,
		MustChangePassword: true,
	})
	if err != nil {
		return CreateOrganizationStaffResult{}, err
	}

	return CreateOrganizationStaffResult{
		Staff:             member,
		TemporaryPassword: generatedTemp,
	}, nil
}

// UpdateOrganizationStaff updates a staff member's full_name and/or role_key, protecting the last active OWNER.
// When role_key changes, all active sessions for that user in orgID are immediately revoked so stale elevated
// JWT claims are rejected on the very next request, while preserving unrelated organization sessions.
func (s *Service) UpdateOrganizationStaff(ctx context.Context, orgID, actorRole, targetUserID string, in UpdateStaffRecordInput, actor ...ActorContext) (domain.StaffMember, error) {
	if s.staffDir == nil {
		return domain.StaffMember{}, errors.New("staff directory is not configured")
	}

	orgID = strings.TrimSpace(orgID)
	targetUserID = strings.TrimSpace(targetUserID)
	target, err := s.staffDir.GetOrganizationStaffMember(ctx, orgID, targetUserID)
	if err != nil {
		return domain.StaffMember{}, err
	}
	if target == nil {
		return domain.StaffMember{}, domain.ErrStaffNotFound
	}

	if in.FullName != nil {
		trimmed := strings.TrimSpace(*in.FullName)
		if len(trimmed) < 2 {
			return domain.StaffMember{}, fmt.Errorf("%w: full_name must be at least 2 characters", domain.ErrInvalidOrganization)
		}
		in.FullName = &trimmed
	}

	oldRole := strings.ToUpper(strings.TrimSpace(target.RoleKey))
	roleChanged := false
	if in.RoleKey != nil {
		normRole, err := normalizeStaffUpdateRole(*in.RoleKey)
		if err != nil {
			return domain.StaffMember{}, err
		}
		// Only OWNER can promote to OWNER or modify an existing OWNER.
		if !strings.EqualFold(actorRole, "OWNER") && (strings.EqualFold(target.RoleKey, "OWNER") || normRole == "OWNER") {
			return domain.StaffMember{}, domain.ErrStaffForbidden
		}
		// Cannot demote the last active OWNER.
		if strings.EqualFold(target.RoleKey, "OWNER") && normRole != "OWNER" {
			if err := s.ensureNotLastActiveOwner(ctx, orgID, targetUserID); err != nil {
				return domain.StaffMember{}, err
			}
		}
		roleChanged = !strings.EqualFold(target.RoleKey, normRole)
		in.RoleKey = &normRole
	}

	updated, err := s.staffDir.UpdateStaffMember(ctx, orgID, targetUserID, in)
	if err != nil {
		return domain.StaffMember{}, err
	}

	if roleChanged {
		if s.sessionRevoker != nil {
			if err := s.sessionRevoker.RevokeUserOrganizationSessions(ctx, targetUserID, orgID); err != nil {
				return domain.StaffMember{}, fmt.Errorf("revoke staff organization sessions: %w", err)
			}
		}
		var act ActorContext
		if len(actor) > 0 {
			act = actor[0]
		}
		s.recordAudit(
			ctx,
			act,
			"STAFF_ROLE_UPDATED",
			orgID,
			"staff_membership",
			targetUserID,
			"",
			map[string]any{
				"user_id":  targetUserID,
				"role_key": oldRole,
			},
			map[string]any{
				"user_id":  targetUserID,
				"role_key": strings.ToUpper(strings.TrimSpace(updated.RoleKey)),
			},
		)
	}

	return updated, nil
}

// DeactivateOrganizationStaff marks a staff membership INACTIVE and revokes that user's org-scoped sessions.
func (s *Service) DeactivateOrganizationStaff(ctx context.Context, orgID, actorUserID, actorRole, targetUserID string) (domain.StaffMember, error) {
	if s.staffDir == nil {
		return domain.StaffMember{}, errors.New("staff directory is not configured")
	}

	orgID = strings.TrimSpace(orgID)
	targetUserID = strings.TrimSpace(targetUserID)
	if strings.TrimSpace(actorUserID) == targetUserID {
		return domain.StaffMember{}, domain.ErrCannotDeactivateSelf
	}

	target, err := s.staffDir.GetOrganizationStaffMember(ctx, orgID, targetUserID)
	if err != nil {
		return domain.StaffMember{}, err
	}
	if target == nil {
		return domain.StaffMember{}, domain.ErrStaffNotFound
	}

	if strings.EqualFold(target.RoleKey, "OWNER") {
		if !strings.EqualFold(actorRole, "OWNER") {
			return domain.StaffMember{}, domain.ErrStaffForbidden
		}
		if err := s.ensureNotLastActiveOwner(ctx, orgID, targetUserID); err != nil {
			return domain.StaffMember{}, err
		}
	}

	updated, err := s.staffDir.SetStaffMembershipStatus(ctx, orgID, targetUserID, "INACTIVE")
	if err != nil {
		return domain.StaffMember{}, err
	}

	if s.sessionRevoker != nil {
		if err := s.sessionRevoker.RevokeUserOrganizationSessions(ctx, targetUserID, orgID); err != nil {
			return domain.StaffMember{}, err
		}
	}
	return updated, nil
}

// ReactivateOrganizationStaff restores a staff membership to ACTIVE after checking the max_staff_users quota.
func (s *Service) ReactivateOrganizationStaff(ctx context.Context, orgID, targetUserID string) (domain.StaffMember, error) {
	if s.staffDir == nil {
		return domain.StaffMember{}, errors.New("staff directory is not configured")
	}

	orgID = strings.TrimSpace(orgID)
	targetUserID = strings.TrimSpace(targetUserID)
	target, err := s.staffDir.GetOrganizationStaffMember(ctx, orgID, targetUserID)
	if err != nil {
		return domain.StaffMember{}, err
	}
	if target == nil {
		return domain.StaffMember{}, domain.ErrStaffNotFound
	}

	if !strings.EqualFold(target.Status, "ACTIVE") {
		if err := s.checkStaffQuota(ctx, orgID, ""); err != nil {
			return domain.StaffMember{}, err
		}
	}

	return s.staffDir.SetStaffMembershipStatus(ctx, orgID, targetUserID, "ACTIVE")
}

// ResetStaffPassword resets a staff member's password within orgID, enforces RBAC
// (MANAGER cannot reset an OWNER), sets must_change_password=true, revokes the user's
// org-scoped sessions, and records an audit log entry without ever logging the password.
func (s *Service) ResetStaffPassword(
	ctx context.Context,
	orgID, actorRole, targetUserID, temporaryPassword string,
	actor ActorContext,
) (ResetStaffPasswordResult, error) {
	if s.staffDir == nil {
		return ResetStaffPasswordResult{}, errors.New("staff directory is not configured")
	}

	orgID = strings.TrimSpace(orgID)
	targetUserID = strings.TrimSpace(targetUserID)
	actorRoleNorm := strings.ToUpper(strings.TrimSpace(actorRole))
	if actorRoleNorm != "OWNER" && actorRoleNorm != "MANAGER" {
		return ResetStaffPasswordResult{}, domain.ErrStaffForbidden
	}

	target, err := s.staffDir.GetOrganizationStaffMember(ctx, orgID, targetUserID)
	if err != nil {
		return ResetStaffPasswordResult{}, err
	}
	if target == nil {
		return ResetStaffPasswordResult{}, domain.ErrStaffNotFound
	}

	// MANAGER cannot reset an OWNER account.
	if strings.EqualFold(target.RoleKey, "OWNER") && actorRoleNorm != "OWNER" {
		return ResetStaffPasswordResult{}, domain.ErrStaffForbidden
	}

	tempPW := strings.TrimSpace(temporaryPassword)
	if tempPW == "" {
		tempPW, err = generateSecureTempPassword(14)
		if err != nil {
			return ResetStaffPasswordResult{}, err
		}
	} else if err := authdomain.ValidatePasswordStrength(tempPW); err != nil {
		return ResetStaffPasswordResult{}, fmt.Errorf("%w: %s", domain.ErrInvalidOrganization, err.Error())
	}

	hasher := s.hasher
	if hasher == nil {
		hasher = security.NewArgon2Hasher(security.DefaultArgon2Params())
	}
	hash, err := hasher.Hash(tempPW)
	if err != nil {
		return ResetStaffPasswordResult{}, err
	}

	if err := s.staffDir.UpdateUserPasswordHash(ctx, target.UserID, hash, true); err != nil {
		return ResetStaffPasswordResult{}, err
	}
	if s.sessionRevoker != nil {
		if err := s.sessionRevoker.RevokeUserOrganizationSessions(ctx, target.UserID, orgID); err != nil {
			return ResetStaffPasswordResult{}, err
		}
	}

	s.recordAudit(ctx, actor, "STAFF_PASSWORD_RESET", orgID, "user", target.UserID, "", nil, map[string]any{
		"user_id":              target.UserID,
		"email":                target.Email,
		"target_role":          target.RoleKey,
		"must_change_password": true,
	})

	return ResetStaffPasswordResult{
		UserID:             target.UserID,
		Email:              target.Email,
		TemporaryPassword:  tempPW,
		MustChangePassword: true,
	}, nil
}

func (s *Service) checkStaffQuota(ctx context.Context, orgID, existingEmail string) error {
	if s.entitlements == nil || s.staffDir == nil {
		return nil
	}
	ent, err := s.entitlements.ResolveEntitlements(ctx, orgID)
	if err != nil {
		if errors.Is(err, subdomain.ErrAgreementNotFound) {
			return nil
		}
		return err
	}
	if ent.MaxStaffUsers <= 0 {
		return nil
	}

	staff, err := s.staffDir.ListOrganizationStaff(ctx, orgID)
	if err != nil {
		return err
	}
	activeCount := int64(0)
	alreadyActive := false
	for _, m := range staff {
		if strings.EqualFold(m.Status, "ACTIVE") {
			activeCount++
			if existingEmail != "" && strings.EqualFold(m.Email, existingEmail) {
				alreadyActive = true
			}
		}
	}
	if !alreadyActive && activeCount >= ent.MaxStaffUsers {
		return domain.ErrStaffLimitReached
	}
	return nil
}

func (s *Service) ensureNotLastActiveOwner(ctx context.Context, orgID, targetUserID string) error {
	staff, err := s.staffDir.ListOrganizationStaff(ctx, orgID)
	if err != nil {
		return err
	}
	otherActiveOwners := 0
	for _, m := range staff {
		if m.UserID != targetUserID && strings.EqualFold(m.RoleKey, "OWNER") && strings.EqualFold(m.Status, "ACTIVE") {
			otherActiveOwners++
		}
	}
	if otherActiveOwners == 0 {
		return domain.ErrLastOwnerProtected
	}
	return nil
}

func normalizeStaffCreateRole(raw string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "MANAGER":
		return "MANAGER", nil
	case "RECEPTIONIST":
		return "RECEPTIONIST", nil
	case "TECHNICIAN":
		return "TECHNICIAN", nil
	default:
		return "", fmt.Errorf("%w: role_key must be one of manager, receptionist, technician", domain.ErrInvalidStaffRole)
	}
}

func normalizeStaffUpdateRole(raw string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "OWNER":
		return "OWNER", nil
	case "MANAGER":
		return "MANAGER", nil
	case "RECEPTIONIST":
		return "RECEPTIONIST", nil
	case "TECHNICIAN":
		return "TECHNICIAN", nil
	default:
		return "", fmt.Errorf("%w: role_key must be one of owner, manager, receptionist, technician", domain.ErrInvalidStaffRole)
	}
}

func (s *Service) recordAudit(
	ctx context.Context,
	actor ActorContext,
	action, targetOrgID, resourceType, resourceID, reason string,
	before, after map[string]any,
) {
	if s.auditRepo == nil {
		return
	}
	id, err := newUUIDv4()
	if err != nil {
		return
	}
	_ = s.auditRepo.Record(ctx, domain.PlatformAuditLog{
		ID:                   id,
		ActorUserID:          actor.UserID,
		ActorEmail:           actor.Email,
		ActorAudience:        actor.Audience,
		Action:               action,
		TargetOrganizationID: targetOrgID,
		TargetResourceType:   resourceType,
		TargetResourceID:     resourceID,
		Reason:               reason,
		BeforeJSON:           before,
		AfterJSON:            after,
		RequestID:            actor.RequestID,
		Result:               "SUCCESS",
		CreatedAt:            s.now().UTC(),
	})
}

func orgAuditSnapshot(org domain.Organization) map[string]any {
	return map[string]any{
		"business_name":       org.BusinessName,
		"trade_name":          org.TradeName,
		"contact_phone":       org.ContactPhone,
		"contact_email":       org.ContactEmail,
		"status":              string(org.Status),
		"suspended_reason":    org.SuspendedReason,
		"provisioning_status": string(org.ProvisioningStatus),
		"country_code":        org.CountryCode,
		"currency_code":       org.CurrencyCode,
		"timezone":            org.Timezone,
		"locale":              org.Locale,
		"ref_prefix":          org.RefPrefix,
		"primary_color":       org.Branding.PrimaryColor,
		"secondary_color":     org.Branding.SecondaryColor,
		"accent_color":        org.Branding.AccentColor,
		"logo_url":            org.Branding.LogoURL,
	}
}

func generateSecureTempPassword(length int) (string, error) {
	if length < 12 {
		length = 14
	}
	const (
		upper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
		lower   = "abcdefghijkmnopqrstuvwxyz"
		digits  = "23456789"
		symbols = "!@#$%^&*"
		all     = upper + lower + digits + symbols
	)
	out := make([]byte, length)
	required := []string{upper, lower, digits, symbols}
	for i, set := range required {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return "", fmt.Errorf("generate temporary password: %w", err)
		}
		out[i] = set[n.Int64()]
	}
	for i := len(required); i < length; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(all))))
		if err != nil {
			return "", fmt.Errorf("generate temporary password: %w", err)
		}
		out[i] = all[n.Int64()]
	}
	// Fisher-Yates shuffle
	for i := len(out) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", fmt.Errorf("shuffle temporary password: %w", err)
		}
		j := int(n.Int64())
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}

// ---------------------------------------------------------------------------
// InMemoryAuditLogRepository
// ---------------------------------------------------------------------------

// InMemoryAuditLogRepository is a thread-safe AuditLogRepository for local dev and unit tests.
type InMemoryAuditLogRepository struct {
	mu      sync.RWMutex
	entries []domain.PlatformAuditLog
}

// NewInMemoryAuditLogRepository creates an empty in-memory platform audit log repository.
func NewInMemoryAuditLogRepository() *InMemoryAuditLogRepository {
	return &InMemoryAuditLogRepository{
		entries: make([]domain.PlatformAuditLog, 0),
	}
}

// Record appends a platform audit log entry.
func (r *InMemoryAuditLogRepository) Record(_ context.Context, entry domain.PlatformAuditLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, entry)
	return nil
}

// ListByOrganization returns recent audit log entries for organizationID in reverse chronological order.
func (r *InMemoryAuditLogRepository) ListByOrganization(_ context.Context, organizationID string, limit int) ([]domain.PlatformAuditLog, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if limit <= 0 {
		limit = 25
	}
	out := make([]domain.PlatformAuditLog, 0)
	for i := len(r.entries) - 1; i >= 0; i-- {
		if r.entries[i].TargetOrganizationID == organizationID {
			out = append(out, r.entries[i])
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
