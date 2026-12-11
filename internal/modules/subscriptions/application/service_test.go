package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

func TestServiceVersionedAgreementCreationAndEntitlements(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	svc := NewService(NewInMemorySubscriptionRepository()).WithClock(func() time.Time { return now })

	ag1, err := svc.CreateAgreement(ctx, CreateAgreementInput{
		OrganizationID:             "org-1",
		PlanName:                   "Custom Launch UAE",
		Status:                     domain.StatusTrial,
		BillingInterval:            domain.IntervalMonthly,
		RecurringPriceMinor:        49900,
		SetupFeeMinor:              15000,
		CurrencyCode:               "aed",
		MaxStaffUsers:              5,
		MaxBranches:                1,
		MaxStorageMB:               1024,
		MaxWhatsAppMessagesMonthly: 500,
		EnabledModules:             []string{"custom_branding", "exports"},
		GracePeriodDays:            7,
		EffectiveFrom:              now,
		CurrentPeriodEnd:           now.Add(14 * 24 * time.Hour),
		InternalNotes:              "14-day pilot negotiated by founder",
		CreatedBy:                  "admin-1",
	})
	if err != nil {
		t.Fatalf("CreateAgreement v1 error = %v", err)
	}
	if ag1.Version != 1 {
		t.Fatalf("ag1.Version = %d, want 1", ag1.Version)
	}
	if ag1.CurrencyCode != "AED" {
		t.Fatalf("ag1.CurrencyCode = %q, want AED", ag1.CurrencyCode)
	}

	// Second amendment must increment version to 2 without overwriting v1 history.
	ag2, err := svc.CreateAgreement(ctx, CreateAgreementInput{
		OrganizationID:             "org-1",
		PlanName:                   "Custom Growth UAE",
		Status:                     domain.StatusActive,
		BillingInterval:            domain.IntervalAnnual,
		RecurringPriceMinor:        499000,
		SetupFeeMinor:              0,
		CurrencyCode:               "AED",
		MaxStaffUsers:              25,
		MaxBranches:                3,
		MaxStorageMB:               10240,
		MaxWhatsAppMessagesMonthly: 5000,
		EnabledModules:             []string{"custom_branding", "exports", "whatsapp_automation"},
		GracePeriodDays:            14,
		EffectiveFrom:              now,
		CurrentPeriodEnd:           now.Add(365 * 24 * time.Hour),
		CreatedBy:                  "admin-1",
	})
	if err != nil {
		t.Fatalf("CreateAgreement v2 error = %v", err)
	}
	if ag2.Version != 2 {
		t.Fatalf("ag2.Version = %d, want 2", ag2.Version)
	}

	list, err := svc.ListAgreements(ctx, "org-1")
	if err != nil {
		t.Fatalf("ListAgreements() error = %v", err)
	}
	if len(list) != 2 || list[0].Version != 2 || list[1].Version != 1 {
		t.Fatalf("unexpected agreement history: %+v", list)
	}

	ent, err := svc.ResolveEntitlements(ctx, "org-1")
	if err != nil {
		t.Fatalf("ResolveEntitlements() error = %v", err)
	}
	if ent.AgreementVersion != 2 || !ent.CanWriteOperations() || !ent.IsModuleEnabled("whatsapp_automation") {
		t.Fatalf("unexpected entitlements: %+v", ent)
	}

	// Reject negative money
	_, err = svc.CreateAgreement(ctx, CreateAgreementInput{
		OrganizationID:      "org-1",
		PlanName:            "Invalid",
		BillingInterval:     domain.IntervalMonthly,
		RecurringPriceMinor: -100,
		CurrencyCode:        "AED",
		EffectiveFrom:       now,
		CurrentPeriodEnd:    now.Add(30 * 24 * time.Hour),
	})
	if !errors.Is(err, domain.ErrInvalidMoney) {
		t.Fatalf("expected ErrInvalidMoney, got %v", err)
	}
}
