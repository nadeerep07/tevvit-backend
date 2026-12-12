package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	"github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

// forbiddenBrandingFields lists platform-controlled commercial, entitlement, and tenancy fields
// that Shop Owners are strictly prohibited from mutating via PATCH /api/v1/organization.
var forbiddenBrandingFields = map[string]struct{}{
	"subscription":                  {},
	"subscription_status":           {},
	"entitlements":                  {},
	"usage_limits":                  {},
	"features":                      {},
	"enabled_modules":               {},
	"price":                         {},
	"recurring_price_minor":         {},
	"setup_fee_minor":               {},
	"max_staff_users":               {},
	"max_branches":                  {},
	"max_storage_mb":                {},
	"max_whatsapp_messages_monthly": {},
	"plan_name":                     {},
	"billing_cycle":                 {},
	"billing_interval":              {},
	"status":                        {},
	"provisioning_status":           {},
	"schema_name":                   {},
	"schema_version":                {},
	"read_only_mode":                {},
	"currency":                      {},
	"currency_code":                 {},
	"country_code":                  {},
	"slug":                          {},
}

// Handler exposes tenant organization, dynamic branding, and platform onboarding HTTP endpoints
// aligned with contracts/openapi/openapi.v1.yaml (v1.1.0).
type Handler struct {
	Service *application.Service
}

type organizationSummaryDTO struct {
	OrganizationID string                    `json:"organization_id"`
	Slug           string                    `json:"slug"`
	BusinessName   string                    `json:"business_name"`
	Status         domain.OrganizationStatus `json:"status"`
	RoleKey        string                    `json:"role_key"`
	LogoURL        *string                   `json:"logo_url"`
	PrimaryColor   string                    `json:"primary_color"`
	Currency       string                    `json:"currency"`
	Timezone       string                    `json:"timezone"`
}

type organizationBrandingDTO struct {
	OrganizationID  string  `json:"organization_id"`
	Slug            string  `json:"slug"`
	BusinessName    string  `json:"business_name"`
	LogoURL         *string `json:"logo_url"`
	PrimaryColor    string  `json:"primary_color"`
	SecondaryColor  string  `json:"secondary_color"`
	AccentColor     *string `json:"accent_color"`
	CountryCode     string  `json:"country_code"`
	Currency        string  `json:"currency"`
	Timezone        string  `json:"timezone"`
	Locale          string  `json:"locale"`
	ReferencePrefix string  `json:"reference_prefix"`
	WhatsAppEnabled bool    `json:"whatsapp_enabled"`
	ConfigVersion   int     `json:"config_version"`
	UpdatedAt       string  `json:"updated_at"`
}

type updateOrganizationBrandingRequest struct {
	BusinessName          *string `json:"business_name"`
	LogoURL               *string `json:"logo_url"`
	LogoS3Key             *string `json:"logo_s3_key"`
	PrimaryColor          *string `json:"primary_color"`
	SecondaryColor        *string `json:"secondary_color"`
	AccentColor           *string `json:"accent_color"`
	Timezone              *string `json:"timezone"`
	Locale                *string `json:"locale"`
	ReferencePrefix       *string `json:"reference_prefix"`
	ExpectedConfigVersion *int    `json:"expected_config_version"`
}

type moneyDTO struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type initialSubscriptionRequest struct {
	PlanName       string                       `json:"plan_name"`
	Status         domain.OrganizationStatus    `json:"-"`
	SubStatus      subdomain.SubscriptionStatus `json:"status,omitempty"`
	BillingCycle   subdomain.BillingInterval    `json:"billing_cycle"`
	Price          *moneyDTO                    `json:"price"`
	SetupFeeMinor  int64                        `json:"setup_fee_minor,omitempty"`
	StartsAt       string                       `json:"starts_at"`
	EndsAt         string                       `json:"ends_at"`
	GracePeriodDay *int                         `json:"grace_period_days,omitempty"`
	CustomTerms    string                       `json:"custom_terms,omitempty"`
	Entitlements   map[string]bool              `json:"entitlements,omitempty"`
	EnabledModules []string                     `json:"enabled_modules,omitempty"`
	UsageLimits    map[string]int64             `json:"usage_limits,omitempty"`
	Notes          string                       `json:"notes,omitempty"`
}

