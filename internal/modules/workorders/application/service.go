package application

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

const (
	workOrderEntityType     = "WORK_ORDER"
	defaultReferencePrefix  = "WO"
	defaultReferencePadding = 6
	defaultCurrencyCode     = "AED"
)

// EntitlementsChecker verifies whether an organization's subscription allows write operations.
type EntitlementsChecker interface {
	CheckWriteAllowed(ctx context.Context, organizationID string) error
}

// ReferenceConfig carries an organization's reference ID format and default ISO 4217 currency.
type ReferenceConfig struct {
	Format       tenant.ReferenceFormat
	CurrencyCode string
}

// OrganizationConfigReader reads reference ID formatting and currency settings for an organization.
type OrganizationConfigReader interface {
	GetReferenceConfig(ctx context.Context, organizationID string) (ReferenceConfig, error)
}

// CustomerSummary is a lightweight cross-module customer projection for WorkOrder detail responses.
type CustomerSummary struct {
	ID              string
	FullName        string
	Phone           string
	WhatsAppConsent bool
}

// CustomerReader validates and enriches tenant customer references without coupling to customers' repository.
type CustomerReader interface {
	GetCustomerSummary(ctx context.Context, organizationID, customerID string) (*CustomerSummary, error)
}

// CreateServiceCategoryInput contains fields for creating a tenant service category.
type CreateServiceCategoryInput struct {
	Name               string
	Code               string
	Description        string
	CustomFieldsSchema map[string]any
	IsActive           *bool
	IdempotencyKey     string
}

// UpdateServiceCategoryInput contains partial updates for an existing service category.
type UpdateServiceCategoryInput struct {
	Name               *string
	Code               *string
	Description        *string
	CustomFieldsSchema map[string]any
	HasCustomFields    bool
	IsActive           *bool
}

// CreateWorkOrderInput contains intake fields for creating a new work order.
type CreateWorkOrderInput struct {
	CustomerID           string
	CategoryID           string
	ItemName             string
	Brand                string
	Model                string
	SerialNumber         string
	ReportedIssue        string
	Notes                string
	WhatsAppMode         domain.WhatsAppMode
	AssignedTechnicianID string
	CustomFields         map[string]any
	PromisedOn           string
	ActorUserID          string
	ActorName            string
	IdempotencyKey       string
}

// TransitionInput specifies an explicit state machine transition command with optimistic concurrency.
type TransitionInput struct {
	Action               string
	ExpectedVersion      int
	Reason               string
	Notes                string
	AssignedTechnicianID string
	ActorUserID          string
	ActorName            string
	ActorType            domain.ActorType
	IdempotencyKey       string
}

// WorkOrderDetail combines a WorkOrder aggregate with enriched tenant-scoped customer, category,
// inspections, quotations, payments, and handover summaries.
type WorkOrderDetail struct {
	WorkOrder   domain.WorkOrder
	Customer    *CustomerSummary
	Category    *domain.ServiceCategory
	Inspections []domain.Inspection
	Quotations  []domain.Quotation
	Payments    []PaymentSummary
	Handover    *domain.Handover
	Attachments []AttachmentView
}

// Option configures optional collaborators on workorders.Service.
type Option func(*Service)

// WithEntitlementsChecker wires subscription write-entitlement enforcement.
func WithEntitlementsChecker(c EntitlementsChecker) Option {
	return func(s *Service) {
		if c != nil {
			s.entitlements = c
		}
	}
}

// WithOrganizationConfigReader wires organization reference ID format & currency lookup.
func WithOrganizationConfigReader(r OrganizationConfigReader) Option {
	return func(s *Service) {
		if r != nil {
			s.orgConfig = r
		}
	}
}

