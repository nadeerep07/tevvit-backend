package domain

import (
	"errors"
	"slices"
	"time"
)

// Audience identifies the strict token scope separating shop users from platform administrators.
type Audience string

const (
	AudienceShop          Audience = "shop"
	AudiencePlatformAdmin Audience = "platform_admin"
)

// Valid reports whether the audience is a recognized Tevvit token audience.
func (a Audience) Valid() bool {
	return a == AudienceShop || a == AudiencePlatformAdmin
}

// RoleKey identifies an organization or platform role.
type RoleKey string

const (
	RoleOwner         RoleKey = "OWNER"
	RoleManager       RoleKey = "MANAGER"
	RoleReceptionist  RoleKey = "RECEPTIONIST"
	RoleTechnician    RoleKey = "TECHNICIAN"
	RolePlatformAdmin RoleKey = "PLATFORM_ADMIN"
)

// Valid reports whether the role key is recognized.
func (r RoleKey) Valid() bool {
	switch r {
	case RoleOwner, RoleManager, RoleReceptionist, RoleTechnician, RolePlatformAdmin:
		return true
	default:
		return false
	}
}

// Permission represents a granular capability in module:action format.
type Permission string

const (
	PermDashboardViewOperational        Permission = "dashboard:view_operational"
	PermDashboardViewFinancial          Permission = "dashboard:view_financial"
	PermCustomersRead                   Permission = "customers:read"
	PermCustomersCreate                 Permission = "customers:create"
	PermCustomersUpdate                 Permission = "customers:update"
	PermWorkOrdersCreate                Permission = "work_orders:create"
	PermWorkOrdersReadAll               Permission = "work_orders:read_all"
	PermWorkOrdersAssignTechnician      Permission = "work_orders:assign_technician"
	PermWorkOrdersInspect               Permission = "work_orders:inspect"
	PermWorkOrdersUpdateServiceProgress Permission = "work_orders:update_service_progress"
	PermWorkOrdersCancel                Permission = "work_orders:cancel"
	PermQuotationsCreate                Permission = "quotations:create"
	PermQuotationsRevise                Permission = "quotations:revise"
	PermQuotationsRecordManualDecision  Permission = "quotations:record_manual_decision"
	PermPaymentsRecord                  Permission = "payments:record"
	PermPaymentsRead                    Permission = "payments:read"
	PermPaymentsAdjustOrRefund          Permission = "payments:adjust_or_refund"
	PermHandoversConfirm                Permission = "handovers:confirm"
	PermNotificationsSendManualWhatsApp Permission = "notifications:send_manual_whatsapp"
	PermCategoriesManage                Permission = "categories:manage"
	PermStaffInvite                     Permission = "staff:invite"
	PermStaffManageRoles                Permission = "staff:manage_roles"
	PermStaffDeactivate                 Permission = "staff:deactivate"
	PermBrandingManage                  Permission = "branding:manage"
	PermSettingsWhatsAppManage          Permission = "settings:whatsapp_manage"
	PermSubscriptionView                Permission = "subscription:view"
	PermSubscriptionEditCommercialTerms Permission = "subscription:edit_commercial_terms"
	PermAuditLogsRead                   Permission = "audit_logs:read"
	PermReportsExport                   Permission = "reports:export"

	// Platform-scoped permissions (Tevvit Super Admin only).
	PermPlatformOrganizationsManage Permission = "platform:organizations_manage"
	PermPlatformSubscriptionsManage Permission = "platform:subscriptions_manage"
	PermPlatformAuditLogsRead       Permission = "platform:audit_logs_read"
	PermPlatformAdminsManage        Permission = "platform:admins_manage"
)