type onboardOrganizationRequest struct {
	BusinessName        string                      `json:"business_name"`
	BusinessCategory    string                      `json:"business_category,omitempty"`
	Slug                string                      `json:"slug"`
	CountryCode         string                      `json:"country_code"`
	Currency            string                      `json:"currency"`
	Timezone            string                      `json:"timezone"`
	Locale              string                      `json:"locale,omitempty"`
	ReferencePrefix     string                      `json:"reference_prefix,omitempty"`
	OwnerEmail          string                      `json:"owner_email"`
	OwnerFullName       string                      `json:"owner_full_name"`
	OwnerPhone          string                      `json:"owner_phone,omitempty"`
	OwnerPassword       string                      `json:"owner_password,omitempty"`
	PrimaryColor        string                      `json:"primary_color,omitempty"`
	SecondaryColor      string                      `json:"secondary_color,omitempty"`
	AccentColor         string                      `json:"accent_color,omitempty"`
	InitialSubscription *initialSubscriptionRequest `json:"initial_subscription,omitempty"`
}

type platformOrganizationResponse struct {
	ID                       string                        `json:"id"`
	Slug                     string                        `json:"slug"`
	BusinessName             string                        `json:"business_name"`
	Status                   domain.OrganizationStatus     `json:"status"`
	ProvisioningStatus       domain.ProvisioningStatus     `json:"provisioning_status"`
	SchemaVersion            *int                          `json:"schema_version"`
	CountryCode              string                        `json:"country_code"`
	Currency                 string                        `json:"currency"`
	Timezone                 string                        `json:"timezone"`
	Locale                   string                        `json:"locale"`
	ReferencePrefix          string                        `json:"reference_prefix"`
	OwnerEmail               string                        `json:"owner_email"`
	ActiveSubscriptionStatus *subdomain.SubscriptionStatus `json:"active_subscription_status"`
	CreatedAt                string                        `json:"created_at"`
	UpdatedAt                string                        `json:"updated_at"`
}

type cursorPageMeta struct {
	Limit      int     `json:"limit"`
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

// ListUserOrganizations handles GET /api/v1/organizations (shop audience).
func (h Handler) ListUserOrganizations(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	summaries, err := h.Service.ListUserOrganizations(r.Context(), id.UserID, id.ActiveOrganizationID, string(id.Role))
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	items := make([]organizationSummaryDTO, 0, len(summaries))
	for _, s := range summaries {
		items = append(items, organizationSummaryDTO{
			OrganizationID: s.Organization.ID,
			Slug:           s.Organization.Slug,
			BusinessName:   s.Organization.BusinessName,
			Status:         s.Organization.Status,
			RoleKey:        strings.ToLower(s.RoleKey),
			LogoURL:        nullableString(s.Organization.Branding.LogoURL),
			PrimaryColor:   s.Organization.Branding.PrimaryColor,
			Currency:       s.Organization.CurrencyCode,
			Timezone:       s.Organization.Timezone,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GetOrganization handles GET /api/v1/organization (shop audience).
func (h Handler) GetOrganization(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	org, err := h.Service.GetOrganizationBranding(r.Context(), id.ActiveOrganizationID)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toBrandingDTO(org))
}

// UpdateOrganizationBranding handles PATCH /api/v1/organization (shop audience + OWNER/branding:manage).
// Explicitly rejects any attempt to modify negotiated subscription pricing, limits, or platform entitlements.
func (h Handler) UpdateOrganizationBranding(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32*1024))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Unable to read request body.")
		return
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &rawMap); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	for key := range rawMap {
		if _, forbidden := forbiddenBrandingFields[strings.ToLower(strings.TrimSpace(key))]; forbidden {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN_FIELD_MUTATION",
				"Shop users cannot modify platform-controlled commercial, pricing, limit, or entitlement fields.")
			return
		}
	}

	var req updateOrganizationBrandingRequest
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Request contains unsupported or malformed fields.")
		return
	}

	expectedVer := req.ExpectedConfigVersion
	if expectedVer == nil {
		if ifMatch := strings.TrimSpace(strings.Trim(r.Header.Get("If-Match"), `"`)); ifMatch != "" {
			if v, err := strconv.Atoi(ifMatch); err == nil && v > 0 {
				expectedVer = &v
			}
		}
	}

	updated, err := h.Service.UpdateOrganizationBranding(r.Context(), id.ActiveOrganizationID, application.UpdateBrandingInput{
		BusinessName:          req.BusinessName,
		LogoURL:               req.LogoURL,
		LogoS3Key:             req.LogoS3Key,
		PrimaryColor:          req.PrimaryColor,
		SecondaryColor:        req.SecondaryColor,
		AccentColor:           req.AccentColor,
		Timezone:              req.Timezone,
		Locale:                req.Locale,
		RefPrefix:             req.ReferencePrefix,
		ExpectedConfigVersion: expectedVer,
	})
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toBrandingDTO(updated))
}