// WithCustomerReader wires tenant-scoped customer validation and summary enrichment.
func WithCustomerReader(r CustomerReader) Option {
	return func(s *Service) {
		if r != nil {
			s.customers = r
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

// WithPaymentReader wires cross-module payment summary lookup for WorkOrderDetail.
func WithPaymentReader(r PaymentReader) Option {
	return func(s *Service) {
		if r != nil {
			s.payments = r
		}
	}
}

// WithInspectionRepository wires a persistent InspectionRepository implementation.
func WithInspectionRepository(r InspectionRepository) Option {
	return func(s *Service) {
		if r != nil {
			s.inspections = r
		}
	}
}

// WithQuotationRepository wires a persistent QuotationRepository implementation.
func WithQuotationRepository(r QuotationRepository) Option {
	return func(s *Service) {
		if r != nil {
			s.quotations = r
		}
	}
}

// WithHandoverRepository wires a persistent HandoverRepository implementation.
func WithHandoverRepository(r HandoverRepository) Option {
	return func(s *Service) {
		if r != nil {
			s.handovers = r
		}
	}
}

// WithMediaAssetRepository wires a persistent MediaAssetRepository implementation.
func WithMediaAssetRepository(r MediaAssetRepository) Option {
	return func(s *Service) {
		if r != nil {
			s.mediaAssets = r
		}
	}
}

// WithMediaStorage wires a provider-independent MediaStoragePort.
func WithMediaStorage(m MediaStoragePort) Option {
	return func(s *Service) {
		if m != nil {
			s.mediaStorage = m
		}
	}
}

// Service orchestrates Service Categories and the authoritative Work Order lifecycle state machine.
type Service struct {
	categories   ServiceCategoryRepository
	workOrders   WorkOrderRepository
	inspections  InspectionRepository
	quotations   QuotationRepository
	handovers    HandoverRepository
	mediaAssets  MediaAssetRepository
	mediaStorage MediaStoragePort
	entitlements EntitlementsChecker
	orgConfig    OrganizationConfigReader
	customers    CustomerReader
	payments     PaymentReader
	events       WorkOrderEventNotifier
	cancelReqs   CancelRequestStore
	lateAnswers  LateAnswerStore
	staff        StaffNotifier
	now          func() time.Time
}

// SetPaymentReader configures the optional PaymentReader after service construction.
func (s *Service) SetPaymentReader(r PaymentReader) {
	if r != nil {
		s.payments = r
	}
}

// NewService constructs a workorders application service.
func NewService(categories ServiceCategoryRepository, workOrders WorkOrderRepository, opts ...Option) *Service {
	if categories == nil {
		categories = NewInMemoryServiceCategoryRepository()
	}
	if workOrders == nil {
		workOrders = NewInMemoryWorkOrderRepository()
	}
	s := &Service{
		categories:  categories,
		workOrders:  workOrders,
		inspections: NewInMemoryInspectionRepository(),
		quotations:  NewInMemoryQuotationRepository(),
		handovers:   NewInMemoryHandoverRepository(),
		mediaAssets: NewInMemoryMediaAssetRepository(),
		now:         func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// CreateServiceCategory registers a new service category scoped to organizationID.
func (s *Service) CreateServiceCategory(ctx context.Context, organizationID string, in CreateServiceCategoryInput) (domain.ServiceCategory, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return domain.ServiceCategory{}, fmt.Errorf("%w: organization_id is required", domain.ErrInvalidServiceCategory)
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.ServiceCategory{}, err
	}

	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.categories.GetByIdempotencyKey(ctx, orgID, idemKey)
		if err != nil {
			return domain.ServiceCategory{}, err
		}
		if existing != nil {
			return *existing, nil
		}
	}

	id, err := newUUIDv4()
	if err != nil {
		return domain.ServiceCategory{}, err
	}

	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	now := s.now().UTC()
	cat := domain.ServiceCategory{
		ID:                 id,
		OrganizationID:     orgID,
		Name:               strings.TrimSpace(in.Name),
		Code:               strings.ToUpper(strings.TrimSpace(in.Code)),
		Description:        strings.TrimSpace(in.Description),
		CustomFieldsSchema: in.CustomFieldsSchema,
		IsActive:           isActive,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := cat.Validate(); err != nil {
		return domain.ServiceCategory{}, err
	}

	if err := s.categories.Create(ctx, orgID, cat); err != nil {
		return domain.ServiceCategory{}, err
	}
	if idemKey != "" {
		_ = s.categories.SaveIdempotencyKey(ctx, orgID, idemKey, cat.ID)
	}
	return cat, nil
}

// UpdateServiceCategory updates an existing service category scoped to organizationID.
func (s *Service) UpdateServiceCategory(ctx context.Context, organizationID, categoryID string, in UpdateServiceCategoryInput) (domain.ServiceCategory, error) {
	orgID := strings.TrimSpace(organizationID)
	catID := strings.TrimSpace(categoryID)
	if orgID == "" || catID == "" {
		return domain.ServiceCategory{}, domain.ErrServiceCategoryNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.ServiceCategory{}, err
	}

	existing, err := s.categories.GetByID(ctx, orgID, catID)
	if err != nil {
		return domain.ServiceCategory{}, err
	}
	if existing == nil {
		return domain.ServiceCategory{}, domain.ErrServiceCategoryNotFound
	}

	updated := *existing
	if in.Name != nil {
		updated.Name = strings.TrimSpace(*in.Name)
	}
	if in.Code != nil {
		updated.Code = strings.ToUpper(strings.TrimSpace(*in.Code))
	}
	if in.Description != nil {
		updated.Description = strings.TrimSpace(*in.Description)
	}
	if in.HasCustomFields {
		updated.CustomFieldsSchema = in.CustomFieldsSchema
	}
	if in.IsActive != nil {
		updated.IsActive = *in.IsActive
	}
	updated.UpdatedAt = s.now().UTC()

	if err := updated.Validate(); err != nil {
		return domain.ServiceCategory{}, err
	}
	if err := s.categories.Update(ctx, orgID, updated); err != nil {
		return domain.ServiceCategory{}, err
	}
	return updated, nil
}

// ListServiceCategories lists service categories scoped to organizationID.
func (s *Service) ListServiceCategories(ctx context.Context, organizationID string, filter ServiceCategoryListFilter) (ServiceCategoryListResult, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return ServiceCategoryListResult{Items: []domain.ServiceCategory{}}, nil
	}
	filter.Limit = normalizeLimit(filter.Limit)
	return s.categories.List(ctx, orgID, filter)
}

// CreateWorkOrder registers a new work order in RECEIVED state with an atomic per-org reference ID.
func (s *Service) CreateWorkOrder(ctx context.Context, organizationID string, in CreateWorkOrderInput) (domain.WorkOrder, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return domain.WorkOrder{}, fmt.Errorf("%w: organization_id is required", domain.ErrInvalidWorkOrder)
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.WorkOrder{}, err
	}

	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.workOrders.GetCreateIdempotency(ctx, orgID, idemKey)
		if err != nil {
			return domain.WorkOrder{}, err
		}
		if existing != nil {
			return *existing, nil
		}
	}

	customerID := strings.TrimSpace(in.CustomerID)
	categoryID := strings.TrimSpace(in.CategoryID)
	if customerID == "" {
		return domain.WorkOrder{}, fmt.Errorf("%w: customer_id is required", domain.ErrInvalidWorkOrder)
	}
	if categoryID == "" {
		return domain.WorkOrder{}, fmt.Errorf("%w: category_id is required", domain.ErrInvalidWorkOrder)
	}

	// Verify customer belongs to the same tenant if CustomerReader is wired.
	if s.customers != nil {
		cust, err := s.customers.GetCustomerSummary(ctx, orgID, customerID)
		if err != nil {
			return domain.WorkOrder{}, err
		}
		if cust == nil {
			return domain.WorkOrder{}, fmt.Errorf("%w: customer_id %q not found in organization", domain.ErrInvalidWorkOrder, customerID)
		}
	}

	// Verify service category belongs to the same tenant.
	cat, err := s.categories.GetByID(ctx, orgID, categoryID)
	if err != nil {
		return domain.WorkOrder{}, err
	}
	if cat == nil {
		return domain.WorkOrder{}, fmt.Errorf("%w: category_id %q not found in organization", domain.ErrInvalidWorkOrder, categoryID)
	}

	waMode := in.WhatsAppMode
	if waMode == "" {
		waMode = domain.WhatsAppModeAuto
	}

	now := s.now().UTC()
	promisedOn, err := domain.NormalizePromisedDate(in.PromisedOn, now)
	if err != nil {
		return domain.WorkOrder{}, err
	}

	refCfg := s.resolveReferenceConfig(ctx, orgID)
	woID, err := newUUIDv4()
	if err != nil {
		return domain.WorkOrder{}, err
	}
	histID, err := newUUIDv4()
	if err != nil {
		return domain.WorkOrder{}, err
	}

	wo := domain.WorkOrder{
		ID:                   woID,
		OrganizationID:       orgID,
		CustomerID:           customerID,
		CategoryID:           categoryID,
		AssignedTechnicianID: strings.TrimSpace(in.AssignedTechnicianID),
		Status:               domain.StatusReceived,
		PaymentStatus:        domain.PaymentUnpaid,
		WhatsAppMode:         waMode,
		ItemName:             strings.TrimSpace(in.ItemName),
		Brand:                strings.TrimSpace(in.Brand),
		Model:                strings.TrimSpace(in.Model),
		SerialNumber:         strings.TrimSpace(in.SerialNumber),
		ReportedIssue:        strings.TrimSpace(in.ReportedIssue),
		Notes:                strings.TrimSpace(in.Notes),
		CustomFields:         in.CustomFields,
		AgreedAmountMinor:    0,
		PaidAmountMinor:      0,
		CurrencyCode:         refCfg.CurrencyCode,
		PromisedOn:           promisedOn,
		Version:              1,
		CreatedBy:            strings.TrimSpace(in.ActorUserID),
		CreatedAt:            now,
		UpdatedAt:            now,
		History: []domain.TransitionRecord{
			{
				ID:          histID,
				FromStatus:  nil,
				ToStatus:    domain.StatusReceived,
				ActorUserID: strings.TrimSpace(in.ActorUserID),
				ActorName:   strings.TrimSpace(in.ActorName),
				ActorType:   domain.ActorTypeStaff,
				Notes:       strings.TrimSpace(in.Notes),
				CreatedAt:   now,
			},
		},
	}

	err = s.InOrderTx(ctx, orgID, "", func(ctx context.Context) error {
		var err error
		if wo.ReferenceID, err = s.allocateReferenceID(ctx, orgID, refCfg.Format, now); err != nil {
			return err
		}
		if err := wo.Validate(); err != nil {
			return err
		}
		if err := s.workOrders.Create(ctx, orgID, wo); err != nil {
			return err
		}
		if idemKey != "" {
			return s.workOrders.SaveCreateIdempotency(ctx, orgID, idemKey, wo.ID)
		}
		return nil
	})
	if errors.Is(err, ErrDuplicateRequest) {
		// The same request was sent twice at once; only one order exists.
		existing, getErr := s.workOrders.GetCreateIdempotency(ctx, orgID, idemKey)
		if getErr != nil {
			return domain.WorkOrder{}, getErr
		}
		if existing != nil {
			return *existing, nil
		}
	}
	if err != nil {
		return domain.WorkOrder{}, err
	}
	s.emit(ctx, orgID, WorkOrderEvent{
		Event: EventWorkOrderReceived, WorkOrderID: wo.ID, ReferenceID: wo.ReferenceID,
		CustomerID: wo.CustomerID, ItemName: wo.ItemName, ActorUserID: strings.TrimSpace(in.ActorUserID),
		WhatsAppMode: string(wo.WhatsAppMode),
	})
	return wo, nil
}

// GetWorkOrder retrieves a work order strictly scoped to organizationID.
func (s *Service) GetWorkOrder(ctx context.Context, organizationID, workOrderID string) (domain.WorkOrder, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.WorkOrder{}, domain.ErrWorkOrderNotFound
	}
	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return domain.WorkOrder{}, err
	}
	if wo == nil {
		return domain.WorkOrder{}, domain.ErrWorkOrderNotFound
	}
	return *wo, nil
}

