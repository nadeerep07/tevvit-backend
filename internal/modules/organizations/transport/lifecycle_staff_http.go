package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	"github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
)

// ---------------------------------------------------------------------------
// Platform Organization Lifecycle & Detail Workspace DTOs / Handlers
// ---------------------------------------------------------------------------

type staffMemberDTO struct {
	UserID             string  `json:"user_id"`
	Email              string  `json:"email"`
	FullName           string  `json:"full_name"`
	Phone              *string `json:"phone,omitempty"`
	RoleKey            string  `json:"role_key"`
	Status             string  `json:"status"`
	IsActive           bool    `json:"is_active"`
	MustChangePassword bool    `json:"must_change_password"`
	CreatedAt          string  `json:"created_at"`
	UpdatedAt          string  `json:"updated_at"`
}

type auditLogDTO struct {
	ID                   string         `json:"id"`
	ActorUserID          string         `json:"actor_user_id,omitempty"`
	ActorEmail           string         `json:"actor_email,omitempty"`
	ActorAudience        string         `json:"actor_audience,omitempty"`
	Action               string         `json:"action"`
	TargetOrganizationID string         `json:"target_organization_id,omitempty"`
	TargetResourceType   string         `json:"target_resource_type,omitempty"`
	TargetResourceID     string         `json:"target_resource_id,omitempty"`
	Reason               string         `json:"reason,omitempty"`
	Before               map[string]any `json:"before,omitempty"`
	After                map[string]any `json:"after,omitempty"`
	RequestID            string         `json:"request_id,omitempty"`
	Result               string         `json:"result"`
	CreatedAt            string         `json:"created_at"`
}

type updatePlatformOrganizationRequest struct {
	BusinessName    *string `json:"business_name"`
	TradeName       *string `json:"trade_name"`
	ContactPhone    *string `json:"contact_phone"`
	ContactEmail    *string `json:"contact_email"`
	CountryCode     *string `json:"country_code"`
	Currency        *string `json:"currency"`
	DefaultCurrency *string `json:"default_currency"`
	Locale          *string `json:"locale"`
	Timezone        *string `json:"timezone"`
	ReferencePrefix *string `json:"reference_prefix"`
	PrimaryColor    *string `json:"primary_color"`
	SecondaryColor  *string `json:"secondary_color"`
	AccentColor     *string `json:"accent_color"`
	LogoURL         *string `json:"logo_url"`
	WhatsAppEnabled *bool   `json:"whatsapp_enabled"`
}

type suspendOrganizationRequest struct {
	Reason string `json:"reason"`
}

type resetOwnerPasswordRequest struct {
	TemporaryPassword string `json:"temporary_password,omitempty"`
}

type resetStaffPasswordRequest struct {
	TemporaryPassword string `json:"temporary_password,omitempty"`
}

