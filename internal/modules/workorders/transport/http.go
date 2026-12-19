package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// Handler exposes tenant-scoped Service Category and Work Order HTTP endpoints aligned with OpenAPI v1.1.0.
type Handler struct {
	Service *application.Service
}

type cursorPageMeta struct {
	Limit      int     `json:"limit"`
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

type moneyDTO struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type serviceCategoryDTO struct {
	ID                 string         `json:"id"`
	Name               string         `json:"name"`
	Code               string         `json:"code"`
	Description        *string        `json:"description"`
	CustomFieldsSchema map[string]any `json:"custom_fields_schema,omitempty"`
	IsActive           bool           `json:"is_active"`
	CreatedAt          string         `json:"created_at"`
	UpdatedAt          string         `json:"updated_at"`
}

type serviceCategorySummaryDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

type customerSummaryDTO struct {
	ID              string `json:"id"`
	FullName        string `json:"full_name"`
	Phone           string `json:"phone"`
	WhatsAppConsent bool   `json:"whatsapp_consent"`
}

type createServiceCategoryRequest struct {
	Name               string         `json:"name"`
	Code               string         `json:"code"`
	Description        string         `json:"description"`
	CustomFieldsSchema map[string]any `json:"custom_fields_schema"`
	IsActive           *bool          `json:"is_active"`
}

type updateServiceCategoryRequest struct {
	Name               *string        `json:"name"`
	Code               *string        `json:"code"`
	Description        *string        `json:"description"`
	CustomFieldsSchema map[string]any `json:"custom_fields_schema"`
	IsActive           *bool          `json:"is_active"`
}

type createWorkOrderRequest struct {
	CustomerID           string              `json:"customer_id"`
	CategoryID           string              `json:"category_id"`
	ItemName             string              `json:"item_name"`
	Brand                string              `json:"brand"`
	Model                string              `json:"model"`
	SerialNumber         string              `json:"serial_number"`
	ReportedIssue        string              `json:"reported_issue"`
	Notes                string              `json:"notes"`
	WhatsAppMode         domain.WhatsAppMode `json:"whatsapp_mode"`
	AssignedTechnicianID string              `json:"assigned_technician_id"`
	CustomFields         map[string]any      `json:"custom_fields"`
	PromisedOn           string              `json:"promised_on"`
}

type transitionWorkOrderRequest struct {
	Action               string `json:"action"`
	ExpectedVersion      int    `json:"expected_version"`
	Reason               string `json:"reason"`
	Notes                string `json:"notes"`
	AssignedTechnicianID string `json:"assigned_technician_id"`
}

type workOrderDTO struct {
	ID                   string               `json:"id"`
	ReferenceID          string               `json:"reference_id"`
	Status               domain.Status        `json:"status"`
	PaymentStatus        domain.PaymentStatus `json:"payment_status"`
	Version              int                  `json:"version"`
	AgreedAmount         moneyDTO             `json:"agreed_amount"`
	CustomerID           string               `json:"customer_id"`
	CustomerName         string               `json:"customer_name,omitempty"`
	CustomerPhone        string               `json:"customer_phone,omitempty"`
	CategoryID           string               `json:"category_id"`
	ItemName             string               `json:"item_name"`
	AssignedTechnicianID *string              `json:"assigned_technician_id"`
	PromisedOn           *string              `json:"promised_on"`
	CreatedAt            string               `json:"created_at"`
	UpdatedAt            string               `json:"updated_at"`
}

type statusHistoryEntryDTO struct {
	ID          string           `json:"id"`
	FromStatus  *domain.Status   `json:"from_status"`
	ToStatus    domain.Status    `json:"to_status"`
	ActorUserID *string          `json:"actor_user_id"`
	ActorName   *string          `json:"actor_name"`
	ActorType   domain.ActorType `json:"actor_type"`
	Reason      *string          `json:"reason"`
	Notes       *string          `json:"notes"`
	CreatedAt   string           `json:"created_at"`
}

type workOrderDetailDTO struct {
	workOrderDTO
	Customer           *customerSummaryDTO        `json:"customer,omitempty"`
	Category           *serviceCategorySummaryDTO `json:"category,omitempty"`
	AssignedTechnician any                        `json:"assigned_technician"`
	Brand              *string                    `json:"brand"`
	Model              *string                    `json:"model"`
	SerialNumber       *string                    `json:"serial_number"`
	ReportedIssue      string                     `json:"reported_issue"`
	Notes              *string                    `json:"notes"`
	WhatsAppMode       domain.WhatsAppMode        `json:"whatsapp_mode"`
	CustomFields       map[string]any             `json:"custom_fields,omitempty"`
	PaidAmount         moneyDTO                   `json:"paid_amount"`
	BalanceDue         moneyDTO                   `json:"balance_due"`
	Inspections        []inspectionDTO            `json:"inspections"`
	Quotations         []quotationDTO             `json:"quotations"`
	Payments           []paymentSummaryDTO        `json:"payments"`
	Handover           *handoverDTO               `json:"handover"`
	Attachments        []attachmentDTO            `json:"attachments"`
	Timeline           []statusHistoryEntryDTO    `json:"timeline"`
}

// ListServiceCategories handles GET /api/v1/organization/service-categories.
func (h Handler) ListServiceCategories(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	q := r.URL.Query()
	limit := parseLimit(q.Get("limit"))
	var isActive *bool
	if rawActive := strings.TrimSpace(q.Get("is_active")); rawActive != "" {
		if parsed, err := strconv.ParseBool(rawActive); err == nil {
			isActive = &parsed
		}
	}

	res, err := h.Service.ListServiceCategories(r.Context(), id.ActiveOrganizationID, application.ServiceCategoryListFilter{
		IsActive: isActive,
		Query:    strings.TrimSpace(q.Get("q")),
		Cursor:   strings.TrimSpace(q.Get("cursor")),
		Limit:    limit,
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	items := make([]serviceCategoryDTO, 0, len(res.Items))
	for _, cat := range res.Items {
		items = append(items, toServiceCategoryDTO(cat))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"page": cursorPageMeta{
			Limit:      limit,
			NextCursor: nullableString(res.NextCursor),
			HasMore:    res.HasMore,
		},
	})
}

// CreateServiceCategory handles POST /api/v1/organization/service-categories.
func (h Handler) CreateServiceCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req createServiceCategoryRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	cat, err := h.Service.CreateServiceCategory(r.Context(), id.ActiveOrganizationID, application.CreateServiceCategoryInput{
		Name:               req.Name,
		Code:               req.Code,
		Description:        req.Description,
		CustomFieldsSchema: req.CustomFieldsSchema,
		IsActive:           req.IsActive,
		IdempotencyKey:     strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toServiceCategoryDTO(cat))
}

// UpdateServiceCategory handles PATCH /api/v1/organization/service-categories/{id}.
func (h Handler) UpdateServiceCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req updateServiceCategoryRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	categoryID := strings.TrimSpace(r.PathValue("id"))
	cat, err := h.Service.UpdateServiceCategory(r.Context(), id.ActiveOrganizationID, categoryID, application.UpdateServiceCategoryInput{
		Name:               req.Name,
		Code:               req.Code,
		Description:        req.Description,
		CustomFieldsSchema: req.CustomFieldsSchema,
		HasCustomFields:    req.CustomFieldsSchema != nil,
		IsActive:           req.IsActive,
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toServiceCategoryDTO(cat))
}

// ListWorkOrders handles GET /api/v1/work-orders.
func (h Handler) ListWorkOrders(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	q := r.URL.Query()
	limit := parseLimit(q.Get("limit"))

	res, err := h.Service.ListWorkOrders(r.Context(), id.ActiveOrganizationID, application.WorkOrderListFilter{
		Status:               domain.Status(strings.TrimSpace(q.Get("status"))),
		PaymentStatus:        domain.PaymentStatus(strings.TrimSpace(q.Get("payment_status"))),
		CustomerID:           strings.TrimSpace(q.Get("customer_id")),
		CategoryID:           strings.TrimSpace(q.Get("category_id")),
		AssignedTechnicianID: strings.TrimSpace(q.Get("assigned_technician_id")),
		Query:                strings.TrimSpace(q.Get("q")),
		Cursor:               strings.TrimSpace(q.Get("cursor")),
		Limit:                limit,
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	items := make([]workOrderDTO, 0, len(res.Items))
	for _, wo := range res.Items {
		dto := toWorkOrderDTO(wo, "")
		if cust := h.Service.GetCustomerSummary(r.Context(), id.ActiveOrganizationID, wo.CustomerID); cust != nil {
			dto.CustomerName = cust.FullName
			// Lets the shop find an order by the customer's number, or its last four digits.
			dto.CustomerPhone = cust.Phone
		}
		items = append(items, dto)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"page": cursorPageMeta{
			Limit:      limit,
			NextCursor: nullableString(res.NextCursor),
			HasMore:    res.HasMore,
		},
	})
}

// CreateWorkOrder handles POST /api/v1/work-orders.
func (h Handler) CreateWorkOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req createWorkOrderRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	wo, err := h.Service.CreateWorkOrder(r.Context(), id.ActiveOrganizationID, application.CreateWorkOrderInput{
		CustomerID:           req.CustomerID,
		CategoryID:           req.CategoryID,
		ItemName:             req.ItemName,
		Brand:                req.Brand,
		Model:                req.Model,
		SerialNumber:         req.SerialNumber,
		ReportedIssue:        req.ReportedIssue,
		Notes:                req.Notes,
		WhatsAppMode:         req.WhatsAppMode,
		AssignedTechnicianID: req.AssignedTechnicianID,
		CustomFields:         req.CustomFields,
		PromisedOn:           req.PromisedOn,
		ActorUserID:          id.UserID,
		IdempotencyKey:       strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	var custName string
	if cust := h.Service.GetCustomerSummary(r.Context(), id.ActiveOrganizationID, wo.CustomerID); cust != nil {
		custName = cust.FullName
	}

	writeJSON(w, http.StatusCreated, toWorkOrderDTO(wo, custName))
}

// GetWorkOrder handles GET /api/v1/work-orders/{id}.
func (h Handler) GetWorkOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	detail, err := h.Service.GetWorkOrderDetail(r.Context(), id.ActiveOrganizationID, woID)
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	var custName string
	var custDTO *customerSummaryDTO
	if detail.Customer != nil {
		custName = detail.Customer.FullName
		custDTO = &customerSummaryDTO{
			ID:              detail.Customer.ID,
			FullName:        detail.Customer.FullName,
			Phone:           detail.Customer.Phone,
			WhatsAppConsent: detail.Customer.WhatsAppConsent,
		}
	}

	var catDTO *serviceCategorySummaryDTO
	if detail.Category != nil {
		catDTO = &serviceCategorySummaryDTO{
			ID:   detail.Category.ID,
			Name: detail.Category.Name,
			Code: detail.Category.Code,
		}
	}

	timeline := make([]statusHistoryEntryDTO, 0, len(detail.WorkOrder.History))
	for _, hEntry := range detail.WorkOrder.History {
		timeline = append(timeline, statusHistoryEntryDTO{
			ID:          hEntry.ID,
			FromStatus:  hEntry.FromStatus,
			ToStatus:    hEntry.ToStatus,
			ActorUserID: nullableString(hEntry.ActorUserID),
			ActorName:   nullableString(hEntry.ActorName),
			ActorType:   hEntry.ActorType,
			Reason:      nullableString(hEntry.Reason),
			Notes:       nullableString(hEntry.Notes),
			CreatedAt:   hEntry.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	inspections := make([]inspectionDTO, 0, len(detail.Inspections))
	for _, ins := range detail.Inspections {
		inspections = append(inspections, toInspectionDTO(ins))
	}
	quotations := make([]quotationDTO, 0, len(detail.Quotations))
	for _, q := range detail.Quotations {
		quotations = append(quotations, toQuotationDTO(q))
	}
	payments := make([]paymentSummaryDTO, 0, len(detail.Payments))
	for _, p := range detail.Payments {
		payments = append(payments, toPaymentSummaryDTO(p))
	}
	var hoDTO *handoverDTO
	if detail.Handover != nil {
		d := toHandoverDTO(*detail.Handover)
		hoDTO = &d
	}
	attachments := make([]attachmentDTO, 0, len(detail.Attachments))
	for _, att := range detail.Attachments {
		attachments = append(attachments, toAttachmentDTO(att))
	}

	wo := detail.WorkOrder
	resp := workOrderDetailDTO{
		workOrderDTO:       toWorkOrderDTO(wo, custName),
		Customer:           custDTO,
		Category:           catDTO,
		AssignedTechnician: technicianDTO(wo),
		Brand:              nullableString(wo.Brand),
		Model:              nullableString(wo.Model),
		SerialNumber:       nullableString(wo.SerialNumber),
		ReportedIssue:      wo.ReportedIssue,
		Notes:              nullableString(wo.Notes),
		WhatsAppMode:       wo.WhatsAppMode,
		CustomFields:       wo.CustomFields,
		PaidAmount:         moneyDTO{AmountMinor: wo.PaidAmountMinor, Currency: wo.CurrencyCode},
		BalanceDue:         moneyDTO{AmountMinor: wo.BalanceDueMinor(), Currency: wo.CurrencyCode},
		Inspections:        inspections,
		Quotations:         quotations,
		Payments:           payments,
		Handover:           hoDTO,
		Attachments:        attachments,
		Timeline:           timeline,
	}

	writeJSON(w, http.StatusOK, resp)
}

// TransitionWorkOrder handles POST /api/v1/work-orders/{id}/transitions.
// Enforces per-action RBAC permissions, optimistic concurrency (expected_version), and state machine validation.
func (h Handler) TransitionWorkOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	var req transitionWorkOrderRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	action, err := domain.ParseTransitionAction(req.Action)
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	if requiredPerm, hasPerm := requiredPermissionForAction(action); hasPerm && !id.HasPermission(requiredPerm) {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Insufficient permissions to execute this work order transition.")
		return
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	wo, err := h.Service.ExecuteTransition(r.Context(), id.ActiveOrganizationID, woID, application.TransitionInput{
		Action:               req.Action,
		ExpectedVersion:      req.ExpectedVersion,
		Reason:               req.Reason,
		Notes:                req.Notes,
		AssignedTechnicianID: req.AssignedTechnicianID,
		ActorUserID:          id.UserID,
		ActorType:            domain.ActorTypeStaff,
		IdempotencyKey:       strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	var custName string
	if cust := h.Service.GetCustomerSummary(r.Context(), id.ActiveOrganizationID, wo.CustomerID); cust != nil {
		custName = cust.FullName
	}

	writeJSON(w, http.StatusOK, toWorkOrderDTO(wo, custName))
}

func requiredPermissionForAction(action domain.Action) (authdomain.Permission, bool) {
	switch action {
	case domain.ActionStartInspection, domain.ActionMarkNotPossible:
		return authdomain.PermWorkOrdersInspect, true
	case domain.ActionIssueQuotation:
		return authdomain.PermQuotationsCreate, true
	case domain.ActionIssueRevisedQuotation:
		return authdomain.PermQuotationsRevise, true
	case domain.ActionApproveQuotation, domain.ActionRejectQuotation, domain.ActionPreApprovedAtIntake, domain.ActionContinueAgreedPrice:
		return authdomain.PermQuotationsRecordManualDecision, true
	case domain.ActionStartService, domain.ActionCompleteService:
		return authdomain.PermWorkOrdersUpdateServiceProgress, true
	case domain.ActionPrepareReturn:
		return authdomain.PermWorkOrdersReadAll, true
	case domain.ActionConfirmHandover, domain.ActionCloseOrder:
		return authdomain.PermHandoversConfirm, true
	case domain.ActionCancel:
		return authdomain.PermWorkOrdersCancel, true
	default:
		return "", false
	}
}

func requireShopIdentity(w http.ResponseWriter, r *http.Request) (authdomain.Identity, bool) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return authdomain.Identity{}, false
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return authdomain.Identity{}, false
	}
	return id, true
}

func parseLimit(raw string) int {
	limit := 25
	if trimmed := strings.TrimSpace(raw); trimmed != "" {
		if parsed, err := strconv.Atoi(trimmed); err == nil && parsed >= 1 && parsed <= 100 {
			limit = parsed
		}
	}
	return limit
}

func toServiceCategoryDTO(cat domain.ServiceCategory) serviceCategoryDTO {
	return serviceCategoryDTO{
		ID:                 cat.ID,
		Name:               cat.Name,
		Code:               cat.Code,
		Description:        nullableString(cat.Description),
		CustomFieldsSchema: cat.CustomFieldsSchema,
		IsActive:           cat.IsActive,
		CreatedAt:          cat.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:          cat.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func toWorkOrderDTO(wo domain.WorkOrder, customerName string) workOrderDTO {
	return workOrderDTO{
		ID:                   wo.ID,
		ReferenceID:          wo.ReferenceID,
		Status:               wo.Status,
		PaymentStatus:        wo.PaymentStatus,
		Version:              wo.Version,
		AgreedAmount:         moneyDTO{AmountMinor: wo.AgreedAmountMinor, Currency: wo.CurrencyCode},
		CustomerID:           wo.CustomerID,
		CustomerName:         customerName,
		CategoryID:           wo.CategoryID,
		ItemName:             wo.ItemName,
		AssignedTechnicianID: nullableString(wo.AssignedTechnicianID),
		PromisedOn:           nullableString(wo.PromisedOn),
		CreatedAt:            wo.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:            wo.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// technicianDTO names the technician, or returns nil when nobody is assigned.
func technicianDTO(wo domain.WorkOrder) any {
	if wo.AssignedTechnicianID == "" || wo.AssignedTechnicianName == "" {
		return nil
	}
	return map[string]string{"user_id": wo.AssignedTechnicianID, "full_name": wo.AssignedTechnicianName}
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
}

func writeWorkOrderError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrWorkOrderNotFound):
		writeError(w, r, http.StatusNotFound, "WORK_ORDER_NOT_FOUND", "Work order was not found.")
	case errors.Is(err, domain.ErrQuotationNotFound):
		writeError(w, r, http.StatusNotFound, "QUOTATION_NOT_FOUND", "Quotation was not found.")
	case errors.Is(err, domain.ErrServiceCategoryNotFound):
		writeError(w, r, http.StatusNotFound, "SERVICE_CATEGORY_NOT_FOUND", "Service category was not found.")
	case errors.Is(err, domain.ErrMediaAssetNotFound):
		writeError(w, r, http.StatusNotFound, "ATTACHMENT_NOT_FOUND", "Attachment was not found.")
	case errors.Is(err, domain.ErrMediaAssetForbidden):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", err.Error())
	case errors.Is(err, domain.ErrMediaStorageUnavailable):
		writeError(w, r, http.StatusServiceUnavailable, "MEDIA_STORAGE_UNAVAILABLE", "Media storage provider is temporarily unavailable.")
	case errors.Is(err, domain.ErrVersionConflict):
		writeError(w, r, http.StatusConflict, "VERSION_CONFLICT", "Work order has been modified by another request; refresh and retry.")
	case errors.Is(err, domain.ErrQuotationNotDecidable):
		writeError(w, r, http.StatusConflict, "QUOTATION_NOT_DECIDABLE", err.Error())
	case errors.Is(err, domain.ErrHandoverAlreadyRecorded):
		writeError(w, r, http.StatusConflict, "HANDOVER_ALREADY_RECORDED", err.Error())
	case errors.Is(err, domain.ErrPromisedDateLocked):
		writeError(w, r, http.StatusConflict, "PROMISED_DATE_LOCKED", "The work on this order is finished, so the date can no longer be changed.")
	case errors.Is(err, domain.ErrInvalidTransition):
		writeError(w, r, http.StatusConflict, "INVALID_TRANSITION", err.Error())
	case errors.Is(err, domain.ErrDuplicateCategoryCode):
		writeError(w, r, http.StatusConflict, "CATEGORY_CODE_EXISTS", "A service category with this code already exists.")
	case errors.Is(err, domain.ErrInvalidAction),
		errors.Is(err, domain.ErrInvalidWorkOrder),
		errors.Is(err, domain.ErrInvalidServiceCategory),
		errors.Is(err, domain.ErrInvalidInspection),
		errors.Is(err, domain.ErrInvalidQuotation),
		errors.Is(err, domain.ErrInvalidHandover),
		errors.Is(err, domain.ErrInvalidMediaAsset):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	case errors.Is(err, domain.ErrSubscriptionReadOnly):
		writeError(w, r, http.StatusForbidden, "SUBSCRIPTION_READ_ONLY", "Organization subscription does not permit write operations.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected work order error occurred.")
	}
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":       code,
			"message":    msg,
			"request_id": r.Header.Get("X-Request-ID"),
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
