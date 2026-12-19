package transport

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

type createInspectionRequest struct {
	IsRepairable          *bool     `json:"is_repairable"`
	RepairFeasible        *bool     `json:"repair_feasible"`
	PhysicalCondition     string    `json:"physical_condition"`
	Findings              string    `json:"findings"`
	DiagnosticNotes       string    `json:"diagnostic_notes"`
	Reason                string    `json:"reason"`
	EstimatedAmount       *moneyDTO `json:"estimated_amount"`
	Notes                 string    `json:"notes"`
	AssignedTechnicianID  string    `json:"assigned_technician_id"`
	EstimatedCompletionAt string    `json:"estimated_completion_at"`
	AttachmentAssetIDs    []string  `json:"attachment_asset_ids"`
}

type inspectionDTO struct {
	ID                    string    `json:"id"`
	WorkOrderID           string    `json:"work_order_id"`
	IsRepairable          bool      `json:"is_repairable"`
	RepairFeasible        bool      `json:"repair_feasible"`
	PhysicalCondition     *string   `json:"physical_condition,omitempty"`
	Findings              string    `json:"findings"`
	DiagnosticNotes       *string   `json:"diagnostic_notes,omitempty"`
	Reason                *string   `json:"reason"`
	EstimatedAmount       *moneyDTO `json:"estimated_amount,omitempty"`
	Notes                 *string   `json:"notes"`
	AssignedTechnicianID  *string   `json:"assigned_technician_id,omitempty"`
	EstimatedCompletionAt *string   `json:"estimated_completion_at,omitempty"`
	AttachmentAssetIDs    []string  `json:"attachment_asset_ids,omitempty"`
	InspectedBy           string    `json:"inspected_by"`
	InspectedByName       *string   `json:"inspected_by_name"`
	RecordedBy            string    `json:"recorded_by"`
	InspectedAt           string    `json:"inspected_at"`
	CreatedAt             string    `json:"created_at"`
}

type quotationLineItemInputDTO struct {
	Description    string   `json:"description"`
	Quantity       int      `json:"quantity"`
	UnitPrice      moneyDTO `json:"unit_price"`
	UnitPriceMinor int64    `json:"unit_price_minor"`
}

type createQuotationRequest struct {
	LineItems          []quotationLineItemInputDTO `json:"line_items"`
	ServiceChargeMinor int64                       `json:"service_charge_minor"`
	PartsChargeMinor   int64                       `json:"parts_charge_minor"`
	DiscountMinor      int64                       `json:"discount_minor"`
	TaxMinor           int64                       `json:"tax_minor"`
	CurrencyCode       string                      `json:"currency_code"`
	TaxAmount          *moneyDTO                   `json:"tax_amount"`
	DiscountAmount     *moneyDTO                   `json:"discount_amount"`
	Diagnosis          string                      `json:"diagnosis"`
	Notes              string                      `json:"notes"`
	ExpiresAt          string                      `json:"expires_at"`
	PreAgreed          bool                        `json:"pre_agreed"`
	SendWhatsApp       bool                        `json:"send_whatsapp"`
	SkipMessage        bool                        `json:"skip_customer_message"`
	ExpectedVersion    int                         `json:"expected_version"`
}

type quotationLineItemDTO struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Quantity    int      `json:"quantity"`
	UnitPrice   moneyDTO `json:"unit_price"`
	LineTotal   moneyDTO `json:"line_total"`
}

type quotationDTO struct {
	ID                 string                 `json:"id"`
	WorkOrderID        string                 `json:"work_order_id"`
	Version            int                    `json:"version"`
	Status             domain.QuotationStatus `json:"status"`
	ServiceChargeMinor int64                  `json:"service_charge_minor"`
	PartsChargeMinor   int64                  `json:"parts_charge_minor"`
	DiscountMinor      int64                  `json:"discount_minor"`
	TaxMinor           int64                  `json:"tax_minor"`
	TotalMinor         int64                  `json:"total_minor"`
	CurrencyCode       string                 `json:"currency_code"`
	SubtotalAmount     moneyDTO               `json:"subtotal_amount"`
	TaxAmount          moneyDTO               `json:"tax_amount"`
	DiscountAmount     moneyDTO               `json:"discount_amount"`
	TotalAmount        moneyDTO               `json:"total_amount"`
	LineItems          []quotationLineItemDTO `json:"line_items"`
	Diagnosis          *string                `json:"diagnosis,omitempty"`
	ExpiresAt          *string                `json:"expires_at"`
	ApprovedAt         *string                `json:"approved_at"`
	DecidedAt          *string                `json:"decided_at,omitempty"`
	DecidedBy          *string                `json:"decided_by,omitempty"`
	DecisionSource     *domain.DecisionSource `json:"decision_source"`
	Notes              *string                `json:"notes"`
	CreatedBy          string                 `json:"created_by"`
	CreatedAt          string                 `json:"created_at"`
}