var rolePermissions = map[RoleKey][]Permission{
	RoleOwner: {
		PermDashboardViewOperational,
		PermDashboardViewFinancial,
		PermCustomersRead,
		PermCustomersCreate,
		PermCustomersUpdate,
		PermWorkOrdersCreate,
		PermWorkOrdersReadAll,
		PermWorkOrdersAssignTechnician,
		PermWorkOrdersInspect,
		PermWorkOrdersUpdateServiceProgress,
		PermWorkOrdersCancel,
		PermQuotationsCreate,
		PermQuotationsRevise,
		PermQuotationsRecordManualDecision,
		PermPaymentsRecord,
		PermPaymentsRead,
		PermPaymentsAdjustOrRefund,
		PermHandoversConfirm,
		PermNotificationsSendManualWhatsApp,
		PermCategoriesManage,
		PermStaffInvite,
		PermStaffManageRoles,
		PermStaffDeactivate,
		PermBrandingManage,
		PermSettingsWhatsAppManage,
		PermSubscriptionView,
		PermAuditLogsRead,
		PermReportsExport,
	},
	RoleManager: {
		PermDashboardViewOperational,
		PermCustomersRead,
		PermCustomersCreate,
		PermCustomersUpdate,
		PermWorkOrdersCreate,
		PermWorkOrdersReadAll,
		PermWorkOrdersAssignTechnician,
		PermWorkOrdersInspect,
		PermWorkOrdersUpdateServiceProgress,
		PermWorkOrdersCancel,
		PermQuotationsCreate,
		PermQuotationsRevise,
		PermQuotationsRecordManualDecision,
		PermPaymentsRecord,
		PermPaymentsRead,
		PermPaymentsAdjustOrRefund,
		PermHandoversConfirm,
		PermNotificationsSendManualWhatsApp,
		PermCategoriesManage,
		PermAuditLogsRead,
		PermReportsExport,
	},
	RoleReceptionist: {
		PermDashboardViewOperational,
		PermCustomersRead,
		PermCustomersCreate,
		PermCustomersUpdate,
		PermWorkOrdersCreate,
		PermWorkOrdersReadAll,
		PermWorkOrdersAssignTechnician,
		PermQuotationsRecordManualDecision,
		PermPaymentsRecord,
		PermPaymentsRead,
		PermHandoversConfirm,
		PermNotificationsSendManualWhatsApp,
	},
	RoleTechnician: {
		PermDashboardViewOperational,
		PermCustomersRead,
		PermWorkOrdersReadAll,
		PermWorkOrdersAssignTechnician,
		PermWorkOrdersInspect,
		PermWorkOrdersUpdateServiceProgress,
		PermQuotationsCreate,
		PermQuotationsRevise,
	},
	RolePlatformAdmin: {
		PermPlatformOrganizationsManage,
		PermPlatformSubscriptionsManage,
		PermPlatformAuditLogsRead,
		PermPlatformAdminsManage,
		PermSubscriptionEditCommercialTerms,
	},
}

// PermissionsForRole returns a fresh copy of permissions granted to the given role.
func PermissionsForRole(role RoleKey) []Permission {
	perms, ok := rolePermissions[role]
	if !ok {
		return nil
	}
	out := make([]Permission, len(perms))
	copy(out, perms)
	return out
}

// HasPermission reports whether the given role includes the specified permission.
func HasPermission(role RoleKey, perm Permission) bool {
	perms, ok := rolePermissions[role]
	if !ok {
		return false
	}
	return slices.Contains(perms, perm)
}

// MembershipStatus represents the lifecycle status of a user's organization membership.
type MembershipStatus string

const (
	MembershipInvited     MembershipStatus = "INVITED"
	MembershipActive      MembershipStatus = "ACTIVE"
	MembershipDeactivated MembershipStatus = "DEACTIVATED"
	MembershipInactive    MembershipStatus = "INACTIVE"
)

