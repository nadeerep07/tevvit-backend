package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// PaymentSummary is a cross-module read projection for enriching WorkOrderDetail with recorded payments.
type PaymentSummary struct {
	ID             string
	WorkOrderID    string
	AmountMinor    int64
	CurrencyCode   string
	Method         string
	Reference      string
	Notes          string
	RecordedBy     string
	RecordedByName string
	RecordedAt     time.Time
}

// PaymentReader reads recorded payments for a work order without coupling workorders to payments' repository.
type PaymentReader interface {
	ListPaymentsByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]PaymentSummary, error)
}

// CreateInspectionInput contains technician inspection findings and optional assignment/estimates.
type CreateInspectionInput struct {
	PhysicalCondition     string
	Findings              string
	DiagnosticNotes       string
	RepairFeasible        bool
	Reason                string
	EstimatedAmountMinor  int64
	CurrencyCode          string
	AssignedTechnicianID  string
	EstimatedCompletionAt *time.Time
	AttachmentAssetIDs    []string
	ActorUserID           string
	ActorName             string
	IdempotencyKey        string
}

// QuotationLineItemInput captures a single line item when issuing a quotation.
type QuotationLineItemInput struct {
	Description    string
	Quantity       int
	UnitPriceMinor int64
	CurrencyCode   string
}

// Limits far above any real repair price; they keep sums from overflowing.
const (
	maxPriceMinor   int64 = 1_000_000_000_000
	maxLineQuantity       = 100_000
)

var errPriceTooLarge = fmt.Errorf("%w: the amount is too large", domain.ErrInvalidQuotation)

// CreateQuotationInput contains fields for issuing a new or revised quotation version.
type CreateQuotationInput struct {
	ServiceChargeMinor int64
	PartsChargeMinor   int64
	DiscountMinor      int64
	TaxMinor           int64
	CurrencyCode       string
	LineItems          []QuotationLineItemInput
	Diagnosis          string
	Notes              string
	ExpiresAt          *time.Time
	PreAgreed          bool
	ActorUserID        string
	ActorName          string
	IdempotencyKey     string
	// ExpectedVersion, when set, refuses the price if the order changed since staff looked at it.
	ExpectedVersion int
	// SkipCustomerMessage saves the price without a WhatsApp message; staff tell the customer.
	SkipCustomerMessage bool
}

// RecordQuotationResponseInput captures an approve or reject decision for a specific quotation.
type RecordQuotationResponseInput struct {
	Decision        string
	Source          domain.DecisionSource
	ExpectedVersion int
	Reason          string
	Notes           string
	ActorUserID     string
	ActorName       string
	ActorType       domain.ActorType
	IdempotencyKey  string
}

// RecordHandoverInput captures physical item handover details.
type RecordHandoverInput struct {
	HandoverType         domain.HandoverType
	RecipientName        string
	RecipientPhone       string
	IDVerificationNote   string
	CustomerAcknowledged bool
	Notes                string
	ActorUserID          string
	ActorName            string
	IdempotencyKey       string
}

// CreateInspection persists an inspection, optionally assigns a technician, and advances the work order state machine.
func (s *Service) CreateInspection(ctx context.Context, organizationID, workOrderID string, in CreateInspectionInput) (domain.Inspection, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.Inspection{}, domain.ErrWorkOrderNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.Inspection{}, err
	}

	var ins domain.Inspection
	err := s.InOrderTx(ctx, orgID, woID, func(ctx context.Context) error {
		var err error
		ins, err = s.createInspection(ctx, orgID, woID, in)
		return err
	})
	if err != nil {
		return domain.Inspection{}, err
	}
	return ins, nil
}