type recordQuotationResponseRequest struct {
	Decision       string                `json:"decision"`
	Source         domain.DecisionSource `json:"source"`
	DecisionSource domain.DecisionSource `json:"decision_source"`
	Reason         string                `json:"reason"`
	Notes          string                `json:"notes"`
}

type quotationResponseRecordDTO struct {
	ID          string                   `json:"id"`
	QuotationID string                   `json:"quotation_id"`
	WorkOrderID string                   `json:"work_order_id"`
	Decision    domain.QuotationDecision `json:"decision"`
	Source      domain.DecisionSource    `json:"source"`
	Reason      *string                  `json:"reason"`
	Notes       *string                  `json:"notes"`
	ActorUserID *string                  `json:"actor_user_id"`
	RespondedAt string                   `json:"responded_at"`
}

type recordHandoverRequest struct {
	HandoverType         domain.HandoverType `json:"handover_type"`
	CollectedByName      string              `json:"collected_by_name"`
	RecipientName        string              `json:"recipient_name"`
	CollectedByPhone     string              `json:"collected_by_phone"`
	IDVerificationNote   string              `json:"id_verification_note"`
	CustomerAcknowledged bool                `json:"customer_acknowledged"`
	Notes                string              `json:"notes"`
}

type handoverDTO struct {
	ID                   string              `json:"id"`
	WorkOrderID          string              `json:"work_order_id"`
	HandoverType         domain.HandoverType `json:"handover_type"`
	CollectedByName      string              `json:"collected_by_name"`
	RecipientName        string              `json:"recipient_name"`
	CollectedByPhone     *string             `json:"collected_by_phone"`
	IDVerificationNote   *string             `json:"id_verification_note"`
	CustomerAcknowledged bool                `json:"customer_acknowledged"`
	Notes                *string             `json:"notes"`
	HandedOverBy         string              `json:"handed_over_by"`
	HandedOverByName     *string             `json:"handed_over_by_name"`
	HandedOverAt         string              `json:"handed_over_at"`
}

type paymentSummaryDTO struct {
	ID             string   `json:"id"`
	WorkOrderID    string   `json:"work_order_id"`
	Amount         moneyDTO `json:"amount"`
	Method         string   `json:"method"`
	Reference      *string  `json:"reference"`
	Notes          *string  `json:"notes"`
	RecordedBy     string   `json:"recorded_by"`
	RecordedByName *string  `json:"recorded_by_name"`
	RecordedAt     string   `json:"recorded_at"`
}