// User represents a platform.users record.
type User struct {
	ID                 string
	Email              string
	PasswordHash       string
	FullName           string
	PhoneE164          string
	IsActive           bool
	IsPlatformAdmin    bool
	MFAEnabled         bool
	MustChangePassword bool
	PasswordChangedAt  *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Membership represents a platform.organization_memberships record.
type Membership struct {
	ID             string
	UserID         string
	OrganizationID string
	RoleKey        RoleKey
	Status         MembershipStatus
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Session represents a platform.sessions record supporting rotating refresh tokens and reuse detection.
type Session struct {
	ID                   string
	UserID               string
	Audience             Audience
	ActiveOrganizationID string
	TokenFamilyID        string
	RefreshTokenHash     string
	PolicyKey            SessionPolicyKey
	AbsoluteExpiresAt    time.Time
	LastActivityAt       time.Time
	PolicyIdleTimeout    time.Duration // Resolved from server configuration for atomic rotation checks.
	RotationGrace        time.Duration // Resolved from server configuration for atomic rotation checks.
	RecoverLostRefresh   bool          // Rotation may replace successors that were never used.
	FirstUsedAt          *time.Time
	RotatedAt            *time.Time
	RevokedAt            *time.Time
	ExpiresAt            time.Time
	CreatedAt            time.Time
}

// IsActive reports whether the session has not been rotated, revoked, or expired at now.
func (s Session) IsActive(now time.Time) bool {
	absoluteExpiry := s.AbsoluteExpiresAt
	if absoluteExpiry.IsZero() {
		absoluteExpiry = s.ExpiresAt
	}
	return s.RotatedAt == nil && s.RevokedAt == nil && now.Before(s.ExpiresAt) && now.Before(absoluteExpiry)
}

// Reused reports whether presenting this session's refresh token at now is a replay: it was revoked,
// or replaced longer than grace ago.
func (s Session) Reused(now time.Time, grace time.Duration) bool {
	if s.RevokedAt != nil {
		return true
	}
	return s.RotatedAt != nil && (grace <= 0 || now.Sub(*s.RotatedAt) > grace)
}

// ExpiryError returns the reason an otherwise active session has reached an expiry boundary.
func (s Session) ExpiryError(now time.Time, policy SessionPolicy) error {
	if s.RotatedAt != nil || s.RevokedAt != nil {
		return ErrInvalidToken
	}
	absoluteExpiry := s.AbsoluteExpiresAt
	if absoluteExpiry.IsZero() {
		absoluteExpiry = s.ExpiresAt
	}
	if !now.Before(absoluteExpiry) {
		return ErrSessionAbsoluteExpired
	}
	lastActivity := s.LastActivityAt
	if lastActivity.IsZero() {
		lastActivity = s.CreatedAt
	}
	if policy.IdleTimeout > 0 && !now.Before(lastActivity.Add(policy.IdleTimeout)) {
		return ErrSessionIdleExpired
	}
	return nil
}

// PasswordResetToken represents a single-use, server-side hashed password recovery token.
type PasswordResetToken struct {
	ID           string
	UserID       string
	Audience     Audience
	TokenHash    string
	ExpiresAt    time.Time
	ConsumedAt   *time.Time
	SupersededAt *time.Time
	RequestedIP  string
	CreatedAt    time.Time
}

// IsUsable reports whether the reset token is unconsumed, unsuperseded, and unexpired at now.
func (t PasswordResetToken) IsUsable(now time.Time) bool {
	return t.ConsumedAt == nil && t.SupersededAt == nil && now.Before(t.ExpiresAt)
}

// Identity is the authenticated principal attached to request context after JWT verification.
type Identity struct {
	UserID               string
	SessionID            string
	Audience             Audience
	ActiveOrganizationID string
	Role                 RoleKey
	Permissions          []Permission
	SessionPolicyKey     SessionPolicyKey
}

// HasPermission reports whether this authenticated identity holds the given permission.
func (id Identity) HasPermission(perm Permission) bool {
	if slices.Contains(id.Permissions, perm) {
		return true
	}
	return HasPermission(id.Role, perm)
}

// Domain sentinel errors for authentication and authorization.
var (
	ErrInvalidCredentials       = errors.New("invalid email or password")
	ErrAccountInactive          = errors.New("account is inactive")
	ErrInvalidToken             = errors.New("invalid authentication token")
	ErrTokenExpired             = errors.New("authentication token expired")
	ErrSessionIdleExpired       = errors.New("session idle timeout expired")
	ErrSessionAbsoluteExpired   = errors.New("session absolute timeout expired")
	ErrRefreshTokenReused       = errors.New("refresh token reuse detected; token family revoked")
	ErrForbidden                = errors.New("forbidden")
	ErrAudienceMismatch         = errors.New("token audience mismatch")
	ErrCSRFInvalid              = errors.New("invalid or missing CSRF token")
	ErrOrganizationSuspended    = errors.New("organization is suspended")
	ErrOrganizationArchived     = errors.New("organization is archived")
	ErrWeakPassword             = errors.New("password must be at least 10 characters and include uppercase, lowercase, and numeric characters")
	ErrPasswordChangeRequired   = errors.New("you must change your temporary password before continuing")
	ErrRecoveryEmailUnavailable = errors.New("email password recovery is unavailable")
	ErrInvalidResetToken        = errors.New("password reset token is invalid, expired, or already used")
	ErrMFAChallengeInvalid      = errors.New("two-step sign-in has expired or is invalid; sign in again")
	ErrMFACodeInvalid           = errors.New("invalid authentication code")
	ErrMFAAlreadyEnabled        = errors.New("two-step sign-in is already enabled for this account")
	ErrMFAUnavailable           = errors.New("two-step sign-in is not configured on this server")
	ErrInvalidInput             = errors.New("invalid input")
	ErrLastPlatformAdmin        = errors.New("the last active HQ administrator cannot be deactivated")
	ErrEmailInUse               = errors.New("an account with this email already exists")
	ErrPlatformAdminNotFound    = errors.New("HQ administrator not found")
	ErrAdminManagementDisabled  = errors.New("HQ administrator management is not configured")
)

// ValidatePasswordStrength enforces strong password policy (min 10 chars, upper, lower, digit).
func ValidatePasswordStrength(password string) error {
	if len(password) < 10 {
		return ErrWeakPassword
	}
	var hasUpper, hasLower, hasDigit bool
	for _, r := range password {
		switch {
		case r >= 'A' && r <= 'Z':
			hasUpper = true
		case r >= 'a' && r <= 'z':
			hasLower = true
		case r >= '0' && r <= '9':
			hasDigit = true
		}
	}
	if !hasUpper || !hasLower || !hasDigit {
		return ErrWeakPassword
	}
	return nil
}