// GetPlatformOrganizationDetail handles GET /api/v1/platform/organizations/{id}.
func (h Handler) GetPlatformOrganizationDetail(w http.ResponseWriter, r *http.Request) {
	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Organization ID is required.")
		return
	}

	ws, err := h.Service.GetOrganizationDetail(r.Context(), orgID)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	org := ws.Organization
	var suspendedAt *string
	if org.SuspendedAt != nil {
		s := org.SuspendedAt.UTC().Format(time.RFC3339)
		suspendedAt = &s
	}
	var archivedAt *string
	if org.ArchivedAt != nil {
		s := org.ArchivedAt.UTC().Format(time.RFC3339)
		archivedAt = &s
	}
	var schemaVer *int
	if org.SchemaVersion > 0 {
		v := org.SchemaVersion
		schemaVer = &v
	}

	var ownerDTO *staffMemberDTO
	if ws.Owner != nil {
		d := toStaffMemberDTO(*ws.Owner)
		ownerDTO = &d
	}

	staffList := make([]staffMemberDTO, 0, len(ws.Staff))
	for _, s := range ws.Staff {
		staffList = append(staffList, toStaffMemberDTO(s))
	}

	var activeSub map[string]any
	if ws.ActiveSubscription != nil {
		ag := ws.ActiveSubscription
		activeSub = map[string]any{
			"id":                            ag.ID,
			"version":                       ag.Version,
			"plan_name":                     ag.PlanName,
			"status":                        ag.Status,
			"billing_interval":              ag.BillingInterval,
			"recurring_price_minor":         ag.RecurringPriceMinor,
			"setup_fee_minor":               ag.SetupFeeMinor,
			"currency":                      ag.CurrencyCode,
			"max_staff_users":               ag.MaxStaffUsers,
			"max_branches":                  ag.MaxBranches,
			"max_storage_mb":                ag.MaxStorageMB,
			"max_whatsapp_messages_monthly": ag.MaxWhatsAppMessagesMonthly,
			"effective_from":                ag.EffectiveFrom.UTC().Format(time.RFC3339),
			"current_period_end":            ag.CurrentPeriodEnd.UTC().Format(time.RFC3339),
		}
	}

	var limits map[string]any
	if ws.Entitlements != nil {
		limits = map[string]any{
			"max_staff_users":               ws.Entitlements.MaxStaffUsers,
			"max_branches":                  ws.Entitlements.MaxBranches,
			"max_storage_mb":                ws.Entitlements.MaxStorageMB,
			"max_whatsapp_messages_monthly": ws.Entitlements.MaxWhatsAppMessagesMonthly,
			"read_only_mode":                ws.Entitlements.ReadOnlyMode,
		}
	}

	auditList := make([]auditLogDTO, 0, len(ws.RecentAuditLogs))
	for _, a := range ws.RecentAuditLogs {
		auditList = append(auditList, auditLogDTO{
			ID:                   a.ID,
			ActorUserID:          a.ActorUserID,
			ActorEmail:           a.ActorEmail,
			ActorAudience:        a.ActorAudience,
			Action:               a.Action,
			TargetOrganizationID: a.TargetOrganizationID,
			TargetResourceType:   a.TargetResourceType,
			TargetResourceID:     a.TargetResourceID,
			Reason:               a.Reason,
			Before:               a.BeforeJSON,
			After:                a.AfterJSON,
			RequestID:            a.RequestID,
			Result:               a.Result,
			CreatedAt:            a.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"organization": map[string]any{
			"id":                  org.ID,
			"slug":                org.Slug,
			"business_name":       org.BusinessName,
			"trade_name":          nullableString(org.TradeName),
			"business_category":   org.BusinessCategory,
			"contact_phone":       nullableString(org.ContactPhone),
			"contact_email":       nullableString(org.ContactEmail),
			"status":              org.Status,
			"suspended_at":        suspendedAt,
			"suspended_reason":    nullableString(org.SuspendedReason),
			"archived_at":         archivedAt,
			"provisioning_status": org.ProvisioningStatus,
			"schema_version":      schemaVer,
			"country_code":        org.CountryCode,
			"currency":            org.CurrencyCode,
			"timezone":            org.Timezone,
			"locale":              org.Locale,
			"reference_prefix":    org.RefPrefix,
			"whatsapp_enabled":    org.WhatsAppEnabled,
			"owner_email":         org.OwnerEmail,
			"branding": map[string]any{
				"primary_color":   org.Branding.PrimaryColor,
				"secondary_color": org.Branding.SecondaryColor,
				"accent_color":    nullableString(org.Branding.AccentColor),
				"logo_url":        nullableString(org.Branding.LogoURL),
				"config_version":  org.Branding.BrandingVersion,
			},
			"created_at": org.CreatedAt.UTC().Format(time.RFC3339),
			"updated_at": org.UpdatedAt.UTC().Format(time.RFC3339),
		},
		"owner":               ownerDTO,
		"staff":               staffList,
		"limits":              limits,
		"active_subscription": activeSub,
		"provisioning": map[string]any{
			"status":         org.ProvisioningStatus,
			"schema_version": schemaVer,
			"schema_name":    org.SchemaName,
		},
		"recent_audit_logs": auditList,
	})
}

// UpdatePlatformOrganization handles PATCH /api/v1/platform/organizations/{id}.
func (h Handler) UpdatePlatformOrganization(w http.ResponseWriter, r *http.Request) {
	actor := actorFromRequest(r)
	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Organization ID is required.")
		return
	}

	var req updatePlatformOrganizationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	currency := req.Currency
	if currency == nil && req.DefaultCurrency != nil {
		currency = req.DefaultCurrency
	}

	updated, err := h.Service.UpdatePlatformOrganization(r.Context(), orgID, application.UpdatePlatformOrgInput{
		BusinessName:    req.BusinessName,
		TradeName:       req.TradeName,
		ContactPhone:    req.ContactPhone,
		ContactEmail:    req.ContactEmail,
		CountryCode:     req.CountryCode,
		CurrencyCode:    currency,
		Locale:          req.Locale,
		Timezone:        req.Timezone,
		RefPrefix:       req.ReferencePrefix,
		PrimaryColor:    req.PrimaryColor,
		SecondaryColor:  req.SecondaryColor,
		AccentColor:     req.AccentColor,
		LogoURL:         req.LogoURL,
		WhatsAppEnabled: req.WhatsAppEnabled,
	}, actor)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toPlatformOrgResponse(application.PlatformOrganizationItem{Organization: updated}))
}

