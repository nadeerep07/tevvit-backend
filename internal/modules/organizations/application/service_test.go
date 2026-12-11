package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

type stubProvisioner struct {
	called   int
	failWith error
	lastReq  ProvisionInput
}

func (s *stubProvisioner) Provision(_ context.Context, req ProvisionInput) (ProvisionOutput, error) {
	s.called++
	s.lastReq = req
	if s.failWith != nil {
		return ProvisionOutput{}, s.failWith
	}
	return ProvisionOutput{
		RunID:          "run-1",
		SchemaName:     req.SchemaName,
		AppliedVersion: 2,
		Status:         "READY",
	}, nil
}

type stubOwnerProvisioner struct {
	userID string
	called int
}

func (s *stubOwnerProvisioner) EnsureOwnerMembership(_ context.Context, _, _, _, _ string) (string, error) {
	s.called++
	return s.userID, nil
}

func TestOnboardingLifecycleBrandingUpdateAndBootstrap(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

	orgRepo := NewInMemoryOrganizationRepository()
	subSvc := subapp.NewService(subapp.NewInMemorySubscriptionRepository()).WithClock(func() time.Time { return now })
	prov := &stubProvisioner{}
	ownerProv := &stubOwnerProvisioner{userID: "owner-user-1"}

	svc := NewService(
		orgRepo,
		WithProvisioner(prov),
		WithSubscriptionService(subSvc),
		WithOwnerProvisioner(ownerProv),
		WithClock(func() time.Time { return now }),
	)

	// 1. Onboard organization with custom negotiated subscription
	onboarded, err := svc.OnboardOrganization(ctx, OnboardInput{
		BusinessName:   "Al Madina Electronics",
		Slug:           "al-madina-electronics",
		CountryCode:    "AE",
		CurrencyCode:   "AED",
		Timezone:       "Asia/Dubai",
		Locale:         "en-AE",
		RefPrefix:      "AME",
		OwnerEmail:     "owner@almadina.ae",
		OwnerFullName:  "Ahmed Al Mansoori",
		PrimaryColor:   "#0F766E",
		SecondaryColor: "#14B8A6",
		ActorUserID:    "super-admin-1",
		InitialSubscription: &subapp.CreateAgreementInput{
			PlanName:                   "Custom UAE Launch",
			Status:                     subdomain.StatusActive,
			BillingInterval:            subdomain.IntervalMonthly,
			RecurringPriceMinor:        39900,
			SetupFeeMinor:              10000,
			CurrencyCode:               "AED",
			MaxStaffUsers:              15,
			MaxBranches:                2,
			MaxStorageMB:               4096,
			MaxWhatsAppMessagesMonthly: 1500,
			EnabledModules:             []string{"custom_branding", "whatsapp_automation"},
			GracePeriodDays:            7,
			EffectiveFrom:              now,
			CurrentPeriodEnd:           now.Add(30 * 24 * time.Hour),
		},
	})
	if err != nil {
		t.Fatalf("OnboardOrganization() error = %v", err)
	}
	if prov.called != 1 {
		t.Fatalf("expected provisioner called once, got %d", prov.called)
	}
	if ownerProv.called != 1 || onboarded.Organization.OwnerUserID != "owner-user-1" {
		t.Fatalf("expected owner membership provisioned, got %+v", onboarded.Organization)
	}
	if !strings.HasPrefix(onboarded.Organization.SchemaName, "tenant_") {
		t.Fatalf("expected immutable tenant_<hex> schema name, got %q", onboarded.Organization.SchemaName)
	}
	if onboarded.Organization.Status != domain.OrgStatusActive || onboarded.Organization.ProvisioningStatus != domain.ProvisioningReady {
		t.Fatalf("expected ACTIVE/READY org, got %s/%s", onboarded.Organization.Status, onboarded.Organization.ProvisioningStatus)
	}
	if onboarded.Organization.SchemaVersion != 2 {
		t.Fatalf("expected schema_version=2, got %d", onboarded.Organization.SchemaVersion)
	}
	if onboarded.ActiveSubscriptionStatus == nil || *onboarded.ActiveSubscriptionStatus != subdomain.StatusActive {
		t.Fatalf("expected ACTIVE subscription status, got %v", onboarded.ActiveSubscriptionStatus)
	}

	// 2. Duplicate slug must fail with ErrOrganizationSlugTaken
	_, err = svc.OnboardOrganization(ctx, OnboardInput{
		BusinessName:  "Duplicate Shop",
		Slug:          "al-madina-electronics",
		CountryCode:   "AE",
		CurrencyCode:  "AED",
		Timezone:      "Asia/Dubai",
		OwnerEmail:    "other@shop.ae",
		OwnerFullName: "Other Owner",
	})
	if !errors.Is(err, domain.ErrOrganizationSlugTaken) {
		t.Fatalf("expected ErrOrganizationSlugTaken, got %v", err)
	}

	// 3. Branding update increments BrandingVersion and validates optimistic concurrency
	newPrimary := "#1D4ED8"
	expectedV1 := 1
	updated, err := svc.UpdateOrganizationBranding(ctx, onboarded.Organization.ID, UpdateBrandingInput{
		PrimaryColor:          &newPrimary,
		ExpectedConfigVersion: &expectedV1,
	})
	if err != nil {
		t.Fatalf("UpdateOrganizationBranding() error = %v", err)
	}
	if updated.Branding.BrandingVersion != 2 || updated.Branding.PrimaryColor != "#1D4ED8" {
		t.Fatalf("unexpected updated branding: %+v", updated.Branding)
	}

	// Stale version conflict
	_, err = svc.UpdateOrganizationBranding(ctx, onboarded.Organization.ID, UpdateBrandingInput{
		PrimaryColor:          &newPrimary,
		ExpectedConfigVersion: &expectedV1,
	})
	if !errors.Is(err, domain.ErrBrandingVersionConflict) {
		t.Fatalf("expected ErrBrandingVersionConflict, got %v", err)
	}

	// 4. Bootstrap combines branding + entitlements
	boot, err := svc.GetOrganizationBootstrap(ctx, onboarded.Organization.ID)
	if err != nil {
		t.Fatalf("GetOrganizationBootstrap() error = %v", err)
	}
	if boot.Entitlements == nil || !boot.Entitlements.CanWriteOperations() || !boot.Entitlements.IsModuleEnabled("whatsapp_automation") {
		t.Fatalf("unexpected bootstrap entitlements: %+v", boot.Entitlements)
	}

	// 5. Failed provisioning marks org FAILED and does not leave READY state
	failProv := &stubProvisioner{failWith: errors.New("postgres ddl failed")}
	failSvc := NewService(orgRepo, WithProvisioner(failProv), WithSubscriptionService(subSvc))
	_, err = failSvc.OnboardOrganization(ctx, OnboardInput{
		BusinessName:  "Failing Shop",
		Slug:          "failing-shop",
		CountryCode:   "AE",
		CurrencyCode:  "AED",
		Timezone:      "Asia/Dubai",
		OwnerEmail:    "owner@failing.ae",
		OwnerFullName: "Fail Owner",
	})
	if !errors.Is(err, domain.ErrProvisioningFailed) {
		t.Fatalf("expected ErrProvisioningFailed, got %v", err)
	}
	failedOrg, _ := orgRepo.GetBySlug(ctx, "failing-shop")
	if failedOrg == nil || failedOrg.ProvisioningStatus != domain.ProvisioningFailed {
		t.Fatalf("expected persisted FAILED provisioning_status, got %+v", failedOrg)
	}
}