// GetWorkOrderDetail retrieves a work order along with its tenant-scoped customer, category,
// inspections, quotations, payments, and handover records.
func (s *Service) GetWorkOrderDetail(ctx context.Context, organizationID, workOrderID string) (WorkOrderDetail, error) {
	wo, err := s.GetWorkOrder(ctx, organizationID, workOrderID)
	if err != nil {
		return WorkOrderDetail{}, err
	}

	detail := WorkOrderDetail{
		WorkOrder:   wo,
		Inspections: []domain.Inspection{},
		Quotations:  []domain.Quotation{},
		Payments:    []PaymentSummary{},
		Attachments: []AttachmentView{},
	}
	if s.customers != nil {
		if detail.Customer, err = s.customers.GetCustomerSummary(ctx, organizationID, wo.CustomerID); err != nil {
			return WorkOrderDetail{}, fmt.Errorf("load customer of work order: %w", err)
		}
	}
	if cat, err := s.categories.GetByID(ctx, organizationID, wo.CategoryID); err == nil {
		detail.Category = cat
	}
	if ins, err := s.inspections.ListByWorkOrder(ctx, organizationID, wo.ID); err == nil {
		detail.Inspections = ins
	}
	// A missing price or payment must never look like "no price" or "not paid".
	if detail.Quotations, err = s.quotations.ListByWorkOrder(ctx, organizationID, wo.ID); err != nil {
		return WorkOrderDetail{}, fmt.Errorf("load prices of work order: %w", err)
	}
	if s.payments != nil {
		ps, err := s.payments.ListPaymentsByWorkOrder(ctx, organizationID, wo.ID)
		if err != nil {
			return WorkOrderDetail{}, fmt.Errorf("load payments of work order: %w", err)
		}
		if ps != nil {
			detail.Payments = ps
		}
	}
	if ho, err := s.handovers.GetByWorkOrder(ctx, organizationID, wo.ID); err == nil {
		detail.Handover = ho
	}
	if atts, err := s.listAttachmentViews(ctx, organizationID, wo.ID); err == nil && atts != nil {
		detail.Attachments = atts
	}
	return detail, nil
}

