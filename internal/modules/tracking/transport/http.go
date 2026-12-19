package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/tracking/application"
	"github.com/tevvit/tevvit-backend/internal/modules/tracking/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/netiputil"
)

// Handler exposes staff-authenticated tracking link management and unauthenticated public customer portal endpoints.
type Handler struct {
	Service *application.Service
}

type moneyDTO struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type trackingLinkResponse struct {
	TokenID          string `json:"token_id"`
	TrackURL         string `json:"track_url"`
	WhatsAppShareURL string `json:"whatsapp_share_url"`
	ShareChannel     string `json:"share_channel"`
	ShareStatus      string `json:"share_status"`
	ExpiresAt        string `json:"expires_at"`
}

type publicOrgBrandingDTO struct {
	BusinessName   string  `json:"business_name"`
	PrimaryColor   string  `json:"primary_color"`
	SecondaryColor string  `json:"secondary_color"`
	AccentColor    *string `json:"accent_color,omitempty"`
	LogoURL        *string `json:"logo_url,omitempty"`
	ContactPhone   *string `json:"contact_phone,omitempty"`
	Address        *string `json:"address,omitempty"`
}

type publicMilestoneDTO struct {
	Status     string `json:"status"`
	Label      string `json:"label"`
	OccurredAt string `json:"occurred_at"`
}

type publicPriceLineDTO struct {
	Description string   `json:"description"`
	Quantity    int      `json:"quantity"`
	Total       moneyDTO `json:"total"`
}

type publicQuotationDTO struct {
	ID             string               `json:"id"`
	Version        int                  `json:"version"`
	Status         string               `json:"status"`
	TotalAmount    moneyDTO             `json:"total_amount"`
	Diagnosis      *string              `json:"diagnosis,omitempty"`
	Notes          *string              `json:"notes,omitempty"`
	Lines          []publicPriceLineDTO `json:"lines"`
	DiscountAmount *moneyDTO            `json:"discount_amount,omitempty"`
	TaxAmount      *moneyDTO            `json:"tax_amount,omitempty"`
	ExpiresAt      *string              `json:"expires_at,omitempty"`
	ApprovalNonce  string               `json:"approval_nonce"`
	CanDecide      bool                 `json:"can_decide"`
}

type publicPaymentSummaryDTO struct {
	PaymentStatus string   `json:"payment_status"`
	AgreedAmount  moneyDTO `json:"agreed_amount"`
	PaidAmount    moneyDTO `json:"paid_amount"`
	BalanceDue    moneyDTO `json:"balance_due"`
}

type publicTrackingResponse struct {
	Organization    publicOrgBrandingDTO    `json:"organization"`
	ReferenceID     string                  `json:"reference_id"`
	ItemName        string                  `json:"item_name"`
	Brand           *string                 `json:"brand,omitempty"`
	Model           *string                 `json:"model,omitempty"`
	Status          string                  `json:"status"`
	CollectionReady bool                    `json:"collection_ready"`
	CreatedAt       string                  `json:"created_at"`
	UpdatedAt       string                  `json:"updated_at"`
	Timeline        []publicMilestoneDTO    `json:"timeline"`
	ActiveQuotation *publicQuotationDTO     `json:"active_quotation"`
	PaymentSummary  publicPaymentSummaryDTO `json:"payment_summary"`
}

type publicDecisionRequest struct {
	Decision         string `json:"decision"`
	QuotationVersion int    `json:"quotation_version"`
	ApprovalNonce    string `json:"approval_nonce"`
	Reason           string `json:"reason"`
}

type publicDecisionResponse struct {
	ID          string `json:"id"`
	QuotationID string `json:"quotation_id"`
	WorkOrderID string `json:"work_order_id"`
	Decision    string `json:"decision"`
	Source      string `json:"source"`
	RespondedAt string `json:"responded_at"`
}

