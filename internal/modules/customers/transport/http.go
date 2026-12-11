package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/customers/application"
	"github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
)

// Handler exposes tenant-scoped Customer HTTP endpoints aligned with OpenAPI v1.1.0.
type Handler struct {
	Service *application.Service
}

type customerDTO struct {
	ID                string  `json:"id"`
	FullName          string  `json:"full_name"`
	Phone             string  `json:"phone"`
	Email             *string `json:"email"`
	WhatsAppConsent   bool    `json:"whatsapp_consent"`
	PreferredLanguage string  `json:"preferred_language"`
	Notes             *string `json:"notes"`
	CreatedAt         string  `json:"created_at"`
	UpdatedAt         string  `json:"updated_at"`
}

type cursorPageMeta struct {
	Limit      int     `json:"limit"`
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

type createCustomerRequest struct {
	FullName          string `json:"full_name"`
	Phone             string `json:"phone"`
	Email             string `json:"email"`
	WhatsAppConsent   bool   `json:"whatsapp_consent"`
	PreferredLanguage string `json:"preferred_language"`
	Notes             string `json:"notes"`
}

type updateCustomerRequest struct {
	FullName          *string `json:"full_name"`
	Phone             *string `json:"phone"`
	Email             *string `json:"email"`
	WhatsAppConsent   *bool   `json:"whatsapp_consent"`
	PreferredLanguage *string `json:"preferred_language"`
	Notes             *string `json:"notes"`
}

// ListCustomers handles GET /api/v1/customers.
func (h Handler) ListCustomers(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	q := r.URL.Query()
	limit := 25
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed >= 1 && parsed <= 100 {
			limit = parsed
		}
	}

	res, err := h.Service.ListCustomers(r.Context(), id.ActiveOrganizationID, application.ListFilter{
		Query:  strings.TrimSpace(q.Get("q")),
		Phone:  strings.TrimSpace(q.Get("phone")),
		Cursor: strings.TrimSpace(q.Get("cursor")),
		Limit:  limit,
	})
	if err != nil {
		writeCustomerError(w, r, err)
		return
	}

	items := make([]customerDTO, 0, len(res.Items))
	for _, c := range res.Items {
		items = append(items, toCustomerDTO(c))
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

// CreateCustomer handles POST /api/v1/customers.
func (h Handler) CreateCustomer(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	var req createCustomerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	customer, err := h.Service.CreateCustomer(r.Context(), id.ActiveOrganizationID, application.CreateCustomerInput{
		FullName:          req.FullName,
		PhoneE164:         req.Phone,
		Email:             req.Email,
		WhatsAppConsent:   req.WhatsAppConsent,
		PreferredLanguage: req.PreferredLanguage,
		Notes:             req.Notes,
		IdempotencyKey:    strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeCustomerError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toCustomerDTO(customer))
}

// GetCustomer handles GET /api/v1/customers/{id}.
func (h Handler) GetCustomer(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	customerID := strings.TrimSpace(r.PathValue("id"))
	customer, err := h.Service.GetCustomer(r.Context(), id.ActiveOrganizationID, customerID)
	if err != nil {
		writeCustomerError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toCustomerDTO(customer))
}

// UpdateCustomer handles PATCH /api/v1/customers/{id}.
func (h Handler) UpdateCustomer(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	var req updateCustomerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	customerID := strings.TrimSpace(r.PathValue("id"))
	customer, err := h.Service.UpdateCustomer(r.Context(), id.ActiveOrganizationID, customerID, application.UpdateCustomerInput{
		FullName:          req.FullName,
		PhoneE164:         req.Phone,
		Email:             req.Email,
		WhatsAppConsent:   req.WhatsAppConsent,
		PreferredLanguage: req.PreferredLanguage,
		Notes:             req.Notes,
	})
	if err != nil {
		writeCustomerError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toCustomerDTO(customer))
}

func toCustomerDTO(c domain.Customer) customerDTO {
	return customerDTO{
		ID:                c.ID,
		FullName:          c.FullName,
		Phone:             c.PhoneE164,
		Email:             nullableString(c.Email),
		WhatsAppConsent:   c.WhatsAppConsent,
		PreferredLanguage: c.PreferredLanguage,
		Notes:             nullableString(c.Notes),
		CreatedAt:         c.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:         c.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
}

func writeCustomerError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrCustomerNotFound):
		writeError(w, r, http.StatusNotFound, "CUSTOMER_NOT_FOUND", "Customer was not found.")
	case errors.Is(err, domain.ErrDuplicatePhone):
		writeError(w, r, http.StatusConflict, "CUSTOMER_PHONE_EXISTS", "A customer with this phone number already exists.")
	case errors.Is(err, domain.ErrInvalidPhone), errors.Is(err, domain.ErrInvalidCustomer):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	case errors.Is(err, domain.ErrSubscriptionReadOnly):
		writeError(w, r, http.StatusForbidden, "SUBSCRIPTION_READ_ONLY", "Organization subscription does not permit write operations.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected customer error occurred.")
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