// ListWorkOrders lists work orders strictly scoped to organizationID.
func (s *Service) ListWorkOrders(ctx context.Context, organizationID string, filter WorkOrderListFilter) (WorkOrderListResult, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return WorkOrderListResult{Items: []domain.WorkOrder{}}, nil
	}
	filter.Limit = normalizeLimit(filter.Limit)
	return s.workOrders.List(ctx, orgID, filter)
}

// ExecuteTransition applies an explicit, server-validated Work Order state transition with optimistic concurrency.
func (s *Service) ExecuteTransition(ctx context.Context, organizationID, workOrderID string, in TransitionInput) (domain.WorkOrder, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.WorkOrder{}, domain.ErrWorkOrderNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return domain.WorkOrder{}, err
	}

	if in.ExpectedVersion < 1 {
		return domain.WorkOrder{}, fmt.Errorf("%w: expected_version must be >= 1", domain.ErrInvalidWorkOrder)
	}

	action, err := domain.ParseTransitionAction(in.Action)
	if err != nil {
		return domain.WorkOrder{}, err
	}

	var updated domain.WorkOrder
	var prevStatus domain.Status
	changed := false
	err = s.InOrderTx(ctx, orgID, woID, func(ctx context.Context) error {
		var err error
		updated, prevStatus, changed, err = s.executeTransition(ctx, orgID, woID, action, in)
		return err
	})
	if err != nil {
		return domain.WorkOrder{}, err
	}
	if changed {
		s.emitStatusChange(ctx, orgID, prevStatus, updated, strings.TrimSpace(in.ActorUserID))
	}
	return updated, nil
}

