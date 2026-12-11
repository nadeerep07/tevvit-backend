package httpserver

import (
	"context"
	"errors"
	"time"

	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	payapp "github.com/tevvit/tevvit-backend/internal/modules/payments/application"
	paydomain "github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
	trackapp "github.com/tevvit/tevvit-backend/internal/modules/tracking/application"
	trackdomain "github.com/tevvit/tevvit-backend/internal/modules/tracking/domain"
	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

type paymentEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a paymentEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
	if a.sub == nil {
		return nil
	}
	ent, err := a.sub.ResolveEntitlements(ctx, organizationID)
	if err != nil {
		if errors.Is(err, subdomain.ErrAgreementNotFound) {
			return nil
		}
		return err
	}
	if !ent.CanWriteOperations() {
		return paydomain.ErrSubscriptionReadOnly
	}
	return nil
}

type workOrderPaymentPortAdapter struct {
	wo *woapp.Service
}

func (a workOrderPaymentPortAdapter) GetWorkOrderPaymentTarget(ctx context.Context, organizationID, workOrderID string) (*payapp.WorkOrderPaymentTarget, error) {
	if a.wo == nil {
		return nil, nil
	}
	order, err := a.wo.GetWorkOrder(ctx, organizationID, workOrderID)
	if err != nil {
		if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
			return nil, paydomain.ErrWorkOrderNotFound
		}
		return nil, err
	}
	return &payapp.WorkOrderPaymentTarget{
		WorkOrderID:       order.ID,
		CurrencyCode:      order.CurrencyCode,
		AgreedAmountMinor: order.AgreedAmountMinor,
	}, nil
}

func (a workOrderPaymentPortAdapter) UpdateWorkOrderPaymentTotals(ctx context.Context, organizationID, workOrderID string, totalPaidMinor int64, paymentStatus paydomain.PaymentStatus) error {
	if a.wo == nil {
		return nil
	}
	err := a.wo.UpdatePaymentTotals(ctx, organizationID, workOrderID, totalPaidMinor, wodomain.PaymentStatus(paymentStatus))
	if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
		return paydomain.ErrWorkOrderNotFound
	}
	return err
}

type paymentSummaryReaderAdapter struct {
	payments *payapp.Service
}

func (a paymentSummaryReaderAdapter) ListPaymentsByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]woapp.PaymentSummary, error) {
	if a.payments == nil {
		return []woapp.PaymentSummary{}, nil
	}
	list, err := a.payments.ListPaymentsByWorkOrder(ctx, organizationID, workOrderID)
	if err != nil {
		return nil, err
	}
	out := make([]woapp.PaymentSummary, 0, len(list))
	for _, p := range list {
		out = append(out, woapp.PaymentSummary{
			ID:             p.ID,
			WorkOrderID:    p.WorkOrderID,
			AmountMinor:    p.AmountMinor,
			CurrencyCode:   p.CurrencyCode,
			Method:         string(p.Method),
			Reference:      p.Reference,
			Notes:          p.Notes,
			RecordedBy:     p.RecordedBy,
			RecordedByName: p.RecordedByName,
			RecordedAt:     p.RecordedAt,
		})
	}
	return out, nil
}

type trackingWorkOrderAdapter struct {
	wo *woapp.Service
}