func (s *Service) createInspection(ctx context.Context, orgID, woID string, in CreateInspectionInput) (domain.Inspection, error) {
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.inspections.GetIdempotency(ctx, orgID, woID, idemKey)
		if err != nil {
			return domain.Inspection{}, err
		}
		if existing != nil {
			return *existing, nil
		}
	}

	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return domain.Inspection{}, err
	}
	if wo == nil {
		return domain.Inspection{}, domain.ErrWorkOrderNotFound
	}

	if wo.Status == domain.StatusDelivered || wo.Status == domain.StatusClosed || wo.Status == domain.StatusCancelled {
		return domain.Inspection{}, fmt.Errorf("%w: cannot record inspection in terminal status %q", domain.ErrInvalidTransition, wo.Status)
	}

	currency := strings.ToUpper(strings.TrimSpace(in.CurrencyCode))
	if currency == "" {
		currency = wo.CurrencyCode
	}

	insID, err := newUUIDv4()
	if err != nil {
		return domain.Inspection{}, err
	}
	now := s.now().UTC()
	ins := domain.Inspection{
		ID:                    insID,
		WorkOrderID:           woID,
		OrganizationID:        orgID,
		PhysicalCondition:     strings.TrimSpace(in.PhysicalCondition),
		Findings:              strings.TrimSpace(in.Findings),
		DiagnosticNotes:       strings.TrimSpace(in.DiagnosticNotes),
		RepairFeasible:        in.RepairFeasible,
		Reason:                strings.TrimSpace(in.Reason),
		EstimatedAmountMinor:  in.EstimatedAmountMinor,
		CurrencyCode:          currency,
		AssignedTechnicianID:  strings.TrimSpace(in.AssignedTechnicianID),
		EstimatedCompletionAt: in.EstimatedCompletionAt,
		AttachmentAssetIDs:    in.AttachmentAssetIDs,
		RecordedBy:            strings.TrimSpace(in.ActorUserID),
		RecordedByName:        strings.TrimSpace(in.ActorName),
		CreatedAt:             now,
	}
	if err := ins.Validate(); err != nil {
		return domain.Inspection{}, err
	}

	updated := *wo
	expectedVer := wo.Version
	changed := false

	if ins.AssignedTechnicianID != "" && updated.AssignedTechnicianID != ins.AssignedTechnicianID {
		updated.AssignedTechnicianID = ins.AssignedTechnicianID
		changed = true
	}

	if !ins.RepairFeasible {
		if updated.Status == domain.StatusReceived && domain.CanTransition(updated.Status, domain.StatusUnderInspection) {
			histID, err := newUUIDv4()
			if err != nil {
				return domain.Inspection{}, err
			}
			prev := updated.Status
			updated.Status = domain.StatusUnderInspection
			updated.History = append(updated.History, domain.TransitionRecord{
				ID:          histID,
				FromStatus:  &prev,
				ToStatus:    domain.StatusUnderInspection,
				Action:      domain.ActionStartInspection,
				ActorUserID: ins.RecordedBy,
				ActorName:   ins.RecordedByName,
				ActorType:   domain.ActorTypeStaff,
				Notes:       ins.Findings,
				CreatedAt:   now,
			})
			changed = true
		}
		if domain.CanTransition(updated.Status, domain.StatusServiceNotPossible) {
			histID, err := newUUIDv4()
			if err != nil {
				return domain.Inspection{}, err
			}
			prev := updated.Status
			updated.Status = domain.StatusServiceNotPossible
			reason := ins.Reason
			if reason == "" {
				reason = ins.Findings
			}
			updated.History = append(updated.History, domain.TransitionRecord{
				ID:          histID,
				FromStatus:  &prev,
				ToStatus:    domain.StatusServiceNotPossible,
				Action:      domain.ActionMarkNotPossible,
				ActorUserID: ins.RecordedBy,
				ActorName:   ins.RecordedByName,
				ActorType:   domain.ActorTypeStaff,
				Reason:      reason,
				Notes:       ins.DiagnosticNotes,
				CreatedAt:   now,
			})
			changed = true
		} else {
			return domain.Inspection{}, fmt.Errorf("%w: cannot mark service not possible from status %q", domain.ErrInvalidTransition, updated.Status)
		}
	} else if updated.Status == domain.StatusReceived && domain.CanTransition(updated.Status, domain.StatusUnderInspection) {
		histID, err := newUUIDv4()
		if err != nil {
			return domain.Inspection{}, err
		}
		prev := updated.Status
		updated.Status = domain.StatusUnderInspection
		updated.History = append(updated.History, domain.TransitionRecord{
			ID:          histID,
			FromStatus:  &prev,
			ToStatus:    domain.StatusUnderInspection,
			Action:      domain.ActionStartInspection,
			ActorUserID: ins.RecordedBy,
			ActorName:   ins.RecordedByName,
			ActorType:   domain.ActorTypeStaff,
			Notes:       ins.Findings,
			CreatedAt:   now,
		})
		changed = true
	}

	if err := s.inspections.Create(ctx, orgID, ins); err != nil {
		return domain.Inspection{}, err
	}
	if changed {
		updated.Version = expectedVer + 1
		updated.UpdatedAt = now
		if err := s.workOrders.UpdateWithVersion(ctx, orgID, updated, expectedVer); err != nil {
			return domain.Inspection{}, err
		}
	}
	if idemKey != "" {
		if err := s.inspections.SaveIdempotency(ctx, orgID, woID, idemKey, ins); err != nil {
			return domain.Inspection{}, err
		}
	}
	return ins, nil
}

