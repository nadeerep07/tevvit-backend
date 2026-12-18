package domain

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultPrimaryColor   = "#4F46E5"
	DefaultSecondaryColor = "#818CF8"
	DefaultTimezone       = "Asia/Dubai"
	DefaultLocale         = "en-AE"
	DefaultRefPadding     = 6

	// WCAGAAStandardContrast is the minimum WCAG 2.1 Level AA contrast ratio for normal text (4.5:1).
	WCAGAAStandardContrast = 4.5
	// WCAGAALargeContrast is the minimum WCAG 2.1 Level AA contrast ratio for large text/UI components (3.0:1).
	WCAGAALargeContrast = 3.0
)

var (
	hexColorPattern  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	slugPattern      = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	refPrefixPattern = regexp.MustCompile(`^[A-Z0-9]{2,10}$`)
	schemaPattern    = regexp.MustCompile(`^tenant_[a-f0-9]{8,16}$`)
)

// OrganizationStatus represents the operational lifecycle status of a tenant organization.
type OrganizationStatus string

const (
	OrgStatusProvisioning OrganizationStatus = "PROVISIONING"
	OrgStatusActive       OrganizationStatus = "ACTIVE"
	OrgStatusReadOnly     OrganizationStatus = "READ_ONLY"
	OrgStatusSuspended    OrganizationStatus = "SUSPENDED"
	OrgStatusArchived     OrganizationStatus = "ARCHIVED"
)

// Valid reports whether the organization status is recognized.
func (s OrganizationStatus) Valid() bool {
	switch s {
	case OrgStatusProvisioning, OrgStatusActive, OrgStatusReadOnly, OrgStatusSuspended, OrgStatusArchived:
		return true
	default:
		return false
	}
}

// ProvisioningStatus represents the automated tenant schema provisioning state.
type ProvisioningStatus string

const (
	ProvisioningPending ProvisioningStatus = "PENDING"
	ProvisioningRunning ProvisioningStatus = "RUNNING"
	ProvisioningReady   ProvisioningStatus = "READY"
	ProvisioningFailed  ProvisioningStatus = "FAILED"
)

// Valid reports whether the provisioning status is recognized.
func (p ProvisioningStatus) Valid() bool {
	switch p {
	case ProvisioningPending, ProvisioningRunning, ProvisioningReady, ProvisioningFailed:
		return true
	default:
		return false
	}
}

// Branding holds validated post-auth dynamic tenant theme tokens (ADR-0012).
// Arbitrary CSS/HTML/JS is strictly prohibited.
type Branding struct {
	PrimaryColor    string
	SecondaryColor  string
	AccentColor     string
	LogoS3Key       string
	LogoURL         string
	BrandingVersion int
}

// Validate enforces strict #RRGGBB hex formatting, safe logo URLs, and WCAG readability invariants.
func (b Branding) Validate() error {
	if err := ValidateHexColor(b.PrimaryColor); err != nil {
		return fmt.Errorf("%w: primary_color %v", ErrInvalidBranding, err)
	}
	if err := ValidateHexColor(b.SecondaryColor); err != nil {
		return fmt.Errorf("%w: secondary_color %v", ErrInvalidBranding, err)
	}
	if strings.TrimSpace(b.AccentColor) != "" {
		if err := ValidateHexColor(b.AccentColor); err != nil {
			return fmt.Errorf("%w: accent_color %v", ErrInvalidBranding, err)
		}
	}
	if strings.TrimSpace(b.LogoURL) != "" {
		lower := strings.ToLower(strings.TrimSpace(b.LogoURL))
		if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
			return fmt.Errorf("%w: logo_url must use http:// or https:// scheme", ErrInvalidBranding)
		}
	}
	if b.BrandingVersion < 1 {
		return fmt.Errorf("%w: branding_version must be >= 1", ErrInvalidBranding)
	}
	// Ensure primary color supports WCAG AA (4.5:1) against at least one standard foreground (#FFFFFF or #0F172A).
	fg, err := RecommendedForeground(b.PrimaryColor)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBranding, err)
	}
	ok, err := MeetsWCAGAA(fg, b.PrimaryColor)
	if err != nil || !ok {
		return fmt.Errorf("%w: primary_color %s does not achieve WCAG AA 4.5:1 contrast with standard foregrounds", ErrLowContrast, b.PrimaryColor)
	}
	return nil
}

