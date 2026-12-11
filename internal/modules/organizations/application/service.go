package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

// ListFilter specifies optional filters for listing platform organizations.
type ListFilter struct {
	Status             domain.OrganizationStatus
	ProvisioningStatus domain.ProvisioningStatus
	Query              string
	Limit              int
}

// OrganizationRepository defines consumer-side persistence for tenant organizations.
type OrganizationRepository interface {
	Create(ctx context.Context, org domain.Organization) error
	GetByID(ctx context.Context, id string) (*domain.Organization, error)
	GetBySlug(ctx context.Context, slug string) (*domain.Organization, error)
	Update(ctx context.Context, org domain.Organization) error
	List(ctx context.Context, filter ListFilter) ([]domain.Organization, error)
	ListByIDs(ctx context.Context, ids []string) ([]domain.Organization, error)
}

// ProvisionInput specifies parameters passed to the tenant schema provisioner port.
type ProvisionInput struct {
	OrganizationID string
	SchemaName     string
}

// ProvisionOutput reports the outcome of automated tenant schema provisioning.
type ProvisionOutput struct {
	RunID          string
	SchemaName     string
	AppliedVersion int
	Status         string
}

// TenantProvisioningPort is the consumer-side interface wired to internal/platform/tenant.Provisioner.
type TenantProvisioningPort interface {
	Provision(ctx context.Context, req ProvisionInput) (ProvisionOutput, error)
}

// InMemoryProvisioner is a safe local/dev TenantProvisioningPort when no live Postgres pool is attached.
type InMemoryProvisioner struct {
	TargetVersion int
}

// Provision simulates successful idempotent schema provisioning in local in-memory mode.
func (p InMemoryProvisioner) Provision(_ context.Context, req ProvisionInput) (ProvisionOutput, error) {
	if err := domain.ValidateSchemaName(req.SchemaName); err != nil {
		return ProvisionOutput{}, err
	}
	ver := p.TargetVersion
	if ver <= 0 {
		ver = 1
	}
	runID, _ := newUUIDv4()
	return ProvisionOutput{
		RunID:          runID,
		SchemaName:     req.SchemaName,
		AppliedVersion: ver,
		Status:         "READY",
	}, nil
}

// EntitlementsReader is the consumer-side interface wired to subscriptions.Service.
type EntitlementsReader interface {
	ResolveEntitlements(ctx context.Context, organizationID string) (subdomain.Entitlements, error)
}

// SubscriptionCreator creates an initial custom subscription agreement during organization onboarding.
type SubscriptionCreator interface {
	CreateAgreement(ctx context.Context, in subapp.CreateAgreementInput) (subdomain.SubscriptionAgreement, error)
}

// UserMembership represents a user's active membership in an organization.
type UserMembership struct {
	OrganizationID string
	RoleKey        string
}

// MembershipDirectory lists active memberships and optionally provisions owner memberships during onboarding.
type MembershipDirectory interface {
	ListActiveMemberships(ctx context.Context, userID string) ([]UserMembership, error)
}

// OwnerProvisioner creates or links the initial Shop Owner account and membership during onboarding.
type OwnerProvisioner interface {
	EnsureOwnerMembership(ctx context.Context, orgID, email, fullName, phone string) (userID string, err error)
}

// OnboardInput holds Super Admin inputs for onboarding and provisioning a new tenant organization.
type OnboardInput struct {
	BusinessName        string
	BusinessCategory    string
	Slug                string
	CountryCode         string
	CurrencyCode        string
	Timezone            string
	Locale              string
	RefPrefix           string
	OwnerEmail          string
	OwnerFullName       string
	OwnerPhone          string
	PrimaryColor        string
	SecondaryColor      string
	AccentColor         string
	InitialSubscription *subapp.CreateAgreementInput
	ActorUserID         string
}

// PlatformOrganizationItem combines an Organization with its active subscription status for Super Admin views.
type PlatformOrganizationItem struct {
	Organization             domain.Organization
	ActiveSubscriptionStatus *subdomain.SubscriptionStatus
}