// CreateQuotation creates a new versioned quotation, auto-superseding any prior open quotation versions,
// and transitions the work order into AWAITING_CUSTOMER_APPROVAL (or APPROVED_WAITING_FOR_SERVICE if pre_agreed).
func (s *Service) CreateQuotation(ctx context.Context, organizationID, workOrderID string, in CreateQuotationInput) (domain.Quotation, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.Quotation{}, domain.ErrWorkOrderNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.Quotation{}, err
	}

	var q domain.Quotation
	var ready *WorkOrderEvent
	err := s.InOrderTx(ctx, orgID, woID, func(ctx context.Context) error {
		var err error
		q, ready, err = s.createQuotation(ctx, orgID, woID, in)
		return err
	})
	if err != nil {
		return domain.Quotation{}, err
	}
	if ready != nil && !in.SkipCustomerMessage {
		s.emit(ctx, orgID, *ready)
	}
	return q, nil
}

func (s *Service) createQuotation(ctx context.Context, orgID, woID string, in CreateQuotationInput) (domain.Quotation, *WorkOrderEvent, error) {
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.quotations.GetCreateIdempotency(ctx, orgID, woID, idemKey)
		if err != nil {
			return domain.Quotation{}, nil, err
		}
		if existing != nil {
			return *existing, nil, nil
		}
	}

	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return domain.Quotation{}, nil, err
	}
	if wo == nil {
		return domain.Quotation{}, nil, domain.ErrWorkOrderNotFound
	}
	if in.ExpectedVersion > 0 && wo.Version != in.ExpectedVersion {
		return domain.Quotation{}, nil, domain.ErrVersionConflict
	}

	currency := strings.ToUpper(strings.TrimSpace(in.CurrencyCode))
	if currency == "" {
		currency = wo.CurrencyCode
	}
	if currency != wo.CurrencyCode {
		return domain.Quotation{}, nil, fmt.Errorf("%w: quotation currency %q must match work order currency %q", domain.ErrInvalidQuotation, currency, wo.CurrencyCode)
	}

	var lineItems []domain.QuotationLineItem
	var subtotalMinor int64
	if len(in.LineItems) > 0 {
		lineItems = make([]domain.QuotationLineItem, 0, len(in.LineItems))
		for _, li := range in.LineItems {
			if li.Quantity < 1 || li.UnitPriceMinor < 0 || strings.TrimSpace(li.Description) == "" {
				return domain.Quotation{}, nil, fmt.Errorf("%w: invalid line item", domain.ErrInvalidQuotation)
			}
			liCur := strings.ToUpper(strings.TrimSpace(li.CurrencyCode))
			if liCur == "" {
				liCur = currency
			}
			if liCur != currency {
				return domain.Quotation{}, nil, fmt.Errorf("%w: line item currency %q must match %q", domain.ErrInvalidQuotation, liCur, currency)
			}
			liID, err := newUUIDv4()
			if err != nil {
				return domain.Quotation{}, nil, err
			}
			if li.Quantity > maxLineQuantity || li.UnitPriceMinor > maxPriceMinor {
				return domain.Quotation{}, nil, errPriceTooLarge
			}
			lineTotal := int64(li.Quantity) * li.UnitPriceMinor
			subtotalMinor += lineTotal
			if subtotalMinor > maxPriceMinor {
				return domain.Quotation{}, nil, errPriceTooLarge
			}
			lineItems = append(lineItems, domain.QuotationLineItem{
				ID:             liID,
				Description:    strings.TrimSpace(li.Description),
				Quantity:       li.Quantity,
				UnitPriceMinor: li.UnitPriceMinor,
				LineTotalMinor: lineTotal,
				CurrencyCode:   currency,
			})
		}
	} else {
		if in.ServiceChargeMinor < 0 || in.PartsChargeMinor < 0 {
			return domain.Quotation{}, nil, fmt.Errorf("%w: charges must be >= 0", domain.ErrInvalidQuotation)
		}
		if in.ServiceChargeMinor > maxPriceMinor || in.PartsChargeMinor > maxPriceMinor {
			return domain.Quotation{}, nil, errPriceTooLarge
		}
		subtotalMinor = in.ServiceChargeMinor + in.PartsChargeMinor
		if subtotalMinor <= 0 {
			return domain.Quotation{}, nil, fmt.Errorf("%w: quotation must include line_items or positive charges", domain.ErrInvalidQuotation)
		}
	}

	if in.DiscountMinor < 0 || in.TaxMinor < 0 {
		return domain.Quotation{}, nil, fmt.Errorf("%w: discount and tax must be >= 0", domain.ErrInvalidQuotation)
	}
	if in.DiscountMinor > 2*maxPriceMinor || in.TaxMinor > maxPriceMinor {
		return domain.Quotation{}, nil, errPriceTooLarge
	}
	totalMinor := subtotalMinor + in.TaxMinor - in.DiscountMinor
	if totalMinor < 0 {
		return domain.Quotation{}, nil, fmt.Errorf("%w: total amount cannot be negative", domain.ErrInvalidQuotation)
	}
	// Free work can be agreed with staff, but a customer is never asked to approve a price of zero.
	if totalMinor == 0 && !in.PreAgreed {
		return domain.Quotation{}, nil, fmt.Errorf("%w: total amount must be more than zero", domain.ErrInvalidQuotation)
	}

	now := s.now().UTC()
	updated := *wo
	expectedVer := wo.Version

	// Validate work order state transition before superseding existing quotations.
	if in.PreAgreed {
		if updated.Status != domain.StatusReceived && updated.Status != domain.StatusUnderInspection {
			return domain.Quotation{}, nil, fmt.Errorf("%w: pre-agreed quotation only allowed from RECEIVED or UNDER_INSPECTION (current: %q)", domain.ErrInvalidTransition, updated.Status)
		}
		histID, err := newUUIDv4()
		if err != nil {
			return domain.Quotation{}, nil, err
		}
		prev := updated.Status
		updated.Status = domain.StatusApprovedWaitingForService
		updated.AgreedAmountMinor = totalMinor
		reconcilePaymentStatus(&updated)
		updated.History = append(updated.History, domain.TransitionRecord{
			ID:          histID,
			FromStatus:  &prev,
			ToStatus:    domain.StatusApprovedWaitingForService,
			Action:      domain.ActionPreApprovedAtIntake,
			ActorUserID: strings.TrimSpace(in.ActorUserID),
			ActorName:   strings.TrimSpace(in.ActorName),
			ActorType:   domain.ActorTypeStaff,
			Notes:       strings.TrimSpace(in.Notes),
			CreatedAt:   now,
		})
	} else {
		var action domain.Action
		switch updated.Status {
		case domain.StatusReceived:
			// Advance RECEIVED -> UNDER_INSPECTION -> AWAITING_CUSTOMER_APPROVAL cleanly.
			histID, err := newUUIDv4()
			if err != nil {
				return domain.Quotation{}, nil, err
			}
			prev := updated.Status
			updated.Status = domain.StatusUnderInspection
			updated.History = append(updated.History, domain.TransitionRecord{
				ID:          histID,
				FromStatus:  &prev,
				ToStatus:    domain.StatusUnderInspection,
				Action:      domain.ActionStartInspection,
				ActorUserID: strings.TrimSpace(in.ActorUserID),
				ActorName:   strings.TrimSpace(in.ActorName),
				ActorType:   domain.ActorTypeStaff,
				CreatedAt:   now,
			})
			action = domain.ActionIssueQuotation
		case domain.StatusUnderInspection:
			action = domain.ActionIssueQuotation
		case domain.StatusAwaitingCustomerApproval,
			domain.StatusCustomerRejected,
			domain.StatusApprovedWaitingForService,
			domain.StatusServiceInProgress:
			action = domain.ActionIssueRevisedQuotation
		default:
			return domain.Quotation{}, nil, fmt.Errorf("%w: cannot issue quotation from status %q", domain.ErrInvalidTransition, updated.Status)
		}

		nextStatus, err := domain.NextStatus(updated.Status, action)
		if err != nil {
			return domain.Quotation{}, nil, err
		}
		histID, err := newUUIDv4()
		if err != nil {
			return domain.Quotation{}, nil, err
		}
		prev := updated.Status
		updated.Status = nextStatus
		updated.History = append(updated.History, domain.TransitionRecord{
			ID:          histID,
			FromStatus:  &prev,
			ToStatus:    nextStatus,
			Action:      action,
			ActorUserID: strings.TrimSpace(in.ActorUserID),
			ActorName:   strings.TrimSpace(in.ActorName),
			ActorType:   domain.ActorTypeStaff,
			Notes:       strings.TrimSpace(in.Notes),
			CreatedAt:   now,
		})
	}

	nextVersion, err := s.quotations.SupersedeOpenByWorkOrder(ctx, orgID, woID)
	if err != nil {
		return domain.Quotation{}, nil, err
	}

	qID, err := newUUIDv4()
	if err != nil {
		return domain.Quotation{}, nil, err
	}

	qStatus := domain.QuotationStatusSent
	var decSource domain.DecisionSource
	var decidedBy string
	var decidedAt *time.Time
	if in.PreAgreed {
		qStatus = domain.QuotationStatusApproved
		decSource = domain.DecisionSourceManualStaff
		decidedBy = strings.TrimSpace(in.ActorUserID)
		t := now
		decidedAt = &t
	}

	q := domain.Quotation{
		ID:                 qID,
		WorkOrderID:        woID,
		OrganizationID:     orgID,
		Version:            nextVersion,
		Status:             qStatus,
		ServiceChargeMinor: in.ServiceChargeMinor,
		PartsChargeMinor:   in.PartsChargeMinor,
		SubtotalMinor:      subtotalMinor,
		DiscountMinor:      in.DiscountMinor,
		TaxMinor:           in.TaxMinor,
		TotalMinor:         totalMinor,
		CurrencyCode:       currency,
		LineItems:          lineItems,
		Diagnosis:          strings.TrimSpace(in.Diagnosis),
		Notes:              strings.TrimSpace(in.Notes),
		ExpiresAt:          in.ExpiresAt,
		DecisionSource:     decSource,
		DecidedBy:          decidedBy,
		DecidedAt:          decidedAt,
		CreatedBy:          strings.TrimSpace(in.ActorUserID),
		CreatedAt:          now,
	}
	if err := q.Validate(); err != nil {
		return domain.Quotation{}, nil, err
	}

	if err := s.quotations.Create(ctx, orgID, q); err != nil {
		return domain.Quotation{}, nil, err
	}

	updated.Version = expectedVer + 1
	updated.UpdatedAt = now
	if err := s.workOrders.UpdateWithVersion(ctx, orgID, updated, expectedVer); err != nil {
		return domain.Quotation{}, nil, err
	}
	if idemKey != "" {
		if err := s.quotations.SaveCreateIdempotency(ctx, orgID, woID, idemKey, q.ID); err != nil {
			return domain.Quotation{}, nil, err
		}
	}
	if q.Status == domain.QuotationStatusSent && updated.Status == domain.StatusAwaitingCustomerApproval {
		return q, &WorkOrderEvent{
			Event: EventQuotationReady, WorkOrderID: updated.ID, ReferenceID: updated.ReferenceID,
			CustomerID: updated.CustomerID, ItemName: updated.ItemName, ActorUserID: strings.TrimSpace(in.ActorUserID),
			QuotationID: q.ID, QuotationVersion: q.Version, QuoteTotalMinor: q.TotalMinor, Currency: q.CurrencyCode,
			WhatsAppMode: string(updated.WhatsAppMode), ExtraCharge: updated.AgreedAmountMinor > 0,
		}, nil
	}
	return q, nil, nil
}