// CreateInspection handles POST /api/v1/work-orders/{id}/inspections.
func (h Handler) CreateInspection(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req createInspectionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	repairFeasible := true
	if req.IsRepairable != nil {
		repairFeasible = *req.IsRepairable
	} else if req.RepairFeasible != nil {
		repairFeasible = *req.RepairFeasible
	}

	var estAmountMinor int64
	var estCurrency string
	if req.EstimatedAmount != nil {
		estAmountMinor = req.EstimatedAmount.AmountMinor
		estCurrency = req.EstimatedAmount.Currency
	}

	var estComp *time.Time
	if raw := strings.TrimSpace(req.EstimatedCompletionAt); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_TIMESTAMP", "estimated_completion_at must be valid RFC3339.")
			return
		}
		t := parsed.UTC()
		estComp = &t
	}

	diagNotes := req.DiagnosticNotes
	if strings.TrimSpace(diagNotes) == "" {
		diagNotes = req.Notes
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	ins, err := h.Service.CreateInspection(r.Context(), id.ActiveOrganizationID, woID, application.CreateInspectionInput{
		PhysicalCondition:     req.PhysicalCondition,
		Findings:              req.Findings,
		DiagnosticNotes:       diagNotes,
		RepairFeasible:        repairFeasible,
		Reason:                req.Reason,
		EstimatedAmountMinor:  estAmountMinor,
		CurrencyCode:          estCurrency,
		AssignedTechnicianID:  req.AssignedTechnicianID,
		EstimatedCompletionAt: estComp,
		AttachmentAssetIDs:    req.AttachmentAssetIDs,
		ActorUserID:           id.UserID,
		IdempotencyKey:        strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toInspectionDTO(ins))
}

// CreateQuotation handles POST /api/v1/work-orders/{id}/quotations.
func (h Handler) CreateQuotation(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req createQuotationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	if req.PreAgreed && !id.HasPermission(authdomain.PermQuotationsRecordManualDecision) {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Insufficient permissions to record a pre-agreed quotation.")
		return
	}

	var expiresAt *time.Time
	if raw := strings.TrimSpace(req.ExpiresAt); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_TIMESTAMP", "expires_at must be valid RFC3339.")
			return
		}
		t := parsed.UTC()
		expiresAt = &t
	}

	taxMinor := req.TaxMinor
	currency := req.CurrencyCode
	if req.TaxAmount != nil {
		taxMinor = req.TaxAmount.AmountMinor
		if currency == "" {
			currency = req.TaxAmount.Currency
		}
	}
	discountMinor := req.DiscountMinor
	if req.DiscountAmount != nil {
		discountMinor = req.DiscountAmount.AmountMinor
		if currency == "" {
			currency = req.DiscountAmount.Currency
		}
	}

	lineItems := make([]application.QuotationLineItemInput, 0, len(req.LineItems))
	for _, li := range req.LineItems {
		unitMinor := li.UnitPrice.AmountMinor
		if unitMinor == 0 && li.UnitPriceMinor > 0 {
			unitMinor = li.UnitPriceMinor
		}
		liCur := li.UnitPrice.Currency
		if currency == "" && liCur != "" {
			currency = liCur
		}
		lineItems = append(lineItems, application.QuotationLineItemInput{
			Description:    li.Description,
			Quantity:       li.Quantity,
			UnitPriceMinor: unitMinor,
			CurrencyCode:   liCur,
		})
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	q, err := h.Service.CreateQuotation(r.Context(), id.ActiveOrganizationID, woID, application.CreateQuotationInput{
		ServiceChargeMinor: req.ServiceChargeMinor,
		PartsChargeMinor:   req.PartsChargeMinor,
		DiscountMinor:      discountMinor,
		TaxMinor:           taxMinor,
		CurrencyCode:       currency,
		LineItems:          lineItems,
		Diagnosis:          req.Diagnosis,
		Notes:              req.Notes,
		ExpiresAt:          expiresAt,
		PreAgreed:          req.PreAgreed,
		ActorUserID:        id.UserID,
		IdempotencyKey:     strings.TrimSpace(r.Header.Get("Idempotency-Key")),

		ExpectedVersion:     req.ExpectedVersion,
		SkipCustomerMessage: req.SkipMessage,
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toQuotationDTO(q))
}

// RecordQuotationResponse handles POST /api/v1/quotations/{id}/responses.
func (h Handler) RecordQuotationResponse(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req recordQuotationResponseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	source := req.Source
	if source == "" {
		source = req.DecisionSource
	}
	if source == "" {
		source = domain.DecisionSourceManualStaff
	}

	qID := strings.TrimSpace(r.PathValue("id"))
	rec, err := h.Service.RecordQuotationResponse(r.Context(), id.ActiveOrganizationID, qID, application.RecordQuotationResponseInput{
		Decision:       req.Decision,
		Source:         source,
		Reason:         req.Reason,
		Notes:          req.Notes,
		ActorUserID:    id.UserID,
		ActorType:      domain.ActorTypeStaff,
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, quotationResponseRecordDTO{
		ID:          rec.ID,
		QuotationID: rec.QuotationID,
		WorkOrderID: rec.WorkOrderID,
		Decision:    rec.Decision,
		Source:      rec.Source,
		Reason:      nullableString(rec.Reason),
		Notes:       nullableString(rec.Notes),
		ActorUserID: nullableString(rec.ActorUserID),
		RespondedAt: rec.RespondedAt.UTC().Format(time.RFC3339),
	})
}

// RecordHandover handles POST /api/v1/work-orders/{id}/handover.
func (h Handler) RecordHandover(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req recordHandoverRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	recipientName := strings.TrimSpace(req.CollectedByName)
	if recipientName == "" {
		recipientName = strings.TrimSpace(req.RecipientName)
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	ho, err := h.Service.RecordHandover(r.Context(), id.ActiveOrganizationID, woID, application.RecordHandoverInput{
		HandoverType:         req.HandoverType,
		RecipientName:        recipientName,
		RecipientPhone:       req.CollectedByPhone,
		IDVerificationNote:   req.IDVerificationNote,
		CustomerAcknowledged: req.CustomerAcknowledged,
		Notes:                req.Notes,
		ActorUserID:          id.UserID,
		IdempotencyKey:       strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toHandoverDTO(ho))
}

func toInspectionDTO(ins domain.Inspection) inspectionDTO {
	var estAmt *moneyDTO
	if ins.EstimatedAmountMinor > 0 {
		estAmt = &moneyDTO{AmountMinor: ins.EstimatedAmountMinor, Currency: ins.CurrencyCode}
	}
	var estComp *string
	if ins.EstimatedCompletionAt != nil {
		v := ins.EstimatedCompletionAt.UTC().Format(time.RFC3339)
		estComp = &v
	}
	ts := ins.CreatedAt.UTC().Format(time.RFC3339)
	return inspectionDTO{
		ID:                    ins.ID,
		WorkOrderID:           ins.WorkOrderID,
		IsRepairable:          ins.RepairFeasible,
		RepairFeasible:        ins.RepairFeasible,
		PhysicalCondition:     nullableString(ins.PhysicalCondition),
		Findings:              ins.Findings,
		DiagnosticNotes:       nullableString(ins.DiagnosticNotes),
		Reason:                nullableString(ins.Reason),
		EstimatedAmount:       estAmt,
		Notes:                 nullableString(ins.DiagnosticNotes),
		AssignedTechnicianID:  nullableString(ins.AssignedTechnicianID),
		EstimatedCompletionAt: estComp,
		AttachmentAssetIDs:    ins.AttachmentAssetIDs,
		InspectedBy:           ins.RecordedBy,
		InspectedByName:       nullableString(ins.RecordedByName),
		RecordedBy:            ins.RecordedBy,
		InspectedAt:           ts,
		CreatedAt:             ts,
	}
}

func toQuotationDTO(q domain.Quotation) quotationDTO {
	items := make([]quotationLineItemDTO, 0, len(q.LineItems))
	for _, li := range q.LineItems {
		items = append(items, quotationLineItemDTO{
			ID:          li.ID,
			Description: li.Description,
			Quantity:    li.Quantity,
			UnitPrice:   moneyDTO{AmountMinor: li.UnitPriceMinor, Currency: li.CurrencyCode},
			LineTotal:   moneyDTO{AmountMinor: li.LineTotalMinor, Currency: li.CurrencyCode},
		})
	}
	var expAt *string
	if q.ExpiresAt != nil {
		v := q.ExpiresAt.UTC().Format(time.RFC3339)
		expAt = &v
	}
	var decidedAt *string
	var approvedAt *string
	if q.DecidedAt != nil {
		v := q.DecidedAt.UTC().Format(time.RFC3339)
		decidedAt = &v
		if q.Status == domain.QuotationStatusApproved {
			approvedAt = &v
		}
	}
	var decSrc *domain.DecisionSource
	if q.DecisionSource != "" {
		v := q.DecisionSource
		decSrc = &v
	}
	return quotationDTO{
		ID:                 q.ID,
		WorkOrderID:        q.WorkOrderID,
		Version:            q.Version,
		Status:             q.Status,
		ServiceChargeMinor: q.ServiceChargeMinor,
		PartsChargeMinor:   q.PartsChargeMinor,
		DiscountMinor:      q.DiscountMinor,
		TaxMinor:           q.TaxMinor,
		TotalMinor:         q.TotalMinor,
		CurrencyCode:       q.CurrencyCode,
		SubtotalAmount:     moneyDTO{AmountMinor: q.SubtotalMinor, Currency: q.CurrencyCode},
		TaxAmount:          moneyDTO{AmountMinor: q.TaxMinor, Currency: q.CurrencyCode},
		DiscountAmount:     moneyDTO{AmountMinor: q.DiscountMinor, Currency: q.CurrencyCode},
		TotalAmount:        moneyDTO{AmountMinor: q.TotalMinor, Currency: q.CurrencyCode},
		LineItems:          items,
		Diagnosis:          nullableString(q.Diagnosis),
		ExpiresAt:          expAt,
		ApprovedAt:         approvedAt,
		DecidedAt:          decidedAt,
		DecidedBy:          nullableString(q.DecidedBy),
		DecisionSource:     decSrc,
		Notes:              nullableString(q.Notes),
		CreatedBy:          q.CreatedBy,
		CreatedAt:          q.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func toHandoverDTO(ho domain.Handover) handoverDTO {
	return handoverDTO{
		ID:                   ho.ID,
		WorkOrderID:          ho.WorkOrderID,
		HandoverType:         ho.HandoverType,
		CollectedByName:      ho.RecipientName,
		RecipientName:        ho.RecipientName,
		CollectedByPhone:     nullableString(ho.RecipientPhone),
		IDVerificationNote:   nullableString(ho.IDVerificationNote),
		CustomerAcknowledged: ho.CustomerAcknowledged,
		Notes:                nullableString(ho.Notes),
		HandedOverBy:         ho.HandedOverBy,
		HandedOverByName:     nullableString(ho.HandedOverByName),
		HandedOverAt:         ho.HandedOverAt.UTC().Format(time.RFC3339),
	}
}

func toPaymentSummaryDTO(p application.PaymentSummary) paymentSummaryDTO {
	return paymentSummaryDTO{
		ID:             p.ID,
		WorkOrderID:    p.WorkOrderID,
		Amount:         moneyDTO{AmountMinor: p.AmountMinor, Currency: p.CurrencyCode},
		Method:         p.Method,
		Reference:      nullableString(p.Reference),
		Notes:          nullableString(p.Notes),
		RecordedBy:     p.RecordedBy,
		RecordedByName: nullableString(p.RecordedByName),
		RecordedAt:     p.RecordedAt.UTC().Format(time.RFC3339),
	}
}