// SuspendPlatformOrganization handles POST /api/v1/platform/organizations/{id}/suspend.
func (h Handler) SuspendPlatformOrganization(w http.ResponseWriter, r *http.Request) {
	actor := actorFromRequest(r)
	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Organization ID is required.")
		return
	}

	var req suspendOrganizationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	updated, err := h.Service.SuspendOrganization(r.Context(), orgID, req.Reason, actor)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	var suspendedAt *string
	if updated.SuspendedAt != nil {
		s := updated.SuspendedAt.UTC().Format(time.RFC3339)
		suspendedAt = &s
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":               updated.ID,
		"status":           updated.Status,
		"suspended_at":     suspendedAt,
		"suspended_reason": updated.SuspendedReason,
		"updated_at":       updated.UpdatedAt.UTC().Format(time.RFC3339),
	})
}

// ReactivatePlatformOrganization handles POST /api/v1/platform/organizations/{id}/reactivate.
func (h Handler) ReactivatePlatformOrganization(w http.ResponseWriter, r *http.Request) {
	actor := actorFromRequest(r)
	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Organization ID is required.")
		return
	}

	updated, err := h.Service.ReactivateOrganization(r.Context(), orgID, actor)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":               updated.ID,
		"status":           updated.Status,
		"suspended_at":     nil,
		"suspended_reason": nil,
		"updated_at":       updated.UpdatedAt.UTC().Format(time.RFC3339),
	})
}

// RetryPlatformOrganizationProvisioning handles POST /api/v1/platform/organizations/{id}/retry-provisioning.
func (h Handler) RetryPlatformOrganizationProvisioning(w http.ResponseWriter, r *http.Request) {
	actor := actorFromRequest(r)
	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Organization ID is required.")
		return
	}

	updated, err := h.Service.RetryProvisioning(r.Context(), orgID, actor)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toPlatformOrgResponse(application.PlatformOrganizationItem{Organization: updated}))
}

// ResetPlatformOrganizationOwnerPassword handles POST /api/v1/platform/organizations/{id}/reset-owner-password.
func (h Handler) ResetPlatformOrganizationOwnerPassword(w http.ResponseWriter, r *http.Request) {
	actor := actorFromRequest(r)
	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Organization ID is required.")
		return
	}

	var req resetOwnerPasswordRequest
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
			return
		}
	}

	res, err := h.Service.ResetOwnerPassword(r.Context(), orgID, req.TemporaryPassword, actor)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"owner_user_id":        res.OwnerUserID,
		"owner_email":          res.OwnerEmail,
		"temporary_password":   res.TemporaryPassword,
		"must_change_password": res.MustChangePassword,
	})
}

// ---------------------------------------------------------------------------
// Tenant Organization Staff Management Handlers (/api/v1/organization/staff)
// ---------------------------------------------------------------------------

type createStaffRequest struct {
	Email    string `json:"email"`
	FullName string `json:"full_name"`
	Phone    string `json:"phone,omitempty"`
	RoleKey  string `json:"role_key"`
	Password string `json:"password,omitempty"`
}

type updateStaffRequest struct {
	FullName *string `json:"full_name"`
	RoleKey  *string `json:"role_key"`
}

func requireOwnerOrManager(w http.ResponseWriter, r *http.Request) (authdomain.Identity, bool) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return authdomain.Identity{}, false
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return authdomain.Identity{}, false
	}
	if id.Role != authdomain.RoleOwner && id.Role != authdomain.RoleManager {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Owner or Manager role is required to manage organization staff.")
		return authdomain.Identity{}, false
	}
	return id, true
}

// ListOrganizationStaff handles GET /api/v1/organization/staff.
func (h Handler) ListOrganizationStaff(w http.ResponseWriter, r *http.Request) {
	id, ok := requireOwnerOrManager(w, r)
	if !ok {
		return
	}

	staff, err := h.Service.ListOrganizationStaff(r.Context(), id.ActiveOrganizationID)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	items := make([]staffMemberDTO, 0, len(staff))
	for _, s := range staff {
		items = append(items, toStaffMemberDTO(s))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
	})
}