// reconcilePaymentStatus compares money already received with a newly agreed price.
func reconcilePaymentStatus(wo *domain.WorkOrder) {
	switch {
	case wo.PaidAmountMinor <= 0:
	case wo.PaidAmountMinor >= wo.AgreedAmountMinor:
		wo.PaymentStatus = domain.PaymentPaid
	default:
		wo.PaymentStatus = domain.PaymentPartiallyPaid
	}
}

// RecordQuotationResponse records an authoritative customer approval or rejection for an open quotation version.
// Stale, superseded, expired, or already-decided quotations are rejected with ErrQuotationNotDecidable (409 Conflict).
func (s *Service) RecordQuotationResponse(ctx context.Context, organizationID, quotationID string, in RecordQuotationResponseInput) (domain.QuotationResponseRecord, error) {
	orgID := strings.TrimSpace(organizationID)
	qID := strings.TrimSpace(quotationID)
	if orgID == "" || qID == "" {
		return domain.QuotationResponseRecord{}, domain.ErrQuotationNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.QuotationResponseRecord{}, err
	}

	decision, err := domain.ParseQuotationDecision(in.Decision)
	if err != nil {
		return domain.QuotationResponseRecord{}, err
	}
	source := in.Source
	if source == "" {
		source = domain.DecisionSourceManualStaff
	}
	if !source.Valid() {
		return domain.QuotationResponseRecord{}, fmt.Errorf("%w: unsupported decision_source %q", domain.ErrInvalidQuotation, source)
	}

	q, err := s.quotations.GetByID(ctx, orgID, qID)
	if err != nil {
		return domain.QuotationResponseRecord{}, err
	}
	if q == nil {
		return domain.QuotationResponseRecord{}, domain.ErrQuotationNotFound
	}

	var (
		rec     domain.QuotationResponseRecord
		alert   *pendingAlert
		refused error
	)
	err = s.InOrderTx(ctx, orgID, q.WorkOrderID, func(ctx context.Context) error {
		var err error
		rec, alert, err = s.recordQuotationResponse(ctx, orgID, qID, decision, source, in)
		if errors.Is(err, domain.ErrQuotationNotDecidable) {
			// A refusal can still record something, such as a customer's change of mind.
			refused = err
			return nil
		}
		return err
	})
	if err != nil {
		return domain.QuotationResponseRecord{}, err
	}
	if alert != nil {
		s.alertStaff(ctx, orgID, alert.kind, alert.order, alert.amountMinor, alert.currency)
	}
	if refused != nil {
		return domain.QuotationResponseRecord{}, refused
	}
	return rec, nil
}

