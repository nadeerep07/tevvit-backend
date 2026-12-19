// Package transport serves the owner's reports.
package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/reports/application"
)

// Handler serves reports; a nil Service answers 503.
type Handler struct {
	Service *application.Service
}

// Sales handles GET /api/v1/organization/reports/sales?from=&to=&include=payments.
func (h Handler) Sales(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.organization(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	rep, err := h.Service.Sales(r.Context(), orgID, q.Get("from"), q.Get("to"), q.Get("include") == "payments")
	respond(w, r, rep, err)
}

// NeedsAttention handles GET /api/v1/organization/reports/needs-attention.
func (h Handler) NeedsAttention(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.organization(w, r)
	if !ok {
		return
	}
	rep, err := h.Service.NeedsAttention(r.Context(), orgID)
	respond(w, r, rep, err)
}

func (h Handler) organization(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return "", false
	}
	orgID := strings.TrimSpace(id.ActiveOrganizationID)
	if orgID == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return "", false
	}
	if h.Service == nil {
		writeError(w, r, http.StatusServiceUnavailable, "UNAVAILABLE", "Reports are not available on this server.")
		return "", false
	}
	return orgID, true
}

func respond(w http.ResponseWriter, r *http.Request, body any, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, body)
	case errors.Is(err, application.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", strings.TrimPrefix(err.Error(), "invalid input: "))
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "The report could not be loaded.")
	}
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"code": code, "message": msg, "request_id": r.Header.Get("X-Request-ID"),
	}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