// ListPlatformOrganizations handles GET /api/v1/platform/organizations (platform_admin audience).
func (h Handler) ListPlatformOrganizations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 25
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed >= 1 && parsed <= 100 {
			limit = parsed
		}
	}

	items, err := h.Service.ListPlatformOrganizations(r.Context(), application.ListFilter{
		Status:             domain.OrganizationStatus(strings.TrimSpace(q.Get("status"))),
		ProvisioningStatus: domain.ProvisioningStatus(strings.TrimSpace(q.Get("provisioning_status"))),
		Query:              strings.TrimSpace(q.Get("q")),
		Limit:              limit,
	})
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	out := make([]platformOrganizationResponse, 0, len(items))
	for _, item := range items {
		out = append(out, toPlatformOrgResponse(item))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": out,
		"page": cursorPageMeta{
			Limit:      limit,
			NextCursor: nil,
			HasMore:    false,
		},
	})
}

// OnboardPlatformOrganization handles POST /api/v1/platform/organizations (platform_admin audience).
func (h Handler) OnboardPlatformOrganization(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	var req onboardOrganizationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	var initSub *subapp.CreateAgreementInput
	if req.InitialSubscription != nil {
		subReq := req.InitialSubscription
		if subReq.Price == nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_AGREEMENT", "initial_subscription.price is required.")
			return
		}
		startsAt, err := time.Parse(time.RFC3339, strings.TrimSpace(subReq.StartsAt))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_TIMESTAMP", "initial_subscription.starts_at must be RFC3339.")
			return
		}
		endsAt, err := time.Parse(time.RFC3339, strings.TrimSpace(subReq.EndsAt))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_TIMESTAMP", "initial_subscription.ends_at must be RFC3339.")
			return
		}
		graceDays := 7
		if subReq.GracePeriodDay != nil {
			graceDays = *subReq.GracePeriodDay
		}
		initSub = &subapp.CreateAgreementInput{
			PlanName:                   subReq.PlanName,
			Status:                     subReq.SubStatus,
			BillingInterval:            subReq.BillingCycle,
			RecurringPriceMinor:        subReq.Price.AmountMinor,
			SetupFeeMinor:              subReq.SetupFeeMinor,
			CurrencyCode:               subReq.Price.Currency,
			MaxStaffUsers:              extractLimit(subReq.UsageLimits, "max_staff_users", "max_active_staff"),
			MaxBranches:                extractLimit(subReq.UsageLimits, "max_branches"),
			MaxStorageMB:               extractLimit(subReq.UsageLimits, "max_storage_mb"),
			MaxWhatsAppMessagesMonthly: extractLimit(subReq.UsageLimits, "max_whatsapp_messages_monthly"),
			EnabledModules:             subReq.EnabledModules,
			FeatureFlags:               subReq.Entitlements,
			GracePeriodDays:            graceDays,
			EffectiveFrom:              startsAt,
			CurrentPeriodEnd:           endsAt,
			CustomTerms:                subReq.CustomTerms,
			InternalNotes:              subReq.Notes,
			CreatedBy:                  id.UserID,
		}
	}

	res, err := h.Service.OnboardOrganization(r.Context(), application.OnboardInput{
		BusinessName:        req.BusinessName,
		BusinessCategory:    req.BusinessCategory,
		Slug:                req.Slug,
		CountryCode:         req.CountryCode,
		CurrencyCode:        req.Currency,
		Timezone:            req.Timezone,
		Locale:              req.Locale,
		RefPrefix:           req.ReferencePrefix,
		OwnerEmail:          req.OwnerEmail,
		OwnerFullName:       req.OwnerFullName,
		OwnerPhone:          req.OwnerPhone,
		OwnerPassword:       req.OwnerPassword,
		PrimaryColor:        req.PrimaryColor,
		SecondaryColor:      req.SecondaryColor,
		AccentColor:         req.AccentColor,
		InitialSubscription: initSub,
		ActorUserID:         id.UserID,
	})
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toPlatformOrgResponse(res))
}