func (s *Service) executeTransition(ctx context.Context, orgID, woID string, action domain.Action, in TransitionInput) (domain.WorkOrder, domain.Status, bool, error) {
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey != "" {
		existing, err := s.workOrders.GetTransitionIdempotency(ctx, orgID, woID, idemKey)
		if err != nil {
			return domain.WorkOrder{}, "", false, err
		}
		if existing != nil {
			return *existing, "", false, nil
		}
	}

	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return domain.WorkOrder{}, "", false, err
	}
	if wo == nil {
		return domain.WorkOrder{}, "", false, domain.ErrWorkOrderNotFound
	}

	if wo.Version != in.ExpectedVersion {
		return domain.WorkOrder{}, "", false, domain.ErrVersionConflict
	}

	nextStatus, err := domain.NextStatus(wo.Status, action)
	if err != nil {
		return domain.WorkOrder{}, "", false, err
	}
	if !domain.CanTransition(wo.Status, nextStatus) {
		return domain.WorkOrder{}, "", false, domain.ErrInvalidTransition
	}

	if action == domain.ActionContinueAgreedPrice {
		agreed, err := s.hasApprovedQuotation(ctx, orgID, woID)
		if err != nil {
			return domain.WorkOrder{}, "", false, err
		}
		if !agreed {
			return domain.WorkOrder{}, "", false, fmt.Errorf("%w: the customer has not approved an earlier price", domain.ErrInvalidTransition)
		}
	}

	reason := strings.TrimSpace(in.Reason)
	if action == domain.ActionCancel && reason == "" {
		return domain.WorkOrder{}, "", false, fmt.Errorf("%w: cancellation reason is required", domain.ErrInvalidWorkOrder)
	}

	histID, err := newUUIDv4()
	if err != nil {
		return domain.WorkOrder{}, "", false, err
	}

	actorType := in.ActorType
	if actorType == "" {
		actorType = domain.ActorTypeStaff
	}

	now := s.now().UTC()
	prevStatus := wo.Status
	updated := *wo
	updated.Status = nextStatus
	updated.Version = wo.Version + 1
	updated.UpdatedAt = now
	if techID := strings.TrimSpace(in.AssignedTechnicianID); techID != "" {
		updated.AssignedTechnicianID = techID
	}
	updated.History = append(updated.History, domain.TransitionRecord{
		ID:          histID,
		FromStatus:  &prevStatus,
		ToStatus:    nextStatus,
		Action:      action,
		ActorUserID: strings.TrimSpace(in.ActorUserID),
		ActorName:   strings.TrimSpace(in.ActorName),
		ActorType:   actorType,
		Reason:      reason,
		Notes:       strings.TrimSpace(in.Notes),
		CreatedAt:   now,
	})

	if err := s.workOrders.UpdateWithVersion(ctx, orgID, updated, in.ExpectedVersion); err != nil {
		return domain.WorkOrder{}, "", false, err
	}
	if idemKey != "" {
		if err := s.workOrders.SaveTransitionIdempotency(ctx, orgID, woID, idemKey, updated); err != nil {
			return domain.WorkOrder{}, "", false, err
		}
	}
	if action == domain.ActionCancel {
		// Nobody can approve a price of a cancelled order any more.
		if _, err := s.quotations.SupersedeOpenByWorkOrder(ctx, orgID, woID); err != nil {
			return domain.WorkOrder{}, "", false, err
		}
	}
	return updated, prevStatus, true, nil
}