// UserOrganizationSummary represents an organization summary for GET /api/v1/organizations.
type UserOrganizationSummary struct {
	Organization domain.Organization
	RoleKey      string
}

// OrganizationBootstrap combines active organization branding/locale config and resolved entitlements.
type OrganizationBootstrap struct {
	Organization domain.Organization
	Entitlements *subdomain.Entitlements
}

// UpdateBrandingInput holds the strictly permitted Shop Owner branding & operational preference updates.
// Commercial pricing, usage limits, and subscription entitlements are intentionally excluded.
type UpdateBrandingInput struct {
	BusinessName          *string
	LogoURL               *string
	LogoS3Key             *string
	PrimaryColor          *string
	SecondaryColor        *string
	AccentColor           *string
	Timezone              *string
	Locale                *string
	RefPrefix             *string
	ExpectedConfigVersion *int
}

// Service implements organization onboarding, dynamic branding updates, and authenticated bootstrap.
type Service struct {
	repo            OrganizationRepository
	provisioner     TenantProvisioningPort
	entitlements    EntitlementsReader
	subCreator      SubscriptionCreator
	memberships     MembershipDirectory
	ownerProv       OwnerProvisioner
	schemaGenerator func() (string, error)
	now             func() time.Time
}

// Option configures optional collaborators on organizations.Service.
type Option func(*Service)

// WithProvisioner wires a TenantProvisioningPort (e.g., TenantProvisionerAdapter wrapping *tenant.Provisioner).
func WithProvisioner(p TenantProvisioningPort) Option {
	return func(s *Service) {
		if p != nil {
			s.provisioner = p
		}
	}
}

// WithSubscriptionService wires subscriptions.Service for both entitlement reads and onboarding creation.
func WithSubscriptionService(sub *subapp.Service) Option {
	return func(s *Service) {
		if sub != nil {
			s.entitlements = sub
			s.subCreator = sub
		}
	}
}

// WithEntitlementsReader wires a custom EntitlementsReader port.
func WithEntitlementsReader(r EntitlementsReader) Option {
	return func(s *Service) {
		if r != nil {
			s.entitlements = r
		}
	}
}

// WithMembershipDirectory wires a MembershipDirectory for listing a user's organizations.
func WithMembershipDirectory(m MembershipDirectory) Option {
	return func(s *Service) {
		if m != nil {
			s.memberships = m
		}
	}
}

