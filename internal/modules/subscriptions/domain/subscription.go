package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// SubscriptionStatus represents the lifecycle state of a tenant's custom subscription agreement.
type SubscriptionStatus string

const (
	StatusTrial       SubscriptionStatus = "TRIAL"
	StatusActive      SubscriptionStatus = "ACTIVE"
	StatusPaymentDue  SubscriptionStatus = "PAYMENT_DUE"
	StatusGracePeriod SubscriptionStatus = "GRACE_PERIOD"
	StatusExpired     SubscriptionStatus = "EXPIRED"
	StatusSuspended   SubscriptionStatus = "SUSPENDED"
	StatusCancelled   SubscriptionStatus = "CANCELLED"
)

// Valid reports whether the subscription status is a recognized lifecycle state.
func (s SubscriptionStatus) Valid() bool {
	switch s {
	case StatusTrial, StatusActive, StatusPaymentDue, StatusGracePeriod, StatusExpired, StatusSuspended, StatusCancelled:
		return true
	default:
		return false
	}
}

// AllowsOperationalReads reports whether operational read queries are permitted in this state.
// Per SUBSCRIPTIONS.md (OD-03), EXPIRED allows read-only access and data export,
// while SUSPENDED and CANCELLED block operational reads.
func (s SubscriptionStatus) AllowsOperationalReads() bool {
	switch s {
	case StatusTrial, StatusActive, StatusPaymentDue, StatusGracePeriod, StatusExpired:
		return true
	default:
		return false
	}
}

// AllowsOperationalWrites reports whether state-mutating shop operations are permitted.
// EXPIRED, SUSPENDED, and CANCELLED subscriptions strictly block operational writes.
func (s SubscriptionStatus) AllowsOperationalWrites() bool {
	switch s {
	case StatusTrial, StatusActive, StatusPaymentDue, StatusGracePeriod:
		return true
	default:
		return false
	}
}

// BillingInterval represents the negotiated commercial billing cadence.
type BillingInterval string

const (
	IntervalMonthly   BillingInterval = "MONTHLY"
	IntervalQuarterly BillingInterval = "QUARTERLY"
	IntervalAnnual    BillingInterval = "ANNUAL"
	IntervalCustom    BillingInterval = "CUSTOM"
)

// Valid reports whether the billing interval is supported.
func (b BillingInterval) Valid() bool {
	switch b {
	case IntervalMonthly, IntervalQuarterly, IntervalAnnual, IntervalCustom:
		return true
	default:
		return false
	}
}

// SubscriptionAgreement is an independent, versioned commercial agreement snapshot for one organization.
// Monetary amounts are strictly stored in integer minor units alongside an ISO 4217 currency code.
type SubscriptionAgreement struct {
	ID                         string
	OrganizationID             string
	Version                    int
	PlanName                   string
	Status                     SubscriptionStatus
	BillingInterval            BillingInterval
	RecurringPriceMinor        int64
	SetupFeeMinor              int64
	CurrencyCode               string
	MaxStaffUsers              int64
	MaxBranches                int64
	MaxStorageMB               int64
	MaxWhatsAppMessagesMonthly int64
	EnabledModules             []string
	FeatureFlags               map[string]bool
	GracePeriodDays            int
	EffectiveFrom              time.Time
	CurrentPeriodEnd           time.Time
	GraceEndsAt                *time.Time
	CustomTerms                string
	InternalNotes              string
	CreatedBy                  string
	IdempotencyKey             string
	CreatedAt                  time.Time
}

