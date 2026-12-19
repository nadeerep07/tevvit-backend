package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/payments/application"
	"github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
)

// Handler exposes tenant-scoped payment recording HTTP endpoints aligned with OpenAPI v1.1.0.
type Handler struct {
	Service *application.Service
}

type moneyDTO struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type recordPaymentRequest struct {
	Amount       *moneyDTO            `json:"amount"`
	AmountMinor  int64                `json:"amount_minor"`
	CurrencyCode string               `json:"currency_code"`
	Method       domain.PaymentMethod `json:"method"`
	Reference    string               `json:"reference"`
	Notes        string               `json:"notes"`
	PaidAt       string               `json:"paid_at"`
}

type paymentDTO struct {
	ID             string               `json:"id"`
	WorkOrderID    string               `json:"work_order_id"`
	Amount         moneyDTO             `json:"amount"`
	AmountMinor    int64                `json:"amount_minor"`
	CurrencyCode   string               `json:"currency_code"`
	Method         domain.PaymentMethod `json:"method"`
	Reference      *string              `json:"reference"`
	Notes          *string              `json:"notes"`
	RecordedBy     string               `json:"recorded_by"`
	RecordedByName *string              `json:"recorded_by_name"`
	RecordedAt     string               `json:"recorded_at"`
}

// RecordPayment handles POST /api/v1/work-orders/{id}/payments.
func (h Handler) RecordPayment(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idemKey == "" {
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", "Idempotency-Key header is required.")
		return
	}

	var req recordPaymentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	amountMinor := req.AmountMinor
	currency := req.CurrencyCode
	if req.Amount != nil {
		amountMinor = req.Amount.AmountMinor
		if req.Amount.Currency != "" {
			currency = req.Amount.Currency
		}
	}

	var paidAt *time.Time
	if raw := strings.TrimSpace(req.PaidAt); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_TIMESTAMP", "paid_at must be valid RFC3339.")
			return
		}
		t := parsed.UTC()
		paidAt = &t
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	payment, err := h.Service.RecordPayment(r.Context(), id.ActiveOrganizationID, woID, application.RecordPaymentInput{
		AmountMinor:    amountMinor,
		CurrencyCode:   currency,
		Method:         req.Method,
		Reference:      req.Reference,
		Notes:          req.Notes,
		PaidAt:         paidAt,
		ActorUserID:    id.UserID,
		IdempotencyKey: idemKey,
	})
	if err != nil {
		writePaymentError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, paymentDTO{
		ID:             payment.ID,
		WorkOrderID:    payment.WorkOrderID,
		Amount:         moneyDTO{AmountMinor: payment.AmountMinor, Currency: payment.CurrencyCode},
		AmountMinor:    payment.AmountMinor,
		CurrencyCode:   payment.CurrencyCode,
		Method:         payment.Method,
		Reference:      nullableString(payment.Reference),
		Notes:          nullableString(payment.Notes),
		RecordedBy:     payment.RecordedBy,
		RecordedByName: nullableString(payment.RecordedByName),
		RecordedAt:     payment.RecordedAt.UTC().Format(time.RFC3339),
	})
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
}

func writePaymentError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrWorkOrderNotFound):
		writeError(w, r, http.StatusNotFound, "WORK_ORDER_NOT_FOUND", "Work order was not found.")
	case errors.Is(err, domain.ErrMissingIdempotencyKey):
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", err.Error())
	case errors.Is(err, domain.ErrInvalidPayment), errors.Is(err, domain.ErrCurrencyMismatch):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	case errors.Is(err, domain.ErrIdempotencyKeyReused):
		writeError(w, r, http.StatusConflict, "PAYMENT_ALREADY_RECORDED", "The earlier payment was already recorded, with a different amount or method. Check the recorded payments before adding another one.")
	case errors.Is(err, domain.ErrSubscriptionReadOnly):
		writeError(w, r, http.StatusForbidden, "SUBSCRIPTION_READ_ONLY", "Organization subscription does not permit write operations.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected payment error occurred.")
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
