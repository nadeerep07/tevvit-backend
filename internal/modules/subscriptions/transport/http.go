package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	billingapp "github.com/tevvit/tevvit-backend/internal/modules/billing/application"
	"github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	"github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

// Handler exposes subscription entitlements and platform subscription agreement endpoints
// aligned with contracts/openapi/openapi.v1.yaml (v1.1.0).
type Handler struct {
	Service   *application.Service
	Billing   *billingapp.Service
	OrgExists func(ctx context.Context, orgID string) bool
}

type moneyDTO struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type usageLimitDTO struct {
	LimitKey string `json:"limit_key"`
	MaxValue *int64 `json:"max_value"`
	Used     int64  `json:"used"`
}

type entitlementsResponse struct {
	OrganizationID     string                    `json:"organization_id"`
	PlanName           string                    `json:"plan_name,omitempty"`
	SubscriptionStatus domain.SubscriptionStatus `json:"subscription_status"`
	ReadOnlyMode       bool                      `json:"read_only_mode"`
	StartsAt           *string                   `json:"starts_at"`
	EndsAt             *string                   `json:"ends_at"`
	GraceEndsAt        *string                   `json:"grace_ends_at"`
	Features           map[string]bool           `json:"features"`
	UsageLimits        []usageLimitDTO           `json:"usage_limits"`
}

type createSubscriptionAgreementRequest struct {
	PlanName       string                    `json:"plan_name"`
	Status         domain.SubscriptionStatus `json:"status,omitempty"`
	BillingCycle   domain.BillingInterval    `json:"billing_cycle"`
	Price          *moneyDTO                 `json:"price"`
	SetupFeeMinor  int64                     `json:"setup_fee_minor,omitempty"`
	StartsAt       string                    `json:"starts_at"`
	EndsAt         string                    `json:"ends_at"`
	GracePeriodDay *int                      `json:"grace_period_days,omitempty"`
	CustomTerms    string                    `json:"custom_terms,omitempty"`
	Entitlements   map[string]bool           `json:"entitlements,omitempty"`
	EnabledModules []string                  `json:"enabled_modules,omitempty"`
	UsageLimits    map[string]int64          `json:"usage_limits,omitempty"`
	Notes          string                    `json:"notes,omitempty"`
}

type subscriptionAgreementResponse struct {
	ID              string                    `json:"id"`
	OrganizationID  string                    `json:"organization_id"`
	Version         int                       `json:"version"`
	PlanName        string                    `json:"plan_name"`
	Status          domain.SubscriptionStatus `json:"status"`
	BillingCycle    domain.BillingInterval    `json:"billing_cycle"`
	Price           moneyDTO                  `json:"price"`
	SetupFeeMinor   int64                     `json:"setup_fee_minor,omitempty"`
	StartsAt        string                    `json:"starts_at"`
	EndsAt          string                    `json:"ends_at"`
	GracePeriodDays int                       `json:"grace_period_days"`
	CustomTerms     *string                   `json:"custom_terms"`
	Entitlements    map[string]bool           `json:"entitlements"`
	UsageLimits     map[string]int64          `json:"usage_limits"`
	Notes           *string                   `json:"notes"`
	CreatedBy       string                    `json:"created_by,omitempty"`
	CreatedAt       string                    `json:"created_at"`
}

