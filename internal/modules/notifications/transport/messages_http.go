package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	"github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
)

func writeMessageError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidMessageSettings):
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", strings.TrimPrefix(err.Error(), "invalid message settings: "))
	case errors.Is(err, domain.ErrMessageNotFound):
		writeError(w, r, http.StatusNotFound, "MESSAGE_NOT_FOUND", "Message not found.")
	case errors.Is(err, domain.ErrMessageNotAwaitingReview):
		writeError(w, r, http.StatusConflict, "MESSAGE_ALREADY_HANDLED", "This message was already sent or skipped, or the order has changed since. Refresh to see the latest.")
	case errors.Is(err, domain.ErrMessagesUnavailable):
		writeError(w, r, http.StatusServiceUnavailable, "MESSAGES_UNAVAILABLE", "Customer messages are not available.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected message error occurred.")
	}
}

func (h Handler) settingsResponse(w http.ResponseWriter, settings []application.MessageSetting) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":            settings,
		"auto_send_available": h.Service.AutoSendAvailable(),
		"max_extra_note":      application.MaxExtraNoteLength,
		"styles":              application.MessageStyles,
		"template_previews":   h.Service.TemplatePreviews(),
	})
}

// GetMessageSettings handles GET /api/v1/organization/message-settings.
func (h Handler) GetMessageSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	settings, err := h.Service.GetMessageSettings(r.Context(), id.ActiveOrganizationID)
	if err != nil {
		writeMessageError(w, r, err)
		return
	}
	h.settingsResponse(w, settings)
}

// SaveMessageSettings handles PUT /api/v1/organization/message-settings.
func (h Handler) SaveMessageSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	var req struct {
		Settings []application.MessageSetting `json:"settings"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil || len(req.Settings) == 0 {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request must include settings.")
		return
	}
	settings, err := h.Service.SaveMessageSettings(r.Context(), id.ActiveOrganizationID, req.Settings, id.UserID)
	if err != nil {
		writeMessageError(w, r, err)
		return
	}
	h.settingsResponse(w, settings)
}

// ListMessages handles GET /api/v1/organization/messages?status=AWAITING_REVIEW&work_order_id=…
func (h Handler) ListMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, err := h.Service.ListCustomerMessages(r.Context(), id.ActiveOrganizationID, application.MessageFilter{
		WorkOrderID: q.Get("work_order_id"), Status: q.Get("status"), Limit: limit,
	})
	if err != nil {
		writeMessageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "auto_send_available": h.Service.AutoSendAvailable()})
}

// PrepareMessage handles POST /api/v1/organization/messages/{id}/prepare: final text and wa.me link.
func (h Handler) PrepareMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	res, err := h.Service.PrepareMessage(r.Context(), id.ActiveOrganizationID, r.PathValue("id"), id.UserID)
	if err != nil {
		writeMessageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// SendMessage handles POST /api/v1/organization/messages/{id}/send {text?}.
func (h Handler) SendMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	var req struct {
		Text string `json:"text"`
		// Via is "automatic" (approved wording through WhatsApp Business) or "phone".
		Via string `json:"via"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
			return
		}
	}
	res, err := h.Service.SendCustomerMessage(r.Context(), id.ActiveOrganizationID, r.PathValue("id"), req.Text, req.Via, id.UserID)
	if err != nil {
		writeMessageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// SkipMessage handles POST /api/v1/organization/messages/{id}/skip.
func (h Handler) SkipMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	m, err := h.Service.SkipCustomerMessage(r.Context(), id.ActiveOrganizationID, r.PathValue("id"), id.UserID)
	if err != nil {
		writeMessageError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": m})
}
