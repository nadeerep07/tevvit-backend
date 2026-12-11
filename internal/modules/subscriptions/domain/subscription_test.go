package domain

import (
	"errors"
	"testing"
	"time"
)

func TestSubscriptionAgreementValidation(t *testing.T) {
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	valid := SubscriptionAgreement{
		ID:                         "sub-1",
		OrganizationID:             "org-1",
		Version:                    1,
		PlanName:                   "Custom Launch UAE",
		Status:                     StatusActive,
		BillingInterval:            IntervalMonthly,
		RecurringPriceMinor:        49900,
		SetupFeeMinor:              10000,
		CurrencyCode:               "AED",
		MaxStaffUsers:              10,
		MaxBranches:                2,
		MaxStorageMB:               2048,
		MaxWhatsAppMessagesMonthly: 1000,
		GracePeriodDays:            7,
		EffectiveFrom:              baseTime,
		CurrentPeriodEnd:           baseTime.Add(30 * 24 * time.Hour),
	}

	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid agreement, got error: %v", err)
	}

	tests := []struct {
		name    string
		mutate  func(*SubscriptionAgreement)
		wantErr error
	}{
		{
			name:    "negative recurring price rejected",
			mutate:  func(a *SubscriptionAgreement) { a.RecurringPriceMinor = -1 },
			wantErr: ErrInvalidMoney,
		},
		{
			name:    "negative setup fee rejected",
			mutate:  func(a *SubscriptionAgreement) { a.SetupFeeMinor = -50 },
			wantErr: ErrInvalidMoney,
		},
		{
			name:    "invalid lowercase currency rejected",
			mutate:  func(a *SubscriptionAgreement) { a.CurrencyCode = "aed" },
			wantErr: ErrInvalidCurrency,
		},
		{
			name:    "invalid 2-letter currency rejected",
			mutate:  func(a *SubscriptionAgreement) { a.CurrencyCode = "AE" },
			wantErr: ErrInvalidCurrency,
		},
		{
			name:    "invalid status rejected",
			mutate:  func(a *SubscriptionAgreement) { a.Status = "UNKNOWN" },
			wantErr: ErrInvalidAgreement,
		},
		{
			name:    "invalid billing interval rejected",
			mutate:  func(a *SubscriptionAgreement) { a.BillingInterval = "WEEKLY" },
			wantErr: ErrInvalidAgreement,
		},
		{
			name:    "end before start rejected",
			mutate:  func(a *SubscriptionAgreement) { a.CurrentPeriodEnd = a.EffectiveFrom.Add(-time.Hour) },
			wantErr: ErrInvalidAgreement,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ag := valid
			tc.mutate(&ag)
			err := ag.Validate()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestEntitlementsReadOnlyEnforcementOnExpiredAndSuspended(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name              string
		status            SubscriptionStatus
		periodEnd         time.Time
		graceDays         int
		wantEffective     SubscriptionStatus
		wantCanRead       bool
		wantCanWrite      bool
		wantReadOnly      bool
		wantModuleEnabled bool
	}{
		{
			name:              "ACTIVE within period allows reads and writes",
			status:            StatusActive,
			periodEnd:         now.Add(10 * 24 * time.Hour),
			graceDays:         7,
			wantEffective:     StatusActive,
			wantCanRead:       true,
			wantCanWrite:      true,
			wantReadOnly:      false,
			wantModuleEnabled: true,
		},
		{
			name:              "TRIAL within period allows reads and writes",
			status:            StatusTrial,
			periodEnd:         now.Add(5 * 24 * time.Hour),
			graceDays:         0,
			wantEffective:     StatusTrial,
			wantCanRead:       true,
			wantCanWrite:      true,
			wantReadOnly:      false,
			wantModuleEnabled: true,
		},
		{
			name:              "ACTIVE past period end within grace window transitions to GRACE_PERIOD",
			status:            StatusActive,
			periodEnd:         now.Add(-2 * 24 * time.Hour),
			graceDays:         7,
			wantEffective:     StatusGracePeriod,
			wantCanRead:       true,
			wantCanWrite:      true,
			wantReadOnly:      false,
			wantModuleEnabled: true,
		},
		{
			name:              "ACTIVE past period end and grace window becomes EXPIRED read-only (OD-03)",
			status:            StatusActive,
			periodEnd:         now.Add(-10 * 24 * time.Hour),
			graceDays:         7,
			wantEffective:     StatusExpired,
			wantCanRead:       true,
			wantCanWrite:      false,
			wantReadOnly:      true,
			wantModuleEnabled: true,
		},
		{
			name:              "EXPIRED status enforces read-only mode (OD-03)",
			status:            StatusExpired,
			periodEnd:         now.Add(10 * 24 * time.Hour),
			graceDays:         0,
			wantEffective:     StatusExpired,
			wantCanRead:       true,
			wantCanWrite:      false,
			wantReadOnly:      true,
			wantModuleEnabled: true,
		},
		{
			name:              "SUSPENDED blocks both reads and writes and disables modules",
			status:            StatusSuspended,
			periodEnd:         now.Add(10 * 24 * time.Hour),
			graceDays:         0,
			wantEffective:     StatusSuspended,
			wantCanRead:       false,
			wantCanWrite:      false,
			wantReadOnly:      true,
			wantModuleEnabled: false,
		},
		{
			name:              "CANCELLED blocks both reads and writes",
			status:            StatusCancelled,
			periodEnd:         now.Add(10 * 24 * time.Hour),
			graceDays:         0,
			wantEffective:     StatusCancelled,
			wantCanRead:       false,
			wantCanWrite:      false,
			wantReadOnly:      true,
			wantModuleEnabled: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ag := SubscriptionAgreement{
				ID:               "sub-test",
				OrganizationID:   "org-test",
				Version:          1,
				PlanName:         "Custom",
				Status:           tc.status,
				BillingInterval:  IntervalMonthly,
				CurrencyCode:     "AED",
				EnabledModules:   []string{"whatsapp_automation", "custom_branding"},
				GracePeriodDays:  tc.graceDays,
				EffectiveFrom:    now.Add(-30 * 24 * time.Hour),
				CurrentPeriodEnd: tc.periodEnd,
			}

			ent := ResolveEntitlementsFromAgreement(ag, now)
			if ent.Status != tc.wantEffective {
				t.Errorf("Status = %s, want %s", ent.Status, tc.wantEffective)
			}
			if ent.CanReadOperations() != tc.wantCanRead {
				t.Errorf("CanReadOperations() = %v, want %v", ent.CanReadOperations(), tc.wantCanRead)
			}
			if ent.CanWriteOperations() != tc.wantCanWrite {
				t.Errorf("CanWriteOperations() = %v, want %v", ent.CanWriteOperations(), tc.wantCanWrite)
			}
			if ent.ReadOnlyMode != tc.wantReadOnly {
				t.Errorf("ReadOnlyMode = %v, want %v", ent.ReadOnlyMode, tc.wantReadOnly)
			}
			if ent.IsModuleEnabled("whatsapp_automation") != tc.wantModuleEnabled {
				t.Errorf("IsModuleEnabled(whatsapp_automation) = %v, want %v", ent.IsModuleEnabled("whatsapp_automation"), tc.wantModuleEnabled)
			}
			if ent.IsModuleEnabled("nonexistent_module") {
				t.Errorf("IsModuleEnabled(nonexistent_module) = true, want false")
			}
		})
	}
}