// ValidateHexColor enforces strict #RRGGBB 6-digit hex format.
func ValidateHexColor(hex string) error {
	if !hexColorPattern.MatchString(hex) {
		return fmt.Errorf("%w: %q must match ^#[0-9A-Fa-f]{6}$", ErrInvalidBranding, hex)
	}
	return nil
}

// RelativeLuminance computes WCAG 2.1 relative luminance (0.0 black to 1.0 white) for a #RRGGBB color.
func RelativeLuminance(hex string) (float64, error) {
	if err := ValidateHexColor(hex); err != nil {
		return 0, err
	}
	r, err := strconv.ParseUint(hex[1:3], 16, 8)
	if err != nil {
		return 0, err
	}
	g, err := strconv.ParseUint(hex[3:5], 16, 8)
	if err != nil {
		return 0, err
	}
	b, err := strconv.ParseUint(hex[5:7], 16, 8)
	if err != nil {
		return 0, err
	}

	lin := func(channel uint64) float64 {
		c := float64(channel) / 255.0
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}

	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b), nil
}

// ContrastRatio calculates the WCAG 2.1 contrast ratio between two #RRGGBB colors (1.0 to 21.0).
func ContrastRatio(hex1, hex2 string) (float64, error) {
	l1, err := RelativeLuminance(hex1)
	if err != nil {
		return 0, err
	}
	l2, err := RelativeLuminance(hex2)
	if err != nil {
		return 0, err
	}
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05), nil
}

// MeetsWCAGAA reports whether foreground and background meet WCAG 2.1 Level AA normal-text contrast (>= 4.5:1).
func MeetsWCAGAA(foregroundHex, backgroundHex string) (bool, error) {
	ratio, err := ContrastRatio(foregroundHex, backgroundHex)
	if err != nil {
		return false, err
	}
	return ratio >= WCAGAAStandardContrast, nil
}

// RecommendedForeground returns "#FFFFFF" or "#0F172A", whichever achieves higher WCAG contrast on backgroundHex.
func RecommendedForeground(backgroundHex string) (string, error) {
	whiteRatio, err := ContrastRatio("#FFFFFF", backgroundHex)
	if err != nil {
		return "", err
	}
	darkRatio, err := ContrastRatio("#0F172A", backgroundHex)
	if err != nil {
		return "", err
	}
	if whiteRatio >= darkRatio {
		return "#FFFFFF", nil
	}
	return "#0F172A", nil
}

// Organization represents a platform.organizations tenant entity.
type Organization struct {
	ID                 string
	Slug               string
	SchemaName         string
	BusinessName       string
	TradeName          string
	BusinessCategory   string
	ContactPhone       string
	ContactEmail       string
	Status             OrganizationStatus
	SuspendedAt        *time.Time
	SuspendedReason    string
	ArchivedAt         *time.Time
	ProvisioningStatus ProvisioningStatus
	SchemaVersion      int
	CountryCode        string
	CurrencyCode       string
	Timezone           string
	Locale             string
	RefPrefix          string
	RefPadding         int
	RefIncludeYear     bool
	WhatsAppEnabled    bool
	OwnerUserID        string
	OwnerEmail         string
	Branding           Branding
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// StaffMember represents a platform user's membership within a tenant organization.
type StaffMember struct {
	UserID             string
	Email              string
	FullName           string
	Phone              string
	RoleKey            string
	Status             string
	IsActive           bool
	MustChangePassword bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// PlatformAuditLog represents an immutable platform control-plane audit log entry.
type PlatformAuditLog struct {
	ID                   string
	ActorUserID          string
	ActorEmail           string
	ActorAudience        string
	Action               string
	TargetOrganizationID string
	TargetResourceType   string
	TargetResourceID     string
	Reason               string
	BeforeJSON           map[string]any
	AfterJSON            map[string]any
	RequestID            string
	Result               string
	CreatedAt            time.Time
}

// AuditLogFilter narrows the HQ global audit log. Empty fields match everything.
type AuditLogFilter struct {
	Action         string
	ActorEmail     string // case-insensitive substring
	OrganizationID string
	ResourceID     string
	Result         string
	From, To       time.Time
	// BeforeCreatedAt/BeforeID continue a page (keyset pagination on created_at DESC, id DESC).
	BeforeCreatedAt time.Time
	BeforeID        string
	Limit           int
}

// Validate enforces invariants on an Organization record.
func (o Organization) Validate() error {
	if strings.TrimSpace(o.ID) == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidOrganization)
	}
	if err := ValidateSlug(o.Slug); err != nil {
		return err
	}
	if !schemaPattern.MatchString(o.SchemaName) {
		return fmt.Errorf("%w: schema_name %q must be immutable tenant_<hex>", ErrInvalidOrganization, o.SchemaName)
	}
	nameLen := len(strings.TrimSpace(o.BusinessName))
	if nameLen < 2 || nameLen > 120 {
		return fmt.Errorf("%w: business_name must be between 2 and 120 characters", ErrInvalidOrganization)
	}
	if !o.Status.Valid() {
		return fmt.Errorf("%w: invalid status %q", ErrInvalidOrganization, o.Status)
	}
	if !o.ProvisioningStatus.Valid() {
		return fmt.Errorf("%w: invalid provisioning_status %q", ErrInvalidOrganization, o.ProvisioningStatus)
	}
	if len(o.CountryCode) != 2 || o.CountryCode != strings.ToUpper(o.CountryCode) {
		return fmt.Errorf("%w: country_code must be 2 uppercase ISO 3166-1 letters", ErrInvalidOrganization)
	}
	if len(o.CurrencyCode) != 3 || o.CurrencyCode != strings.ToUpper(o.CurrencyCode) {
		return fmt.Errorf("%w: currency_code must be 3 uppercase ISO 4217 letters", ErrInvalidOrganization)
	}
	if strings.TrimSpace(o.Timezone) == "" {
		return fmt.Errorf("%w: timezone is required", ErrInvalidOrganization)
	}
	if strings.TrimSpace(o.RefPrefix) != "" && !refPrefixPattern.MatchString(o.RefPrefix) {
		return fmt.Errorf("%w: reference_prefix must be 2..10 uppercase alphanumeric characters", ErrInvalidOrganization)
	}
	if err := o.Branding.Validate(); err != nil {
		return err
	}
	return nil
}