// hasApprovedQuotation reports whether an approved price still stands. Declining a later price
// leaves the earlier approval untouched.
func (s *Service) hasApprovedQuotation(ctx context.Context, orgID, workOrderID string) (bool, error) {
	quotations, err := s.quotations.ListByWorkOrder(ctx, orgID, workOrderID)
	if err != nil {
		return false, err
	}
	for _, q := range quotations {
		if q.Status == domain.QuotationStatusApproved {
			return true, nil
		}
	}
	return false, nil
}

// GetCustomerSummary exposes optional customer name resolution for list views.
func (s *Service) GetCustomerSummary(ctx context.Context, organizationID, customerID string) *CustomerSummary {
	if s.customers == nil {
		return nil
	}
	summary, err := s.customers.GetCustomerSummary(ctx, organizationID, customerID)
	if err != nil {
		return nil
	}
	return summary
}

func (s *Service) checkWriteAllowed(ctx context.Context, organizationID string) error {
	if s.entitlements == nil {
		return nil
	}
	return s.entitlements.CheckWriteAllowed(ctx, organizationID)
}

func (s *Service) resolveReferenceConfig(ctx context.Context, organizationID string) ReferenceConfig {
	cfg := ReferenceConfig{
		Format: tenant.ReferenceFormat{
			Prefix:      defaultReferencePrefix,
			Padding:     defaultReferencePadding,
			IncludeYear: false,
		},
		CurrencyCode: defaultCurrencyCode,
	}
	if s.orgConfig != nil {
		if orgCfg, err := s.orgConfig.GetReferenceConfig(ctx, organizationID); err == nil {
			if strings.TrimSpace(orgCfg.Format.Prefix) != "" {
				cfg.Format.Prefix = strings.ToUpper(strings.TrimSpace(orgCfg.Format.Prefix))
			}
			if orgCfg.Format.Padding >= 4 && orgCfg.Format.Padding <= 10 {
				cfg.Format.Padding = orgCfg.Format.Padding
			}
			cfg.Format.IncludeYear = orgCfg.Format.IncludeYear
			if len(strings.TrimSpace(orgCfg.CurrencyCode)) == 3 {
				cfg.CurrencyCode = strings.ToUpper(strings.TrimSpace(orgCfg.CurrencyCode))
			}
		}
	}
	return cfg
}

func (s *Service) allocateReferenceID(ctx context.Context, organizationID string, format tenant.ReferenceFormat, now time.Time) (string, error) {
	prefix := strings.TrimSpace(format.Prefix)
	if prefix == "" {
		prefix = defaultReferencePrefix
	}
	padding := format.Padding
	if padding < 4 || padding > 10 {
		padding = defaultReferencePadding
	}

	scopeKey := "DEFAULT"
	var yearPart string
	if format.IncludeYear {
		yearPart = fmt.Sprintf("%04d", now.UTC().Year())
		scopeKey = yearPart
	}

	nextVal, err := s.workOrders.NextSequence(ctx, organizationID, workOrderEntityType, scopeKey)
	if err != nil {
		return "", fmt.Errorf("allocate reference sequence: %w", err)
	}
	if format.IncludeYear {
		return fmt.Sprintf("%s-%s-%0*d", prefix, yearPart, padding, nextVal), nil
	}
	return fmt.Sprintf("%s-%0*d", prefix, padding, nextVal), nil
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