func (a trackingWorkOrderAdapter) GetTrackingSnapshot(ctx context.Context, organizationID, workOrderID string) (*trackapp.WorkOrderSnapshot, error) {
	if a.wo == nil {
		return nil, nil
	}
	detail, err := a.wo.GetWorkOrderDetail(ctx, organizationID, workOrderID)
	if err != nil {
		if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
			return nil, trackdomain.ErrWorkOrderNotFound
		}
		return nil, err
	}

	wo := detail.WorkOrder
	milestones := make([]trackdomain.PublicMilestone, 0, len(wo.History))
	for _, h := range wo.History {
		milestones = append(milestones, trackdomain.PublicMilestone{
			Status:     string(h.ToStatus),
			Label:      trackdomain.CustomerSafeStatusLabel(string(h.ToStatus)),
			OccurredAt: h.CreatedAt,
		})
	}

	var activeQ *trackapp.QuotationSnapshot
	now := time.Now().UTC()
	for i := len(detail.Quotations) - 1; i >= 0; i-- {
		q := detail.Quotations[i]
		if q.Status == wodomain.QuotationStatusSent || q.Status == wodomain.QuotationStatusApproved {
			activeQ = &trackapp.QuotationSnapshot{
				ID:           q.ID,
				WorkOrderID:  q.WorkOrderID,
				Version:      q.Version,
				Status:       string(q.Status),
				TotalMinor:   q.TotalMinor,
				CurrencyCode: q.CurrencyCode,
				Diagnosis:    q.Diagnosis,
				ExpiresAt:    q.ExpiresAt,
				CanDecide:    q.CanDecide(now),
			}
			break
		}
	}

	var customerPhone string
	if detail.Customer != nil {
		customerPhone = detail.Customer.Phone
	}

	return &trackapp.WorkOrderSnapshot{
		WorkOrderID:       wo.ID,
		OrganizationID:    wo.OrganizationID,
		ReferenceID:       wo.ReferenceID,
		ItemName:          wo.ItemName,
		Brand:             wo.Brand,
		Model:             wo.Model,
		Status:            string(wo.Status),
		PaymentStatus:     string(wo.PaymentStatus),
		AgreedAmountMinor: wo.AgreedAmountMinor,
		PaidAmountMinor:   wo.PaidAmountMinor,
		BalanceDueMinor:   wo.BalanceDueMinor(),
		CurrencyCode:      wo.CurrencyCode,
		CustomerPhone:     customerPhone,
		CreatedAt:         wo.CreatedAt,
		UpdatedAt:         wo.UpdatedAt,
		Timeline:          milestones,
		ActiveQuotation:   activeQ,
	}, nil
}

func (a trackingWorkOrderAdapter) DecideFromCustomerPortal(
	ctx context.Context,
	organizationID, workOrderID, quotationID string,
	expectedVersion int,
	decision, reason, idempotencyKey string,
) (trackapp.QuotationDecisionResult, error) {
	if a.wo == nil {
		return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
	}
	// Verify the quotation belongs to the exact work order bound to the tracking token.
	q, err := a.wo.GetQuotationByID(ctx, organizationID, quotationID)
	if err != nil {
		return trackapp.QuotationDecisionResult{}, err
	}
	if q == nil || q.WorkOrderID != workOrderID {
		return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
	}

	rec, err := a.wo.RecordQuotationResponse(ctx, organizationID, quotationID, woapp.RecordQuotationResponseInput{
		Decision:        decision,
		Source:          wodomain.DecisionSourceCustomerPortal,
		ExpectedVersion: expectedVersion,
		Reason:          reason,
		ActorType:       wodomain.ActorTypeCustomerPortal,
		IdempotencyKey:  idempotencyKey,
	})
	if err != nil {
		if errors.Is(err, wodomain.ErrQuotationNotDecidable) || errors.Is(err, wodomain.ErrInvalidTransition) || errors.Is(err, wodomain.ErrVersionConflict) {
			return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
		}
		if errors.Is(err, wodomain.ErrQuotationNotFound) || errors.Is(err, wodomain.ErrWorkOrderNotFound) {
			return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
		}
		if errors.Is(err, wodomain.ErrInvalidQuotation) {
			return trackapp.QuotationDecisionResult{}, trackdomain.ErrInvalidDecision
		}
		return trackapp.QuotationDecisionResult{}, err
	}
	return trackapp.QuotationDecisionResult{
		RecordID:    rec.ID,
		QuotationID: rec.QuotationID,
		WorkOrderID: rec.WorkOrderID,
		Decision:    string(rec.Decision),
		Source:      string(rec.Source),
		RespondedAt: rec.RespondedAt,
	}, nil
}

type trackingOrgBrandingAdapter struct {
	org *orgapp.Service
}

func (a trackingOrgBrandingAdapter) GetPublicBranding(ctx context.Context, organizationID string) (trackdomain.PublicOrgBranding, error) {
	if a.org == nil {
		return trackdomain.PublicOrgBranding{}, nil
	}
	org, err := a.org.GetOrganization(ctx, organizationID)
	if err != nil {
		return trackdomain.PublicOrgBranding{}, err
	}
	return trackdomain.PublicOrgBranding{
		BusinessName:   org.BusinessName,
		PrimaryColor:   org.Branding.PrimaryColor,
		SecondaryColor: org.Branding.SecondaryColor,
		AccentColor:    org.Branding.AccentColor,
		LogoURL:        org.Branding.LogoURL,
	}, nil
}