// WithOwnerProvisioner wires an OwnerProvisioner to assign the initial owner membership on onboarding.
func WithOwnerProvisioner(p OwnerProvisioner) Option {
	return func(s *Service) {
		if p != nil {
			s.ownerProv = p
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

// WithSchemaNameGenerator overrides the immutable tenant_<hex> schema generator (e.g., tenant.GenerateSchemaName).
func WithSchemaNameGenerator(fn func() (string, error)) Option {
	return func(s *Service) {
		if fn != nil {
			s.schemaGenerator = fn
		}
	}
}

// NewService constructs an organizations application service.
func NewService(repo OrganizationRepository, opts ...Option) *Service {
	if repo == nil {
		repo = NewInMemoryOrganizationRepository()
	}
	svc := &Service{
		repo:            repo,
		provisioner:     InMemoryProvisioner{TargetVersion: 1},
		schemaGenerator: generateImmutableSchemaName,
		now:             func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(svc)
		}
	}
	return svc
}

// generateImmutableSchemaName produces a cryptographically random tenant_<12_hex> schema identifier.
func generateImmutableSchemaName() (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate tenant schema entropy: %w", err)
	}
	schema := "tenant_" + hex.EncodeToString(buf[:])
	if err := domain.ValidateSchemaName(schema); err != nil {
		return "", err
	}
	return schema, nil
}

// OnboardOrganization executes the full Super Admin tenant onboarding workflow:
//  1. Validates organization metadata and branding colors.
//  2. Generates an immutable tenant_<hex> schema name.
//  3. Creates the organization record in PROVISIONING state.
//  4. Invokes TenantProvisioningPort to provision schema, migrations, and default seed data.
//  5. Creates the initial custom negotiated SubscriptionAgreement.
//  6. Assigns the initial Shop Owner membership (if OwnerProvisioner is wired).
func (s *Service) OnboardOrganization(ctx context.Context, in OnboardInput) (PlatformOrganizationItem, error) {
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	if err := domain.ValidateSlug(slug); err != nil {
		return PlatformOrganizationItem{}, err
	}

	existing, err := s.repo.GetBySlug(ctx, slug)
	if err != nil {
		return PlatformOrganizationItem{}, err
	}
	if existing != nil {
		return PlatformOrganizationItem{}, domain.ErrOrganizationSlugTaken
	}

	ownerEmail := strings.ToLower(strings.TrimSpace(in.OwnerEmail))
	if ownerEmail == "" || !strings.Contains(ownerEmail, "@") {
		return PlatformOrganizationItem{}, fmt.Errorf("%w: valid owner_email is required", domain.ErrInvalidOrganization)
	}
	if len(strings.TrimSpace(in.OwnerFullName)) < 2 {
		return PlatformOrganizationItem{}, fmt.Errorf("%w: owner_full_name must be at least 2 characters", domain.ErrInvalidOrganization)
	}

	schemaName, err := s.schemaGenerator()
	if err != nil {
		return PlatformOrganizationItem{}, fmt.Errorf("generate tenant schema: %w", err)
	}

	orgID, err := newUUIDv4()
	if err != nil {
		return PlatformOrganizationItem{}, err
	}

	primaryColor := strings.TrimSpace(in.PrimaryColor)
	if primaryColor == "" {
		primaryColor = domain.DefaultPrimaryColor
	}
	secondaryColor := strings.TrimSpace(in.SecondaryColor)
	if secondaryColor == "" {
		secondaryColor = domain.DefaultSecondaryColor
	}
	locale := strings.TrimSpace(in.Locale)
	if locale == "" {
		locale = domain.DefaultLocale
	}
	timezone := strings.TrimSpace(in.Timezone)
	if timezone == "" {
		timezone = domain.DefaultTimezone
	}
	refPrefix := strings.ToUpper(strings.TrimSpace(in.RefPrefix))
	if refPrefix == "" {
		refPrefix = deriveRefPrefix(slug)
	}

	now := s.now().UTC()
	org := domain.Organization{
		ID:                 orgID,
		Slug:               slug,
		SchemaName:         schemaName,
		BusinessName:       strings.TrimSpace(in.BusinessName),
		BusinessCategory:   strings.TrimSpace(in.BusinessCategory),
		Status:             domain.OrgStatusProvisioning,
		ProvisioningStatus: domain.ProvisioningPending,
		CountryCode:        strings.ToUpper(strings.TrimSpace(in.CountryCode)),
		CurrencyCode:       strings.ToUpper(strings.TrimSpace(in.CurrencyCode)),
		Timezone:           timezone,
		Locale:             locale,
		RefPrefix:          refPrefix,
		RefPadding:         domain.DefaultRefPadding,
		RefIncludeYear:     false,
		OwnerEmail:         ownerEmail,
		Branding: domain.Branding{
			PrimaryColor:    primaryColor,
			SecondaryColor:  secondaryColor,
			AccentColor:     strings.TrimSpace(in.AccentColor),
			BrandingVersion: 1,
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := org.Validate(); err != nil {
		return PlatformOrganizationItem{}, err
	}

	if err := s.repo.Create(ctx, org); err != nil {
		return PlatformOrganizationItem{}, err
	}

	// Provision tenant schema via consumer-side port.
	provRes, err := s.provisioner.Provision(ctx, ProvisionInput{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		org.ProvisioningStatus = domain.ProvisioningFailed
		org.UpdatedAt = s.now().UTC()
		_ = s.repo.Update(ctx, org)
		return PlatformOrganizationItem{}, fmt.Errorf("%w: %v", domain.ErrProvisioningFailed, err)
	}

	org.Status = domain.OrgStatusActive
	org.ProvisioningStatus = domain.ProvisioningReady
	org.SchemaVersion = provRes.AppliedVersion
	org.UpdatedAt = s.now().UTC()

	// Assign owner membership if wired.
	if s.ownerProv != nil {
		ownerUserID, err := s.ownerProv.EnsureOwnerMembership(ctx, org.ID, ownerEmail, strings.TrimSpace(in.OwnerFullName), strings.TrimSpace(in.OwnerPhone))
		if err != nil {
			return PlatformOrganizationItem{}, err
		}
		org.OwnerUserID = ownerUserID
	}

	if err := s.repo.Update(ctx, org); err != nil {
		return PlatformOrganizationItem{}, err
	}

	// Create initial custom subscription agreement.
	var activeSubStatus *subdomain.SubscriptionStatus
	if s.subCreator != nil {
		subIn := buildInitialSubscriptionInput(org, in.InitialSubscription, in.ActorUserID, now)
		ag, err := s.subCreator.CreateAgreement(ctx, subIn)
		if err != nil {
			return PlatformOrganizationItem{}, err
		}
		st := ag.Status
		activeSubStatus = &st
	}

	return PlatformOrganizationItem{
		Organization:             org,
		ActiveSubscriptionStatus: activeSubStatus,
	}, nil
}

// GetOrganization retrieves an organization by ID.
func (s *Service) GetOrganization(ctx context.Context, orgID string) (domain.Organization, error) {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return domain.Organization{}, err
	}
	if org == nil {
		return domain.Organization{}, domain.ErrOrganizationNotFound
	}
	return *org, nil
}

// Exists reports whether an organization with the given ID exists.
func (s *Service) Exists(ctx context.Context, orgID string) bool {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	return err == nil && org != nil
}

// ListPlatformOrganizations lists organizations with their active subscription status for Super Admin.
func (s *Service) ListPlatformOrganizations(ctx context.Context, filter ListFilter) ([]PlatformOrganizationItem, error) {
	orgs, err := s.repo.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := make([]PlatformOrganizationItem, 0, len(orgs))
	for _, org := range orgs {
		item := PlatformOrganizationItem{Organization: org}
		if s.entitlements != nil {
			if ent, err := s.entitlements.ResolveEntitlements(ctx, org.ID); err == nil {
				st := ent.Status
				item.ActiveSubscriptionStatus = &st
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// GetOrganizationBranding returns the active organization configuration and branding tokens.
func (s *Service) GetOrganizationBranding(ctx context.Context, orgID string) (domain.Organization, error) {
	return s.GetOrganization(ctx, orgID)
}

// UpdateOrganizationBranding updates permitted branding & operational preference fields for a Shop Owner.
// Increments BrandingVersion on every successful update and enforces optimistic concurrency when requested.
func (s *Service) UpdateOrganizationBranding(ctx context.Context, orgID string, in UpdateBrandingInput) (domain.Organization, error) {
	org, err := s.repo.GetByID(ctx, strings.TrimSpace(orgID))
	if err != nil {
		return domain.Organization{}, err
	}
	if org == nil {
		return domain.Organization{}, domain.ErrOrganizationNotFound
	}

	if in.ExpectedConfigVersion != nil && *in.ExpectedConfigVersion != org.Branding.BrandingVersion {
		return domain.Organization{}, domain.ErrBrandingVersionConflict
	}

	updated := *org
	if in.BusinessName != nil {
		updated.BusinessName = strings.TrimSpace(*in.BusinessName)
	}
	if in.LogoURL != nil {
		updated.Branding.LogoURL = strings.TrimSpace(*in.LogoURL)
	}
	if in.LogoS3Key != nil {
		updated.Branding.LogoS3Key = strings.TrimSpace(*in.LogoS3Key)
	}
	if in.PrimaryColor != nil {
		updated.Branding.PrimaryColor = strings.TrimSpace(*in.PrimaryColor)
	}
	if in.SecondaryColor != nil {
		updated.Branding.SecondaryColor = strings.TrimSpace(*in.SecondaryColor)
	}
	if in.AccentColor != nil {
		updated.Branding.AccentColor = strings.TrimSpace(*in.AccentColor)
	}
	if in.Timezone != nil {
		updated.Timezone = strings.TrimSpace(*in.Timezone)
	}
	if in.Locale != nil {
		updated.Locale = strings.TrimSpace(*in.Locale)
	}
	if in.RefPrefix != nil {
		prefix := strings.ToUpper(strings.TrimSpace(*in.RefPrefix))
		if err := domain.ValidateRefPrefix(prefix); err != nil {
			return domain.Organization{}, err
		}
		updated.RefPrefix = prefix
	}

	updated.Branding.BrandingVersion = org.Branding.BrandingVersion + 1
	updated.UpdatedAt = s.now().UTC()

	if err := updated.Validate(); err != nil {
		return domain.Organization{}, err
	}

	if err := s.repo.Update(ctx, updated); err != nil {
		return domain.Organization{}, err
	}
	return updated, nil
}

// ListUserOrganizations returns the organizations a shop user belongs to along with their role.
func (s *Service) ListUserOrganizations(ctx context.Context, userID string, fallbackOrgID string, fallbackRole string) ([]UserOrganizationSummary, error) {
	if s.memberships != nil {
		mems, err := s.memberships.ListActiveMemberships(ctx, userID)
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(mems))
		roleByOrg := make(map[string]string, len(mems))
		for _, m := range mems {
			ids = append(ids, m.OrganizationID)
			roleByOrg[m.OrganizationID] = m.RoleKey
		}
		orgs, err := s.repo.ListByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		out := make([]UserOrganizationSummary, 0, len(orgs))
		for _, org := range orgs {
			out = append(out, UserOrganizationSummary{
				Organization: org,
				RoleKey:      roleByOrg[org.ID],
			})
		}
		return out, nil
	}

	if strings.TrimSpace(fallbackOrgID) == "" {
		return []UserOrganizationSummary{}, nil
	}
	org, err := s.repo.GetByID(ctx, fallbackOrgID)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return []UserOrganizationSummary{}, nil
	}
	return []UserOrganizationSummary{{
		Organization: *org,
		RoleKey:      fallbackRole,
	}}, nil
}

// GetOrganizationBootstrap returns the combined organization branding/locale config and resolved entitlements.
func (s *Service) GetOrganizationBootstrap(ctx context.Context, orgID string) (OrganizationBootstrap, error) {
	org, err := s.GetOrganization(ctx, orgID)
	if err != nil {
		return OrganizationBootstrap{}, err
	}

	var entPtr *subdomain.Entitlements
	if s.entitlements != nil {
		if ent, err := s.entitlements.ResolveEntitlements(ctx, org.ID); err == nil {
			entPtr = &ent
		}
	}

	return OrganizationBootstrap{
		Organization: org,
		Entitlements: entPtr,
	}, nil
}

func buildInitialSubscriptionInput(
	org domain.Organization,
	custom *subapp.CreateAgreementInput,
	actorUserID string,
	now time.Time,
) subapp.CreateAgreementInput {
	if custom != nil {
		cp := *custom
		cp.OrganizationID = org.ID
		if cp.CreatedBy == "" {
			cp.CreatedBy = actorUserID
		}
		if cp.CurrencyCode == "" {
			cp.CurrencyCode = org.CurrencyCode
		}
		return cp
	}

	return subapp.CreateAgreementInput{
		OrganizationID:             org.ID,
		PlanName:                   "Initial Trial Agreement",
		Status:                     subdomain.StatusTrial,
		BillingInterval:            subdomain.IntervalMonthly,
		RecurringPriceMinor:        0,
		SetupFeeMinor:              0,
		CurrencyCode:               org.CurrencyCode,
		MaxStaffUsers:              10,
		MaxBranches:                1,
		MaxStorageMB:               2048,
		MaxWhatsAppMessagesMonthly: 500,
		EnabledModules:             []string{"custom_branding", "exports", "mobile_app_access"},
		GracePeriodDays:            7,
		EffectiveFrom:              now,
		CurrentPeriodEnd:           now.Add(14 * 24 * time.Hour),
		CreatedBy:                  actorUserID,
	}
}

func deriveRefPrefix(slug string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(slug) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() == 3 {
				break
			}
		}
	}
	res := b.String()
	if len(res) < 2 {
		return "WO"
	}
	return res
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