// ValidateSlug verifies a URL-safe lowercase organization slug.
func ValidateSlug(slug string) error {
	if len(slug) < 2 || len(slug) > 64 || !slugPattern.MatchString(slug) {
		return fmt.Errorf("%w: slug %q must be 2..64 lowercase alphanumeric hyphenated characters", ErrInvalidOrganization, slug)
	}
	return nil
}

// ValidateRefPrefix verifies an uppercase 2..10 alphanumeric work order reference prefix.
func ValidateRefPrefix(prefix string) error {
	if !refPrefixPattern.MatchString(prefix) {
		return fmt.Errorf("%w: reference_prefix %q must be 2..10 uppercase alphanumeric characters", ErrInvalidOrganization, prefix)
	}
	return nil
}

// ValidateSchemaName verifies that a PostgreSQL schema identifier matches Tevvit's immutable internal format.
func ValidateSchemaName(schema string) error {
	if !schemaPattern.MatchString(schema) {
		return fmt.Errorf("%w: schema_name %q must be immutable tenant_<hex>", ErrInvalidOrganization, schema)
	}
	return nil
}

// Sentinel domain errors for organizations and branding.
var (
	ErrOrganizationNotFound    = errors.New("organization not found")
	ErrOrganizationSlugTaken   = errors.New("organization slug already exists")
	ErrOrganizationSuspended   = errors.New("organization is suspended")
	ErrOrganizationArchived    = errors.New("organization is archived")
	ErrInvalidOrganization     = errors.New("invalid organization")
	ErrInvalidBranding         = errors.New("invalid organization branding")
	ErrLowContrast             = errors.New("branding color fails WCAG contrast check")
	ErrBrandingVersionConflict = errors.New("organization branding config_version conflict")
	ErrForbiddenFieldMutation  = errors.New("modification of platform-controlled commercial or entitlement fields is forbidden")
	ErrProvisioningFailed      = errors.New("tenant schema provisioning failed")
	ErrStaffNotFound           = errors.New("staff member not found")
	ErrStaffLimitReached       = errors.New("organization has reached its maximum active staff limit")
	ErrInvalidStaffRole        = errors.New("invalid staff role")
	ErrLastOwnerProtected      = errors.New("cannot demote or deactivate the last active organization owner")
	ErrCannotDeactivateSelf    = errors.New("cannot deactivate your own staff membership")
	ErrInvalidLifecycleAction  = errors.New("invalid organization lifecycle action")
	ErrStaffForbidden          = errors.New("insufficient permissions for this staff operation")
)