// Validate enforces commercial, financial, and lifecycle invariants on a subscription agreement.
func (a SubscriptionAgreement) Validate() error {
	if strings.TrimSpace(a.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidAgreement)
	}
	if a.Version < 1 {
		return fmt.Errorf("%w: version must be >= 1", ErrInvalidAgreement)
	}
	if strings.TrimSpace(a.PlanName) == "" {
		return fmt.Errorf("%w: plan_name is required", ErrInvalidAgreement)
	}
	if !a.Status.Valid() {
		return fmt.Errorf("%w: unsupported subscription status %q", ErrInvalidAgreement, a.Status)
	}
	if !a.BillingInterval.Valid() {
		return fmt.Errorf("%w: unsupported billing interval %q", ErrInvalidAgreement, a.BillingInterval)
	}
	if a.RecurringPriceMinor < 0 {
		return fmt.Errorf("%w: recurring_price_minor must be >= 0", ErrInvalidMoney)
	}
	if a.SetupFeeMinor < 0 {
		return fmt.Errorf("%w: setup_fee_minor must be >= 0", ErrInvalidMoney)
	}
	if err := ValidateCurrencyCode(a.CurrencyCode); err != nil {
		return err
	}
	if a.MaxStaffUsers < 0 || a.MaxBranches < 0 || a.MaxStorageMB < 0 || a.MaxWhatsAppMessagesMonthly < 0 {
		return fmt.Errorf("%w: usage limits must be >= 0", ErrInvalidAgreement)
	}
	if a.GracePeriodDays < 0 || a.GracePeriodDays > 90 {
		return fmt.Errorf("%w: grace_period_days must be between 0 and 90", ErrInvalidAgreement)
	}
	if !a.EffectiveFrom.IsZero() && !a.CurrentPeriodEnd.IsZero() && !a.CurrentPeriodEnd.After(a.EffectiveFrom) {
		return fmt.Errorf("%w: current_period_end must be after effective_from", ErrInvalidAgreement)
	}
	return nil
}

// ValidateCurrencyCode verifies a strict 3-letter uppercase ISO 4217 currency code.
func ValidateCurrencyCode(code string) error {
	if len(code) != 3 {
		return fmt.Errorf("%w: %q must be 3 uppercase ISO 4217 letters", ErrInvalidCurrency, code)
	}
	for i := 0; i < 3; i++ {
		if code[i] < 'A' || code[i] > 'Z' {
			return fmt.Errorf("%w: %q must be 3 uppercase ISO 4217 letters", ErrInvalidCurrency, code)
		}
	}
	return nil
}

// UsageLimitItem reports a configured usage cap and current utilization.
type UsageLimitItem struct {
	LimitKey string
	MaxValue *int64
	Used     int64
}

// Entitlements is the resolved server-side feature and usage-limit snapshot for an organization.
type Entitlements struct {
	OrganizationID             string
	AgreementID                string
	AgreementVersion           int
	PlanName                   string
	Status                     SubscriptionStatus
	ReadOnlyMode               bool
	StartsAt                   *time.Time
	EndsAt                     *time.Time
	GraceEndsAt                *time.Time
	EnabledModules             []string
	Features                   map[string]bool
	MaxStaffUsers              int64
	MaxBranches                int64
	MaxStorageMB               int64
	MaxWhatsAppMessagesMonthly int64
	UsageLimits                []UsageLimitItem
}

// CanWriteOperations reports whether the organization is allowed to perform mutating operations.
// EXPIRED, SUSPENDED, and CANCELLED subscriptions enforce read-only / blocked writes per OD-03.
func (e Entitlements) CanWriteOperations() bool {
	return e.Status.AllowsOperationalWrites() && !e.ReadOnlyMode
}

// CanReadOperations reports whether the organization is allowed to perform operational reads.
func (e Entitlements) CanReadOperations() bool {
	return e.Status.AllowsOperationalReads()
}

// IsModuleEnabled reports whether a named feature/module is enabled for this organization.
// Suspended or cancelled organizations have all operational modules disabled.
func (e Entitlements) IsModuleEnabled(module string) bool {
	if !e.CanReadOperations() {
		return false
	}
	key := strings.TrimSpace(module)
	if key == "" {
		return false
	}
	if enabled, ok := e.Features[key]; ok {
		return enabled
	}
	return slices.Contains(e.EnabledModules, key)
}