type cursorPageMeta struct {
	Limit      int     `json:"limit"`
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

// GetOrganizationEntitlements handles GET /api/v1/organization/entitlements (shop audience).
func (h Handler) GetOrganizationEntitlements(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	ent, err := h.Service.ResolveEntitlements(r.Context(), id.ActiveOrganizationID)
	if err != nil {
		writeSubError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toEntitlementsResponse(ent))
}

// ListPlatformOrganizationSubscriptions handles GET /api/v1/platform/organizations/{id}/subscriptions.
func (h Handler) ListPlatformOrganizationSubscriptions(w http.ResponseWriter, r *http.Request) {
	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_ORGANIZATION_ID", "Organization ID is required.")
		return
	}
	if h.OrgExists != nil && !h.OrgExists(r.Context(), orgID) {
		writeError(w, r, http.StatusNotFound, "ORGANIZATION_NOT_FOUND", "Organization was not found.")
		return
	}

	agreements, err := h.Service.ListAgreements(r.Context(), orgID)
	if err != nil {
		writeSubError(w, r, err)
		return
	}

	items := make([]subscriptionAgreementResponse, 0, len(agreements))
	for _, ag := range agreements {
		items = append(items, toAgreementResponse(ag))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"page": cursorPageMeta{
			Limit:      25,
			NextCursor: nil,
			HasMore:    false,
		},
	})
}

// CreatePlatformOrganizationSubscription handles POST /api/v1/platform/organizations/{id}/subscriptions.
func (h Handler) CreatePlatformOrganizationSubscription(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_ORGANIZATION_ID", "Organization ID is required.")
		return
	}
	if h.OrgExists != nil && !h.OrgExists(r.Context(), orgID) {
		writeError(w, r, http.StatusNotFound, "ORGANIZATION_NOT_FOUND", "Organization was not found.")
		return
	}

	var req createSubscriptionAgreementRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024))
	if err := dec.Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	if req.Price == nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_AGREEMENT", "Field 'price' with amount_minor and currency is required.")
		return
	}

	startsAt, err := time.Parse(time.RFC3339, strings.TrimSpace(req.StartsAt))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_TIMESTAMP", "Field 'starts_at' must be RFC3339 date-time.")
		return
	}
	endsAt, err := time.Parse(time.RFC3339, strings.TrimSpace(req.EndsAt))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_TIMESTAMP", "Field 'ends_at' must be RFC3339 date-time.")
		return
	}

	graceDays := 7
	if req.GracePeriodDay != nil {
		graceDays = *req.GracePeriodDay
	}

	ag, err := h.Service.CreateAgreement(r.Context(), application.CreateAgreementInput{
		OrganizationID:             orgID,
		PlanName:                   req.PlanName,
		Status:                     req.Status,
		BillingInterval:            req.BillingCycle,
		RecurringPriceMinor:        req.Price.AmountMinor,
		SetupFeeMinor:              req.SetupFeeMinor,
		CurrencyCode:               req.Price.Currency,
		MaxStaffUsers:              extractUsageLimit(req.UsageLimits, "max_staff_users", "max_active_staff"),
		MaxBranches:                extractUsageLimit(req.UsageLimits, "max_branches"),
		MaxStorageMB:               extractUsageLimit(req.UsageLimits, "max_storage_mb"),
		MaxWhatsAppMessagesMonthly: extractUsageLimit(req.UsageLimits, "max_whatsapp_messages_monthly"),
		EnabledModules:             req.EnabledModules,
		FeatureFlags:               req.Entitlements,
		GracePeriodDays:            graceDays,
		EffectiveFrom:              startsAt,
		CurrentPeriodEnd:           endsAt,
		CustomTerms:                req.CustomTerms,
		InternalNotes:              req.Notes,
		CreatedBy:                  id.UserID,
		IdempotencyKey:             strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeSubError(w, r, err)
		return
	}
	if ag.SetupFeeMinor > 0 {
		if h.Billing == nil {
			writeError(w, r, http.StatusServiceUnavailable, "BILLING_UNAVAILABLE", "Billing service is unavailable; the agreement was saved and setup invoice can be retried.")
			return
		}
		if _, err := h.Billing.IssueSetupFee(r.Context(), ag, nil, ag.ID, id.UserID); err != nil {
			writeSubError(w, r, fmt.Errorf("create setup invoice: %w", err))
			return
		}
	}

	writeJSON(w, http.StatusCreated, toAgreementResponse(ag))
}