// pendingAlert is sent to staff once the change it reports is saved.
type pendingAlert struct {
	kind        StaffAlertKind
	order       domain.WorkOrder
	amountMinor int64
	currency    string
}

func (s *Service) recordQuotationResponse(ctx context.Context, orgID, qID string, decision domain.QuotationDecision, source domain.DecisionSource, in RecordQuotationResponseInput) (domain.QuotationResponseRecord, *pendingAlert, error) {
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.quotations.GetResponseIdempotency(ctx, orgID, qID, idemKey)
		if err != nil {
			return domain.QuotationResponseRecord{}, nil, err
		}
		if existing != nil {
			return *existing, nil, nil
		}
	}

	q, err := s.quotations.GetByID(ctx, orgID, qID)
	if err != nil {
		return domain.QuotationResponseRecord{}, nil, err
	}
	if q == nil {
		return domain.QuotationResponseRecord{}, nil, domain.ErrQuotationNotFound
	}

	now := s.now().UTC()
	if in.ExpectedVersion > 0 && q.Version != in.ExpectedVersion {
		return domain.QuotationResponseRecord{}, nil, fmt.Errorf("%w: expected quotation version %d, got %d", domain.ErrQuotationNotDecidable, in.ExpectedVersion, q.Version)
	}
	if !q.CanDecide(now) && q.Status != domain.QuotationStatusApproved && fromCustomer(in.ActorType) {
		// The customer answered an older message. Staff may have sent the same price again while it
		// was on its way, and then the answer counts for the newest one.
		newest, err := s.newestQuotation(ctx, orgID, q.WorkOrderID)
		if err != nil {
			return domain.QuotationResponseRecord{}, nil, err
		}
		if newest != nil && newest.ID != q.ID {
			if q.SameOffer(*newest) {
				q = newest
			} else if newest.CanDecide(now) {
				return domain.QuotationResponseRecord{}, nil, &PriceChangedError{TotalMinor: newest.TotalMinor, Currency: newest.CurrencyCode}
			}
		}
	}
	if !q.CanDecide(now) {
		if q.Status == domain.QuotationStatusSent && q.ExpiresAt != nil && now.After(*q.ExpiresAt) {
			q.Status = domain.QuotationStatusExpired
			if err := s.quotations.Update(ctx, orgID, *q); err != nil {
				return domain.QuotationResponseRecord{}, nil, err
			}
		}
		if fromCustomer(in.ActorType) {
			if alert, err := s.lateAnswer(ctx, orgID, *q, decision, idemKey); err != nil {
				return domain.QuotationResponseRecord{}, alert, err
			}
		}
		return domain.QuotationResponseRecord{}, nil, fmt.Errorf("%w: quotation status is %q", domain.ErrQuotationNotDecidable, q.Status)
	}

	wo, err := s.workOrders.GetByID(ctx, orgID, q.WorkOrderID)
	if err != nil {
		return domain.QuotationResponseRecord{}, nil, err
	}
	if wo == nil {
		return domain.QuotationResponseRecord{}, nil, domain.ErrWorkOrderNotFound
	}

	var action domain.Action
	var newQStatus domain.QuotationStatus
	if decision == domain.QuotationDecisionApproved {
		action = domain.ActionApproveQuotation
		newQStatus = domain.QuotationStatusApproved
	} else {
		action = domain.ActionRejectQuotation
		newQStatus = domain.QuotationStatusRejected
	}

	nextStatus, err := domain.NextStatus(wo.Status, action)
	if err != nil {
		return domain.QuotationResponseRecord{}, nil, err
	}

	histID, err := newUUIDv4()
	if err != nil {
		return domain.QuotationResponseRecord{}, nil, err
	}
	recID, err := newUUIDv4()
	if err != nil {
		return domain.QuotationResponseRecord{}, nil, err
	}

	actorType := in.ActorType
	if actorType == "" {
		switch source {
		case domain.DecisionSourceCustomerPortal:
			actorType = domain.ActorTypeCustomerPortal
		case domain.DecisionSourceWhatsAppButton, domain.DecisionSourceWhatsAppQuickReply:
			actorType = domain.ActorTypeCustomerWhatsApp
		default:
			actorType = domain.ActorTypeStaff
		}
	}

	prevStatus := wo.Status
	expectedVer := wo.Version
	updatedWO := *wo
	updatedWO.Status = nextStatus
	updatedWO.Version = expectedVer + 1
	updatedWO.UpdatedAt = now
	if decision == domain.QuotationDecisionApproved {
		updatedWO.AgreedAmountMinor = q.TotalMinor
		updatedWO.CurrencyCode = q.CurrencyCode
		reconcilePaymentStatus(&updatedWO)
	}
	updatedWO.History = append(updatedWO.History, domain.TransitionRecord{
		ID:          histID,
		FromStatus:  &prevStatus,
		ToStatus:    nextStatus,
		Action:      action,
		ActorUserID: strings.TrimSpace(in.ActorUserID),
		ActorName:   strings.TrimSpace(in.ActorName),
		ActorType:   actorType,
		Reason:      strings.TrimSpace(in.Reason),
		Notes:       strings.TrimSpace(in.Notes),
		CreatedAt:   now,
	})

	updatedQ := *q
	updatedQ.Status = newQStatus
	updatedQ.DecisionSource = source
	updatedQ.DecidedBy = strings.TrimSpace(in.ActorUserID)
	t := now
	updatedQ.DecidedAt = &t
	updatedQ.DecisionReason = strings.TrimSpace(in.Reason)
	updatedQ.DecisionNotes = strings.TrimSpace(in.Notes)

	if err := s.workOrders.UpdateWithVersion(ctx, orgID, updatedWO, expectedVer); err != nil {
		return domain.QuotationResponseRecord{}, nil, err
	}
	if err := s.quotations.Update(ctx, orgID, updatedQ); err != nil {
		return domain.QuotationResponseRecord{}, nil, err
	}

	rec := domain.QuotationResponseRecord{
		ID:             recID,
		QuotationID:    q.ID,
		WorkOrderID:    q.WorkOrderID,
		OrganizationID: orgID,
		Decision:       decision,
		Source:         source,
		Reason:         strings.TrimSpace(in.Reason),
		Notes:          strings.TrimSpace(in.Notes),
		ActorUserID:    strings.TrimSpace(in.ActorUserID),
		RespondedAt:    now,
	}
	if idemKey != "" {
		if err := s.quotations.SaveResponseIdempotency(ctx, orgID, qID, idemKey, rec); err != nil {
			return domain.QuotationResponseRecord{}, nil, err
		}
	}
	if fromCustomer(actorType) {
		kind := StaffAlertPriceApproved
		if decision == domain.QuotationDecisionRejected {
			kind = StaffAlertPriceDeclined
		}
		return rec, &pendingAlert{kind, updatedWO, q.TotalMinor, q.CurrencyCode}, nil
	}
	return rec, nil, nil
}