// ResolveEntitlementsFromAgreement computes the authoritative Entitlements snapshot at time now.
func ResolveEntitlementsFromAgreement(ag SubscriptionAgreement, now time.Time) Entitlements {
	effectiveStatus := computeEffectiveStatus(ag, now)
	readOnly := !effectiveStatus.AllowsOperationalWrites()

	features := make(map[string]bool, len(ag.EnabledModules)+len(ag.FeatureFlags))
	for _, m := range ag.EnabledModules {
		m = strings.TrimSpace(m)
		if m != "" {
			features[m] = true
		}
	}
	for k, v := range ag.FeatureFlags {
		k = strings.TrimSpace(k)
		if k != "" {
			features[k] = v
		}
	}

	enabledModules := make([]string, 0, len(features))
	for k, v := range features {
		if v {
			enabledModules = append(enabledModules, k)
		}
	}
	slices.Sort(enabledModules)

	var startsAt, endsAt, graceEndsAt *time.Time
	if !ag.EffectiveFrom.IsZero() {
		t := ag.EffectiveFrom.UTC()
		startsAt = &t
	}
	if !ag.CurrentPeriodEnd.IsZero() {
		t := ag.CurrentPeriodEnd.UTC()
		endsAt = &t
	}
	if ag.GraceEndsAt != nil {
		t := ag.GraceEndsAt.UTC()
		graceEndsAt = &t
	} else if ag.GracePeriodDays > 0 && !ag.CurrentPeriodEnd.IsZero() {
		t := ag.CurrentPeriodEnd.UTC().Add(time.Duration(ag.GracePeriodDays) * 24 * time.Hour)
		graceEndsAt = &t
	}

	limits := []UsageLimitItem{
		newUsageLimit("max_staff_users", ag.MaxStaffUsers),
		newUsageLimit("max_branches", ag.MaxBranches),
		newUsageLimit("max_storage_mb", ag.MaxStorageMB),
		newUsageLimit("max_whatsapp_messages_monthly", ag.MaxWhatsAppMessagesMonthly),
	}

	return Entitlements{
		OrganizationID:             ag.OrganizationID,
		AgreementID:                ag.ID,
		AgreementVersion:           ag.Version,
		PlanName:                   ag.PlanName,
		Status:                     effectiveStatus,
		ReadOnlyMode:               readOnly,
		StartsAt:                   startsAt,
		EndsAt:                     endsAt,
		GraceEndsAt:                graceEndsAt,
		EnabledModules:             enabledModules,
		Features:                   features,
		MaxStaffUsers:              ag.MaxStaffUsers,
		MaxBranches:                ag.MaxBranches,
		MaxStorageMB:               ag.MaxStorageMB,
		MaxWhatsAppMessagesMonthly: ag.MaxWhatsAppMessagesMonthly,
		UsageLimits:                limits,
	}
}

func computeEffectiveStatus(ag SubscriptionAgreement, now time.Time) SubscriptionStatus {
	// Explicit administrative or terminal states always take precedence.
	switch ag.Status {
	case StatusSuspended, StatusCancelled, StatusExpired:
		return ag.Status
	}

	if ag.CurrentPeriodEnd.IsZero() || now.Before(ag.CurrentPeriodEnd) {
		return ag.Status
	}

	// Period has ended: check grace window before transitioning to EXPIRED.
	var graceEnd time.Time
	if ag.GraceEndsAt != nil {
		graceEnd = *ag.GraceEndsAt
	} else if ag.GracePeriodDays > 0 {
		graceEnd = ag.CurrentPeriodEnd.Add(time.Duration(ag.GracePeriodDays) * 24 * time.Hour)
	}

	if !graceEnd.IsZero() && now.Before(graceEnd) {
		return StatusGracePeriod
	}
	return StatusExpired
}

func newUsageLimit(key string, maxVal int64) UsageLimitItem {
	var ptr *int64
	if maxVal > 0 {
		v := maxVal
		ptr = &v
	}
	return UsageLimitItem{
		LimitKey: key,
		MaxValue: ptr,
		Used:     0,
	}
}

// Sentinel domain errors for subscription agreements and entitlements.
var (
	ErrAgreementNotFound     = errors.New("subscription agreement not found")
	ErrInvalidAgreement      = errors.New("invalid subscription agreement")
	ErrInvalidCurrency       = errors.New("invalid ISO 4217 currency code")
	ErrInvalidMoney          = errors.New("invalid monetary amount")
	ErrSubscriptionReadOnly  = errors.New("subscription is in read-only mode")
	ErrSubscriptionSuspended = errors.New("organization subscription is suspended")
)