func extractUsageLimit(limits map[string]int64, keys ...string) int64 {
	for _, k := range keys {
		if v, ok := limits[k]; ok {
			return v
		}
	}
	return 0
}

func toEntitlementsResponse(ent domain.Entitlements) entitlementsResponse {
	limits := make([]usageLimitDTO, 0, len(ent.UsageLimits))
	for _, l := range ent.UsageLimits {
		limits = append(limits, usageLimitDTO{
			LimitKey: l.LimitKey,
			MaxValue: l.MaxValue,
			Used:     l.Used,
		})
	}
	features := ent.Features
	if features == nil {
		features = map[string]bool{}
	}
	return entitlementsResponse{
		OrganizationID:     ent.OrganizationID,
		PlanName:           ent.PlanName,
		SubscriptionStatus: ent.Status,
		ReadOnlyMode:       ent.ReadOnlyMode,
		StartsAt:           formatTimePtr(ent.StartsAt),
		EndsAt:             formatTimePtr(ent.EndsAt),
		GraceEndsAt:        formatTimePtr(ent.GraceEndsAt),
		Features:           features,
		UsageLimits:        limits,
	}
}

func toAgreementResponse(ag domain.SubscriptionAgreement) subscriptionAgreementResponse {
	var customTerms *string
	if ag.CustomTerms != "" {
		v := ag.CustomTerms
		customTerms = &v
	}
	var notes *string
	if ag.InternalNotes != "" {
		v := ag.InternalNotes
		notes = &v
	}

	entitlements := ag.FeatureFlags
	if entitlements == nil {
		entitlements = map[string]bool{}
	}

	return subscriptionAgreementResponse{
		ID:             ag.ID,
		OrganizationID: ag.OrganizationID,
		Version:        ag.Version,
		PlanName:       ag.PlanName,
		Status:         ag.Status,
		BillingCycle:   ag.BillingInterval,
		Price: moneyDTO{
			AmountMinor: ag.RecurringPriceMinor,
			Currency:    ag.CurrencyCode,
		},
		SetupFeeMinor:   ag.SetupFeeMinor,
		StartsAt:        ag.EffectiveFrom.UTC().Format(time.RFC3339),
		EndsAt:          ag.CurrentPeriodEnd.UTC().Format(time.RFC3339),
		GracePeriodDays: ag.GracePeriodDays,
		CustomTerms:     customTerms,
		Entitlements:    entitlements,
		UsageLimits: map[string]int64{
			"max_staff_users":               ag.MaxStaffUsers,
			"max_branches":                  ag.MaxBranches,
			"max_storage_mb":                ag.MaxStorageMB,
			"max_whatsapp_messages_monthly": ag.MaxWhatsAppMessagesMonthly,
		},
		Notes:     notes,
		CreatedBy: ag.CreatedBy,
		CreatedAt: ag.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func writeSubError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrAgreementNotFound):
		writeError(w, r, http.StatusNotFound, "SUBSCRIPTION_NOT_FOUND", "No subscription agreement found for organization.")
	case errors.Is(err, domain.ErrInvalidCurrency):
		writeError(w, r, http.StatusBadRequest, "INVALID_CURRENCY", err.Error())
	case errors.Is(err, domain.ErrInvalidMoney):
		writeError(w, r, http.StatusBadRequest, "INVALID_MONEY", err.Error())
	case errors.Is(err, domain.ErrInvalidAgreement):
		writeError(w, r, http.StatusBadRequest, "INVALID_AGREEMENT", err.Error())
	case errors.Is(err, domain.ErrSubscriptionReadOnly):
		writeError(w, r, http.StatusForbidden, "SUBSCRIPTION_EXPIRED", "Subscription is expired; organization is in read-only mode.")
	case errors.Is(err, domain.ErrSubscriptionSuspended):
		writeError(w, r, http.StatusForbidden, "ORGANIZATION_SUSPENDED", "Organization subscription is suspended.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected subscription error occurred.")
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