// PriceChangedError rejects an answer to an older price because a different one is waiting.
// It unwraps to domain.ErrQuotationNotDecidable.
type PriceChangedError struct {
	TotalMinor int64
	Currency   string
}

func (e *PriceChangedError) Error() string {
	return fmt.Sprintf("%s: a different price was sent later", domain.ErrQuotationNotDecidable)
}

func (e *PriceChangedError) Unwrap() error { return domain.ErrQuotationNotDecidable }

func (s *Service) newestQuotation(ctx context.Context, orgID, workOrderID string) (*domain.Quotation, error) {
	all, err := s.quotations.ListByWorkOrder(ctx, orgID, workOrderID)
	if err != nil {
		return nil, err
	}
	var newest *domain.Quotation
	for i := range all {
		if newest == nil || all[i].Version > newest.Version {
			newest = &all[i]
		}
	}
	return newest, nil
}

// GetQuotationByID retrieves a quotation strictly scoped to organizationID.
func (s *Service) GetQuotationByID(ctx context.Context, organizationID, quotationID string) (*domain.Quotation, error) {
	return s.quotations.GetByID(ctx, strings.TrimSpace(organizationID), strings.TrimSpace(quotationID))
}

// ListQuotationsByWorkOrder lists all quotation versions for a work order strictly scoped to organizationID.
func (s *Service) ListQuotationsByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]domain.Quotation, error) {
	return s.quotations.ListByWorkOrder(ctx, strings.TrimSpace(organizationID), strings.TrimSpace(workOrderID))
}