// CreateOrganizationStaff handles POST /api/v1/organization/staff.
func (h Handler) CreateOrganizationStaff(w http.ResponseWriter, r *http.Request) {
	id, ok := requireOwnerOrManager(w, r)
	if !ok {
		return
	}

	var req createStaffRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	res, err := h.Service.CreateOrganizationStaff(r.Context(), id.ActiveOrganizationID, application.CreateOrganizationStaffInput{
		Email:    req.Email,
		FullName: req.FullName,
		Phone:    req.Phone,
		RoleKey:  req.RoleKey,
		Password: req.Password,
	})
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	dto := toStaffMemberDTO(res.Staff)
	payload := map[string]any{
		"user_id":              dto.UserID,
		"email":                dto.Email,
		"full_name":            dto.FullName,
		"phone":                dto.Phone,
		"role_key":             dto.RoleKey,
		"status":               dto.Status,
		"is_active":            dto.IsActive,
		"must_change_password": dto.MustChangePassword,
		"created_at":           dto.CreatedAt,
		"updated_at":           dto.UpdatedAt,
	}
	if res.TemporaryPassword != "" {
		payload["temporary_password"] = res.TemporaryPassword
	}

	writeJSON(w, http.StatusCreated, payload)
}

// UpdateOrganizationStaff handles PATCH /api/v1/organization/staff/{user_id}.
func (h Handler) UpdateOrganizationStaff(w http.ResponseWriter, r *http.Request) {
	id, ok := requireOwnerOrManager(w, r)
	if !ok {
		return
	}

	targetUserID := strings.TrimSpace(r.PathValue("user_id"))
	if targetUserID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "user_id is required.")
		return
	}

	var req updateStaffRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	updated, err := h.Service.UpdateOrganizationStaff(r.Context(), id.ActiveOrganizationID, string(id.Role), targetUserID, application.UpdateStaffRecordInput{
		FullName: req.FullName,
		RoleKey:  req.RoleKey,
	}, actorFromRequest(r))
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toStaffMemberDTO(updated))
}

// DeactivateOrganizationStaff handles POST /api/v1/organization/staff/{user_id}/deactivate.
func (h Handler) DeactivateOrganizationStaff(w http.ResponseWriter, r *http.Request) {
	id, ok := requireOwnerOrManager(w, r)
	if !ok {
		return
	}

	targetUserID := strings.TrimSpace(r.PathValue("user_id"))
	if targetUserID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "user_id is required.")
		return
	}

	updated, err := h.Service.DeactivateOrganizationStaff(r.Context(), id.ActiveOrganizationID, id.UserID, string(id.Role), targetUserID)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toStaffMemberDTO(updated))
}

// ReactivateOrganizationStaff handles POST /api/v1/organization/staff/{user_id}/reactivate.
func (h Handler) ReactivateOrganizationStaff(w http.ResponseWriter, r *http.Request) {
	id, ok := requireOwnerOrManager(w, r)
	if !ok {
		return
	}

	targetUserID := strings.TrimSpace(r.PathValue("user_id"))
	if targetUserID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "user_id is required.")
		return
	}

	updated, err := h.Service.ReactivateOrganizationStaff(r.Context(), id.ActiveOrganizationID, targetUserID)
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toStaffMemberDTO(updated))
}

// ResetOrganizationStaffPassword handles POST /api/v1/organization/staff/{user_id}/reset-password.
func (h Handler) ResetOrganizationStaffPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := requireOwnerOrManager(w, r)
	if !ok {
		return
	}

	targetUserID := strings.TrimSpace(r.PathValue("user_id"))
	if targetUserID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "user_id is required.")
		return
	}

	var req resetStaffPasswordRequest
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
			return
		}
	}

	res, err := h.Service.ResetStaffPassword(r.Context(), id.ActiveOrganizationID, string(id.Role), targetUserID, req.TemporaryPassword, actorFromRequest(r))
	if err != nil {
		writeOrgError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":              res.UserID,
		"email":                res.Email,
		"temporary_password":   res.TemporaryPassword,
		"must_change_password": res.MustChangePassword,
	})
}

func toStaffMemberDTO(s domain.StaffMember) staffMemberDTO {
	return staffMemberDTO{
		UserID:             s.UserID,
		Email:              s.Email,
		FullName:           s.FullName,
		Phone:              nullableString(s.Phone),
		RoleKey:            strings.ToUpper(strings.TrimSpace(s.RoleKey)),
		Status:             strings.ToUpper(strings.TrimSpace(s.Status)),
		IsActive:           s.IsActive,
		MustChangePassword: s.MustChangePassword,
		CreatedAt:          s.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:          s.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func actorFromRequest(r *http.Request) application.ActorContext {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		return application.ActorContext{
			RequestID: r.Header.Get("X-Request-ID"),
		}
	}
	return application.ActorContext{
		UserID:    id.UserID,
		Audience:  string(id.Audience),
		RequestID: r.Header.Get("X-Request-ID"),
	}
}