// CreateOrRotateTrackingLink handles POST /api/v1/work-orders/{id}/tracking-link (staff-authenticated).
func (h Handler) CreateOrRotateTrackingLink(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	res, err := h.Service.CreateOrRotateTrackingLink(r.Context(), id.ActiveOrganizationID, woID, id.UserID)
	if err != nil {
		writeTrackingError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, trackingLinkResponse{
		TokenID:          res.TokenID,
		TrackURL:         res.TrackURL,
		WhatsAppShareURL: res.WhatsAppShareURL,
		ShareChannel:     res.ShareChannel,
		ShareStatus:      res.ShareStatus,
		ExpiresAt:        res.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// RevokeTrackingLink handles DELETE /api/v1/work-orders/{id}/tracking-link (staff-authenticated).
func (h Handler) RevokeTrackingLink(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return
	}

	woID := strings.TrimSpace(r.PathValue("id"))
	if err := h.Service.RevokeTrackingLink(r.Context(), id.ActiveOrganizationID, woID); err != nil {
		writeTrackingError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetPublicTracking handles GET /api/v1/public/track/{token} (unauthenticated, uniform 404 anti-enumeration).
func (h Handler) GetPublicTracking(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	view, err := h.Service.GetPublicTrackingView(r.Context(), token)
	if err != nil {
		// Uniform 404 for invalid, expired, or revoked tokens to prevent enumeration.
		writeError(w, r, http.StatusNotFound, "TRACKING_NOT_FOUND", "Tracking link was not found or has expired.")
		return
	}

	timeline := make([]publicMilestoneDTO, 0, len(view.Timeline))
	for _, m := range view.Timeline {
		timeline = append(timeline, publicMilestoneDTO{
			Status:     m.Status,
			Label:      m.Label,
			OccurredAt: m.OccurredAt.UTC().Format(time.RFC3339),
		})
	}

	var activeQ *publicQuotationDTO
	if view.ActiveQuotation != nil {
		aq := view.ActiveQuotation
		var exp *string
		if aq.ExpiresAt != nil {
			v := aq.ExpiresAt.UTC().Format(time.RFC3339)
			exp = &v
		}
		activeQ = &publicQuotationDTO{
			ID:            aq.ID,
			Version:       aq.Version,
			Status:        aq.Status,
			TotalAmount:   moneyDTO{AmountMinor: aq.TotalMinor, Currency: aq.CurrencyCode},
			Diagnosis:     nullableString(aq.Diagnosis),
			Notes:         nullableString(aq.Notes),
			Lines:         []publicPriceLineDTO{},
			ExpiresAt:     exp,
			ApprovalNonce: aq.ApprovalNonce,
			CanDecide:     aq.CanDecide,
		}
		for _, l := range aq.Lines {
			activeQ.Lines = append(activeQ.Lines, publicPriceLineDTO{Description: l.Description, Quantity: l.Quantity, Total: moneyDTO{AmountMinor: l.TotalMinor, Currency: aq.CurrencyCode}})
		}
		if len(aq.Lines) > 0 && aq.DiscountMinor > 0 {
			activeQ.DiscountAmount = &moneyDTO{AmountMinor: aq.DiscountMinor, Currency: aq.CurrencyCode}
		}
		if len(aq.Lines) > 0 && aq.TaxMinor > 0 {
			activeQ.TaxAmount = &moneyDTO{AmountMinor: aq.TaxMinor, Currency: aq.CurrencyCode}
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, publicTrackingResponse{
		Organization: publicOrgBrandingDTO{
			BusinessName:   view.Organization.BusinessName,
			PrimaryColor:   view.Organization.PrimaryColor,
			SecondaryColor: view.Organization.SecondaryColor,
			AccentColor:    nullableString(view.Organization.AccentColor),
			LogoURL:        nullableString(view.Organization.LogoURL),
			ContactPhone:   nullableString(view.Organization.ContactPhone),
			Address:        nullableString(view.Organization.Address),
		},
		ReferenceID:     view.ReferenceID,
		ItemName:        view.ItemName,
		Brand:           nullableString(view.Brand),
		Model:           nullableString(view.Model),
		Status:          view.Status,
		CollectionReady: view.CollectionReady,
		CreatedAt:       view.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:       view.UpdatedAt.UTC().Format(time.RFC3339),
		Timeline:        timeline,
		ActiveQuotation: activeQ,
		PaymentSummary: publicPaymentSummaryDTO{
			PaymentStatus: view.PaymentSummary.PaymentStatus,
			AgreedAmount:  moneyDTO{AmountMinor: view.PaymentSummary.AgreedMinor, Currency: view.PaymentSummary.CurrencyCode},
			PaidAmount:    moneyDTO{AmountMinor: view.PaymentSummary.PaidMinor, Currency: view.PaymentSummary.CurrencyCode},
			BalanceDue:    moneyDTO{AmountMinor: view.PaymentSummary.BalanceDueMinor, Currency: view.PaymentSummary.CurrencyCode},
		},
	})
}

// SubmitPublicQuotationDecision handles POST /api/v1/public/track/{token}/quotations/{quotationId}/decision.
// Strictly POST-only; validates opaque token, quotation_version, and version-bound approval_nonce.
func (h Handler) SubmitPublicQuotationDecision(w http.ResponseWriter, r *http.Request) {
	var req publicDecisionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	token := strings.TrimSpace(r.PathValue("token"))
	quotationID := strings.TrimSpace(r.PathValue("quotationId"))

	res, err := h.Service.SubmitPublicQuotationDecision(r.Context(), token, quotationID, application.PublicDecisionInput{
		Decision:         req.Decision,
		QuotationVersion: req.QuotationVersion,
		ApprovalNonce:    req.ApprovalNonce,
		Reason:           req.Reason,
		IdempotencyKey:   strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		writeTrackingError(w, r, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, publicDecisionResponse{
		ID:          res.RecordID,
		QuotationID: res.QuotationID,
		WorkOrderID: res.WorkOrderID,
		Decision:    res.Decision,
		Source:      res.Source,
		RespondedAt: res.RespondedAt.UTC().Format(time.RFC3339),
	})
}

// PublicRateLimiter enforces memory-bounded per-IP fixed-window rate limiting on unauthenticated
// /api/v1/public/track/* endpoints, resolving client IPs via trusted-proxy-aware netiputil.ClientIP.
type PublicRateLimiter struct {
	mu              sync.Mutex
	maxReq          int
	maxKeys         int
	window          time.Duration
	trustedPrefixes []netip.Prefix
	lastSweep       time.Time
	buckets         map[string]*rateBucket
}

type rateBucket struct {
	count   int
	resetAt time.Time
}

// NewPublicRateLimiter constructs a per-IP rate limiter for public tracking routes.
// Optionally accepts trusted proxy IP/CIDR entries; empty means trust NO proxy.
func NewPublicRateLimiter(maxReq int, window time.Duration, trustedProxies ...string) *PublicRateLimiter {
	if maxReq <= 0 {
		maxReq = 60
	}
	if window <= 0 {
		window = time.Minute
	}
	prefixes, err := netiputil.ParseTrustedProxies(trustedProxies)
	if err != nil {
		prefixes = nil
	}
	return &PublicRateLimiter{
		maxReq:          maxReq,
		maxKeys:         10000,
		window:          window,
		trustedPrefixes: prefixes,
		buckets:         make(map[string]*rateBucket),
	}
}

// Middleware wraps an http.Handler with per-IP rate limiting.
func (rl *PublicRateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := netiputil.ClientIP(r, rl.trustedPrefixes)
		now := time.Now().UTC()

		rl.mu.Lock()
		if rl.lastSweep.IsZero() {
			rl.lastSweep = now
		} else if now.Sub(rl.lastSweep) >= rl.window {
			for k, b := range rl.buckets {
				if now.After(b.resetAt) {
					delete(rl.buckets, k)
				}
			}
			rl.lastSweep = now
		}
		b, ok := rl.buckets[ip]
		if !ok || now.After(b.resetAt) {
			if !ok && len(rl.buckets) >= rl.maxKeys {
				for k, bucket := range rl.buckets {
					if now.After(bucket.resetAt) {
						delete(rl.buckets, k)
					}
				}
				if len(rl.buckets) >= rl.maxKeys {
					toEvict := rl.maxKeys / 10
					if toEvict < 1 {
						toEvict = 1
					}
					for k := range rl.buckets {
						delete(rl.buckets, k)
						toEvict--
						if toEvict <= 0 {
							break
						}
					}
				}
			}
			b = &rateBucket{count: 0, resetAt: now.Add(rl.window)}
			rl.buckets[ip] = b
		}
		b.count++
		exceeded := b.count > rl.maxReq
		rl.mu.Unlock()

		if exceeded {
			writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "Too many requests; please try again shortly.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
}

func writeTrackingError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrTokenNotFound):
		writeError(w, r, http.StatusNotFound, "TRACKING_NOT_FOUND", "Tracking link was not found or has expired.")
	case errors.Is(err, domain.ErrWorkOrderNotFound):
		writeError(w, r, http.StatusNotFound, "WORK_ORDER_NOT_FOUND", "Work order was not found.")
	case errors.Is(err, domain.ErrQuotationConflict):
		writeError(w, r, http.StatusConflict, "QUOTATION_CONFLICT", err.Error())
	case errors.Is(err, domain.ErrInvalidDecision):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected tracking error occurred.")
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
