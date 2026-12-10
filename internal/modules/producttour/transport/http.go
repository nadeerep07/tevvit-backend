package transport

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/tevvit/tevvit-backend/internal/modules/producttour/application"
	"github.com/tevvit/tevvit-backend/internal/modules/producttour/domain"
)

// IdentityResolver extracts the authenticated user and active organization from request context.
// Wired to the authoritative JWT/session auth middleware in T-202.
type IdentityResolver func(r *http.Request) (orgID string, userID string, ok bool)

// Handler exposes GET /api/v1/product-tours/progress and PUT /api/v1/product-tours/{tourId}/progress.
type Handler struct {
	Service         *application.Service
	ResolveIdentity IdentityResolver
}

type upsertRequest struct {
	AppID               string        `json:"app_id"`
	TourVersion         int           `json:"tour_version"`
	Status              domain.Status `json:"status"`
	LastCompletedStepID string        `json:"last_completed_step_id"`
}

func (h Handler) GetProgress(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := h.resolve(r)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	appID := r.URL.Query().Get("app_id")
	items, err := h.Service.ListProgress(r.Context(), orgID, userID, appID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h Handler) PutProgress(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := h.resolve(r)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	tourID := r.PathValue("tourId")
	var req upsertRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	saved, err := h.Service.UpsertProgress(r.Context(), domain.UpsertInput{
		UserID:              userID,
		OrganizationID:      orgID,
		AppID:               req.AppID,
		TourID:              tourID,
		TourVersion:         req.TourVersion,
		Status:              req.Status,
		LastCompletedStepID: req.LastCompletedStepID,
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, saved)
}

func (h Handler) resolve(r *http.Request) (string, string, bool) {
	if h.ResolveIdentity == nil {
		return "", "", false
	}
	return h.ResolveIdentity(r)
}

func writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidAppID),
		errors.Is(err, domain.ErrInvalidTourID),
		errors.Is(err, domain.ErrInvalidVersion),
		errors.Is(err, domain.ErrInvalidStatus):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to persist product tour progress.")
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