// RecordHandover records physical delivery or non-repairable return and transitions the work order to DELIVERED.
func (s *Service) RecordHandover(ctx context.Context, organizationID, workOrderID string, in RecordHandoverInput) (domain.Handover, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.Handover{}, domain.ErrWorkOrderNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.Handover{}, err
	}

	var h domain.Handover
	var done *domain.WorkOrder
	err := s.InOrderTx(ctx, orgID, woID, func(ctx context.Context) error {
		var err error
		h, done, err = s.recordHandover(ctx, orgID, woID, in)
		return err
	})
	if err != nil {
		return domain.Handover{}, err
	}
	if done != nil {
		s.emitStatusChange(ctx, orgID, "", *done, h.HandedOverBy)
	}
	return h, nil
}

func (s *Service) recordHandover(ctx context.Context, orgID, woID string, in RecordHandoverInput) (domain.Handover, *domain.WorkOrder, error) {
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.handovers.GetIdempotency(ctx, orgID, woID, idemKey)
		if err != nil {
			return domain.Handover{}, nil, err
		}
		if existing != nil {
			return *existing, nil, nil
		}
	}

	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return domain.Handover{}, nil, err
	}
	if wo == nil {
		return domain.Handover{}, nil, domain.ErrWorkOrderNotFound
	}

	if !in.HandoverType.Valid() {
		return domain.Handover{}, nil, fmt.Errorf("%w: unsupported handover_type %q", domain.ErrInvalidHandover, in.HandoverType)
	}
	if in.HandoverType.IsDelivery() && wo.Status != domain.StatusReadyForCollection {
		return domain.Handover{}, nil, fmt.Errorf("%w: delivery handover requires READY_FOR_COLLECTION status (current: %q)", domain.ErrInvalidTransition, wo.Status)
	}
	if in.HandoverType.IsReturn() && wo.Status != domain.StatusReturnPending {
		return domain.Handover{}, nil, fmt.Errorf("%w: return handover requires RETURN_PENDING status (current: %q)", domain.ErrInvalidTransition, wo.Status)
	}

	nextStatus, err := domain.NextStatus(wo.Status, domain.ActionConfirmHandover)
	if err != nil {
		return domain.Handover{}, nil, err
	}

	hID, err := newUUIDv4()
	if err != nil {
		return domain.Handover{}, nil, err
	}
	histID, err := newUUIDv4()
	if err != nil {
		return domain.Handover{}, nil, err
	}

	now := s.now().UTC()
	h := domain.Handover{
		ID:                   hID,
		WorkOrderID:          woID,
		OrganizationID:       orgID,
		HandoverType:         in.HandoverType,
		RecipientName:        strings.TrimSpace(in.RecipientName),
		RecipientPhone:       strings.TrimSpace(in.RecipientPhone),
		IDVerificationNote:   strings.TrimSpace(in.IDVerificationNote),
		CustomerAcknowledged: in.CustomerAcknowledged,
		Notes:                strings.TrimSpace(in.Notes),
		HandedOverBy:         strings.TrimSpace(in.ActorUserID),
		HandedOverByName:     strings.TrimSpace(in.ActorName),
		HandedOverAt:         now,
	}
	if err := h.Validate(); err != nil {
		return domain.Handover{}, nil, err
	}

	if err := s.handovers.Create(ctx, orgID, h); err != nil {
		return domain.Handover{}, nil, err
	}

	prevStatus := wo.Status
	expectedVer := wo.Version
	updated := *wo
	updated.Status = nextStatus
	updated.Version = expectedVer + 1
	updated.UpdatedAt = now
	updated.History = append(updated.History, domain.TransitionRecord{
		ID:          histID,
		FromStatus:  &prevStatus,
		ToStatus:    nextStatus,
		Action:      domain.ActionConfirmHandover,
		ActorUserID: h.HandedOverBy,
		ActorName:   h.HandedOverByName,
		ActorType:   domain.ActorTypeStaff,
		Notes:       h.Notes,
		CreatedAt:   now,
	})

	if err := s.workOrders.UpdateWithVersion(ctx, orgID, updated, expectedVer); err != nil {
		return domain.Handover{}, nil, err
	}
	if idemKey != "" {
		if err := s.handovers.SaveIdempotency(ctx, orgID, woID, idemKey, h); err != nil {
			return domain.Handover{}, nil, err
		}
	}
	return h, &updated, nil
}

// UpdatePaymentTotals updates a work order's paid amount and payment status independently of operational status.
func (s *Service) UpdatePaymentTotals(ctx context.Context, organizationID, workOrderID string, totalPaidMinor int64, paymentStatus domain.PaymentStatus) error {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.ErrWorkOrderNotFound
	}
	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return err
	}
	if wo == nil {
		return domain.ErrWorkOrderNotFound
	}
	if !paymentStatus.Valid() {
		return fmt.Errorf("%w: invalid payment status %q", domain.ErrInvalidWorkOrder, paymentStatus)
	}
	if totalPaidMinor < 0 {
		return fmt.Errorf("%w: total paid minor must be >= 0", domain.ErrInvalidWorkOrder)
	}

	expectedVer := wo.Version
	updated := *wo
	updated.PaidAmountMinor = totalPaidMinor
	updated.PaymentStatus = paymentStatus
	updated.UpdatedAt = s.now().UTC()
	// Keep operational Status untouched; preserve optimistic concurrency version or keep version consistent
	// Note: payment status is independent of operational transitions, so we update without breaking
	// staff's operational expected_version (version remains expectedVer).
	return s.workOrders.UpdateWithVersion(ctx, orgID, updated, expectedVer)
}
