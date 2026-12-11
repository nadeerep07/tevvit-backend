package application

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
)

// EntitlementsChecker verifies whether an organization's subscription allows write operations.
type EntitlementsChecker interface {
	CheckWriteAllowed(ctx context.Context, organizationID string) error
}

// CreateCustomerInput contains validated fields for registering a new customer.
type CreateCustomerInput struct {
	FullName          string
	PhoneE164         string
	Email             string
	WhatsAppConsent   bool
	PreferredLanguage string
	Notes             string
	IdempotencyKey    string
}

// UpdateCustomerInput contains partial update fields for an existing customer.
type UpdateCustomerInput struct {
	FullName          *string
	PhoneE164         *string
	Email             *string
	WhatsAppConsent   *bool
	PreferredLanguage *string
	Notes             *string
}

// Option configures optional collaborators on customers.Service.
type Option func(*Service)

// WithEntitlementsChecker wires a subscription write-entitlement check.
func WithEntitlementsChecker(c EntitlementsChecker) Option {
	return func(s *Service) {
		if c != nil {
			s.entitlements = c
		}
	}
}

// WithClock overrides the clock function for deterministic testing.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// Service implements tenant-scoped customer directory operations.
type Service struct {
	repo         CustomerRepository
	entitlements EntitlementsChecker
	now          func() time.Time
}

// NewService constructs a customers application service.
func NewService(repo CustomerRepository, opts ...Option) *Service {
	if repo == nil {
		repo = NewInMemoryCustomerRepository()
	}
	s := &Service{
		repo: repo,
		now:  func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// CreateCustomer registers a new customer inside organizationID with optional idempotency deduplication.
func (s *Service) CreateCustomer(ctx context.Context, organizationID string, in CreateCustomerInput) (domain.Customer, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return domain.Customer{}, fmt.Errorf("%w: organization_id is required", domain.ErrInvalidCustomer)
	}
	if s.entitlements != nil {
		if err := s.entitlements.CheckWriteAllowed(ctx, orgID); err != nil {
			return domain.Customer{}, err
		}
	}

	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.repo.GetByIdempotencyKey(ctx, orgID, idemKey)
		if err != nil {
			return domain.Customer{}, err
		}
		if existing != nil {
			return *existing, nil
		}
	}

	id, err := newUUIDv4()
	if err != nil {
		return domain.Customer{}, err
	}

	prefLang := strings.TrimSpace(in.PreferredLanguage)
	if prefLang == "" {
		prefLang = domain.DefaultPreferredLanguage
	}

	now := s.now().UTC()
	customer := domain.Customer{
		ID:                id,
		OrganizationID:    orgID,
		FullName:          strings.TrimSpace(in.FullName),
		PhoneE164:         strings.TrimSpace(in.PhoneE164),
		Email:             strings.ToLower(strings.TrimSpace(in.Email)),
		WhatsAppConsent:   in.WhatsAppConsent,
		PreferredLanguage: prefLang,
		Notes:             strings.TrimSpace(in.Notes),
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	if err := customer.Validate(); err != nil {
		return domain.Customer{}, err
	}

	if err := s.repo.Create(ctx, orgID, customer); err != nil {
		return domain.Customer{}, err
	}

	if idemKey != "" {
		_ = s.repo.SaveIdempotencyKey(ctx, orgID, idemKey, customer.ID)
	}

	return customer, nil
}

// GetCustomer retrieves a customer by ID strictly scoped to organizationID.
func (s *Service) GetCustomer(ctx context.Context, organizationID, customerID string) (domain.Customer, error) {
	orgID := strings.TrimSpace(organizationID)
	custID := strings.TrimSpace(customerID)
	if orgID == "" || custID == "" {
		return domain.Customer{}, domain.ErrCustomerNotFound
	}
	c, err := s.repo.GetByID(ctx, orgID, custID)
	if err != nil {
		return domain.Customer{}, err
	}
	if c == nil {
		return domain.Customer{}, domain.ErrCustomerNotFound
	}
	return *c, nil
}

// UpdateCustomer applies partial updates to a customer strictly scoped to organizationID.
func (s *Service) UpdateCustomer(ctx context.Context, organizationID, customerID string, in UpdateCustomerInput) (domain.Customer, error) {
	orgID := strings.TrimSpace(organizationID)
	custID := strings.TrimSpace(customerID)
	if orgID == "" || custID == "" {
		return domain.Customer{}, domain.ErrCustomerNotFound
	}
	if s.entitlements != nil {
		if err := s.entitlements.CheckWriteAllowed(ctx, orgID); err != nil {
			return domain.Customer{}, err
		}
	}

	existing, err := s.repo.GetByID(ctx, orgID, custID)
	if err != nil {
		return domain.Customer{}, err
	}
	if existing == nil {
		return domain.Customer{}, domain.ErrCustomerNotFound
	}

	updated := *existing
	if in.FullName != nil {
		updated.FullName = strings.TrimSpace(*in.FullName)
	}
	if in.PhoneE164 != nil {
		updated.PhoneE164 = strings.TrimSpace(*in.PhoneE164)
	}
	if in.Email != nil {
		updated.Email = strings.ToLower(strings.TrimSpace(*in.Email))
	}
	if in.WhatsAppConsent != nil {
		updated.WhatsAppConsent = *in.WhatsAppConsent
	}
	if in.PreferredLanguage != nil {
		lang := strings.TrimSpace(*in.PreferredLanguage)
		if lang != "" {
			updated.PreferredLanguage = lang
		}
	}
	if in.Notes != nil {
		updated.Notes = strings.TrimSpace(*in.Notes)
	}
	updated.UpdatedAt = s.now().UTC()

	if err := updated.Validate(); err != nil {
		return domain.Customer{}, err
	}

	if err := s.repo.Update(ctx, orgID, updated); err != nil {
		return domain.Customer{}, err
	}
	return updated, nil
}

// ListCustomers searches and paginates customers strictly within organizationID.
func (s *Service) ListCustomers(ctx context.Context, organizationID string, filter ListFilter) (ListResult, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return ListResult{Items: []domain.Customer{}}, nil
	}
	if filter.Limit <= 0 {
		filter.Limit = 25
	}
	if filter.Limit > 100 {
		filter.Limit = 100
	}
	return s.repo.List(ctx, orgID, filter)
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