func toBrandingDTO(org domain.Organization) organizationBrandingDTO {
	return organizationBrandingDTO{
		OrganizationID:  org.ID,
		Slug:            org.Slug,
		BusinessName:    org.BusinessName,
		LogoURL:         nullableString(org.Branding.LogoURL),
		PrimaryColor:    org.Branding.PrimaryColor,
		SecondaryColor:  org.Branding.SecondaryColor,
		AccentColor:     nullableString(org.Branding.AccentColor),
		CountryCode:     org.CountryCode,
		Currency:        org.CurrencyCode,
		Timezone:        org.Timezone,
		Locale:          org.Locale,
		ReferencePrefix: org.RefPrefix,
		WhatsAppEnabled: org.WhatsAppEnabled,
		ConfigVersion:   org.Branding.BrandingVersion,
		UpdatedAt:       org.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func toPlatformOrgResponse(item application.PlatformOrganizationItem) platformOrganizationResponse {
	org := item.Organization
	var schemaVer *int
	if org.SchemaVersion > 0 {
		v := org.SchemaVersion
		schemaVer = &v
	}
	return platformOrganizationResponse{
		ID:                       org.ID,
		Slug:                     org.Slug,
		BusinessName:             org.BusinessName,
		Status:                   org.Status,
		ProvisioningStatus:       org.ProvisioningStatus,
		SchemaVersion:            schemaVer,
		CountryCode:              org.CountryCode,
		Currency:                 org.CurrencyCode,
		Timezone:                 org.Timezone,
		Locale:                   org.Locale,
		ReferencePrefix:          org.RefPrefix,
		OwnerEmail:               org.OwnerEmail,
		ActiveSubscriptionStatus: item.ActiveSubscriptionStatus,
		CreatedAt:                org.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:                org.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func extractLimit(m map[string]int64, keys ...string) int64 {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return 0
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
}

func writeOrgError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrOrganizationNotFound):
		writeError(w, r, http.StatusNotFound, "ORGANIZATION_NOT_FOUND", "Organization was not found.")
	case errors.Is(err, domain.ErrOrganizationSlugTaken):
		writeError(w, r, http.StatusConflict, "ORGANIZATION_SLUG_EXISTS", "Organization slug is already in use.")
	case errors.Is(err, domain.ErrOrganizationSuspended):
		writeError(w, r, http.StatusForbidden, "ORGANIZATION_SUSPENDED", "Organization is suspended.")
	case errors.Is(err, domain.ErrOrganizationArchived):
		writeError(w, r, http.StatusForbidden, "ORGANIZATION_ARCHIVED", "Organization is archived.")
	case errors.Is(err, domain.ErrBrandingVersionConflict):
		writeError(w, r, http.StatusConflict, "CONFIG_VERSION_CONFLICT", "Organization branding config_version does not match latest version.")
	case errors.Is(err, domain.ErrForbiddenFieldMutation):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN_FIELD_MUTATION", err.Error())
	case errors.Is(err, domain.ErrStaffLimitReached):
		writeError(w, r, http.StatusForbidden, "STAFF_LIMIT_REACHED", err.Error())
	case errors.Is(err, domain.ErrStaffForbidden):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", err.Error())
	case errors.Is(err, domain.ErrStaffNotFound):
		writeError(w, r, http.StatusNotFound, "STAFF_NOT_FOUND", "Staff member was not found.")
	case errors.Is(err, domain.ErrLastOwnerProtected):
		writeError(w, r, http.StatusConflict, "LAST_OWNER_PROTECTED", err.Error())
	case errors.Is(err, domain.ErrCannotDeactivateSelf):
		writeError(w, r, http.StatusBadRequest, "CANNOT_DEACTIVATE_SELF", err.Error())
	case errors.Is(err, domain.ErrInvalidStaffRole), errors.Is(err, domain.ErrInvalidLifecycleAction):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	case errors.Is(err, domain.ErrInvalidBranding), errors.Is(err, domain.ErrLowContrast), errors.Is(err, domain.ErrInvalidOrganization),
		errors.Is(err, subdomain.ErrInvalidAgreement), errors.Is(err, subdomain.ErrInvalidCurrency), errors.Is(err, subdomain.ErrInvalidMoney):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	case errors.Is(err, domain.ErrProvisioningFailed):
		writeError(w, r, http.StatusInternalServerError, "PROVISIONING_FAILED", "Tenant schema provisioning failed.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected organization error occurred.")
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
