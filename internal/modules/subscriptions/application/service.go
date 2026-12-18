package application

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

// SubscriptionRepository defines consumer-side persistence for versioned subscription agreements.
type SubscriptionRepository interface {
	Create(ctx context.Context, agreement domain.SubscriptionAgreement) (domain.SubscriptionAgreement, error)
	GetLatestByOrganization(ctx context.Context, organizationID string) (*domain.SubscriptionAgreement, error)
	ListByOrganization(ctx context.Context, organizationID string) ([]domain.SubscriptionAgreement, error)
}

// CreateAgreementInput contains validated commercial parameters for a custom negotiated subscription.
type CreateAgreementInput struct {
	OrganizationID             string
	PlanName                   string
	Status                     domain.SubscriptionStatus
	BillingInterval            domain.BillingInterval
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
	CustomTerms                string
	InternalNotes              string
	CreatedBy                  string
	IdempotencyKey             string
}

// Service manages individually negotiated custom subscription agreements and entitlement resolution.
type Service struct {
	repo SubscriptionRepository
	now  func() time.Time
}

// NewService constructs a subscriptions application service.
func NewService(repo SubscriptionRepository) *Service {
	if repo == nil {
		repo = NewInMemorySubscriptionRepository()
	}
	return &Service{
		repo: repo,
		now:  func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock function for deterministic testing.
func (s *Service) WithClock(now func() time.Time) *Service {
	if now != nil {
		s.now = now
	}
	return s
}

// CreateAgreement creates a new versioned subscription agreement snapshot for an organization.
// Only Tevvit Platform Super Admins may invoke this operation.
func (s *Service) CreateAgreement(ctx context.Context, in CreateAgreementInput) (domain.SubscriptionAgreement, error) {
	orgID := strings.TrimSpace(in.OrganizationID)
	if orgID == "" {
		return domain.SubscriptionAgreement{}, fmt.Errorf("%w: organization_id is required", domain.ErrInvalidAgreement)
	}

	now := s.now().UTC()
	status := in.Status
	if status == "" {
		status = domain.StatusActive
	}

	effectiveFrom := in.EffectiveFrom
	if effectiveFrom.IsZero() {
		effectiveFrom = now
	}

	featureFlags := make(map[string]bool, len(in.EnabledModules)+len(in.FeatureFlags))
	for _, mod := range in.EnabledModules {
		m := strings.TrimSpace(mod)
		if m != "" {
			featureFlags[m] = true
		}
	}
	for k, v := range in.FeatureFlags {
		key := strings.TrimSpace(k)
		if key != "" {
			featureFlags[key] = v
		}
	}

	enabledModules := make([]string, 0, len(featureFlags))
	for k, v := range featureFlags {
		if v {
			enabledModules = append(enabledModules, k)
		}
	}
	slices.Sort(enabledModules)

	var graceEndsAt *time.Time
	if in.GracePeriodDays > 0 && !in.CurrentPeriodEnd.IsZero() {
		g := in.CurrentPeriodEnd.UTC().Add(time.Duration(in.GracePeriodDays) * 24 * time.Hour)
		graceEndsAt = &g
	}

	id, err := newUUIDv4()
	if err != nil {
		return domain.SubscriptionAgreement{}, err
	}

	ag := domain.SubscriptionAgreement{
		ID:                         id,
		OrganizationID:             orgID,
		Version:                    1, // The repository assigns versions while locking the organization row.
		PlanName:                   strings.TrimSpace(in.PlanName),
		Status:                     status,
		BillingInterval:            in.BillingInterval,
		RecurringPriceMinor:        in.RecurringPriceMinor,
		SetupFeeMinor:              in.SetupFeeMinor,
		CurrencyCode:               strings.ToUpper(strings.TrimSpace(in.CurrencyCode)),
		MaxStaffUsers:              in.MaxStaffUsers,
		MaxBranches:                in.MaxBranches,
		MaxStorageMB:               in.MaxStorageMB,
		MaxWhatsAppMessagesMonthly: in.MaxWhatsAppMessagesMonthly,
		EnabledModules:             enabledModules,
		FeatureFlags:               featureFlags,
		GracePeriodDays:            in.GracePeriodDays,
		EffectiveFrom:              effectiveFrom.UTC(),
		CurrentPeriodEnd:           in.CurrentPeriodEnd.UTC(),
		GraceEndsAt:                graceEndsAt,
		CustomTerms:                strings.TrimSpace(in.CustomTerms),
		InternalNotes:              strings.TrimSpace(in.InternalNotes),
		CreatedBy:                  strings.TrimSpace(in.CreatedBy),
		IdempotencyKey:             strings.TrimSpace(in.IdempotencyKey),
		CreatedAt:                  now,
	}

	if err := ag.Validate(); err != nil {
		return domain.SubscriptionAgreement{}, err
	}
	if ag.IdempotencyKey != "" && len(ag.IdempotencyKey) > 128 {
		return domain.SubscriptionAgreement{}, fmt.Errorf("%w: idempotency key is too long", domain.ErrInvalidAgreement)
	}
	if _, err := json.Marshal(ag.FeatureFlags); err != nil {
		return domain.SubscriptionAgreement{}, fmt.Errorf("%w: invalid feature flags", domain.ErrInvalidAgreement)
	}

	created, err := s.repo.Create(ctx, ag)
	if err != nil {
		return domain.SubscriptionAgreement{}, err
	}
	return created, nil
}

// GetActiveAgreement returns the latest versioned subscription agreement for an organization.
func (s *Service) GetActiveAgreement(ctx context.Context, organizationID string) (domain.SubscriptionAgreement, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return domain.SubscriptionAgreement{}, domain.ErrAgreementNotFound
	}
	ag, err := s.repo.GetLatestByOrganization(ctx, orgID)
	if err != nil {
		return domain.SubscriptionAgreement{}, err
	}
	if ag == nil {
		return domain.SubscriptionAgreement{}, domain.ErrAgreementNotFound
	}
	return *ag, nil
}

// ListAgreements returns all versioned agreements for an organization, newest version first.
func (s *Service) ListAgreements(ctx context.Context, organizationID string) ([]domain.SubscriptionAgreement, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return nil, domain.ErrAgreementNotFound
	}
	return s.repo.ListByOrganization(ctx, orgID)
}

// ResolveEntitlements evaluates the organization's active agreement and returns its effective entitlements.
func (s *Service) ResolveEntitlements(ctx context.Context, organizationID string) (domain.Entitlements, error) {
	ag, err := s.GetActiveAgreement(ctx, organizationID)
	if err != nil {
		return domain.Entitlements{}, err
	}
	return domain.ResolveEntitlementsFromAgreement(ag, s.now().UTC()), nil
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
