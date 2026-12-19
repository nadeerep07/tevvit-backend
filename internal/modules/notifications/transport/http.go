package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	"github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
)

// Handler exposes tenant-scoped notification feed & retry HTTP endpoints.
type Handler struct {
	Service *application.Service
}

type notificationDTO struct {
	ID                   string  `json:"id"`
	EventType            string  `json:"event_type"`
	Channel              string  `json:"channel"`
	WorkOrderID          *string `json:"work_order_id"`
	WorkOrderReferenceID *string `json:"work_order_reference_id"`
	RecipientE164        string  `json:"recipient_e164"`
	Status               string  `json:"status"`
	AttemptCount         int     `json:"attempt_count"`
	LastError            *string `json:"last_error"`
	NextAttemptAt        string  `json:"next_attempt_at"`
	CreatedAt            string  `json:"created_at"`
	UpdatedAt            string  `json:"updated_at"`
}

func toNotificationDTO(item domain.NotificationFeedItem) notificationDTO {
	return notificationDTO{
		ID:                   item.ID,
		EventType:            item.EventType,
		Channel:              item.Channel,
		WorkOrderID:          nullableString(item.WorkOrderID),
		WorkOrderReferenceID: nullableString(item.WorkOrderReferenceID),
		RecipientE164:        item.RecipientE164,
		Status:               item.Status,
		AttemptCount:         item.AttemptCount,
		LastError:            nullableString(item.LastError),
		NextAttemptAt:        item.NextAttemptAt.UTC().Format(time.RFC3339),
		CreatedAt:            item.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:            item.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// ListNotifications handles GET /api/v1/organization/notifications.
func (h Handler) ListNotifications(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}

	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 100 {
			limit = n
		}
	}

	res, err := h.Service.ListNotifications(r.Context(), id.ActiveOrganizationID, q.Get("status"), limit)
	if err != nil {
		writeNotificationError(w, r, err)
		return
	}

	items := make([]notificationDTO, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, toNotificationDTO(it))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":        items,
		"failed_count": res.FailedCount,
		"total":        res.Total,
	})
}

// RetryNotification handles POST /api/v1/organization/notifications/{id}/retry.
func (h Handler) RetryNotification(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	notifID := strings.TrimSpace(r.PathValue("id"))
	if notifID == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Notification ID is required.")
		return
	}

	updated, err := h.Service.RetryNotification(r.Context(), id.ActiveOrganizationID, notifID)
	if err != nil {
		writeNotificationError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, toNotificationDTO(updated))
}

// DismissNotification handles POST /api/v1/organization/notifications/{id}/dismiss.
func (h Handler) DismissNotification(w http.ResponseWriter, r *http.Request) {
	h.dismiss(w, r, strings.TrimSpace(r.PathValue("id")))
}

// DismissFailedNotifications handles POST /api/v1/organization/notifications/dismiss-failed.
func (h Handler) DismissFailedNotifications(w http.ResponseWriter, r *http.Request) {
	h.dismiss(w, r, "")
}

func (h Handler) dismiss(w http.ResponseWriter, r *http.Request, notificationID string) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	n, err := h.Service.DismissFailed(r.Context(), id.ActiveOrganizationID, notificationID, id.UserID)
	if err != nil {
		writeNotificationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"dismissed": n})
}

func requireShopIdentity(w http.ResponseWriter, r *http.Request) (authdomain.Identity, bool) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return authdomain.Identity{}, false
	}
	if strings.TrimSpace(id.ActiveOrganizationID) == "" {
		writeError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return authdomain.Identity{}, false
	}
	return id, true
}

func writeNotificationError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrNotificationNotFound):
		writeError(w, r, http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "Notification job was not found.")
	case errors.Is(err, domain.ErrNotificationNotRetryable):
		writeError(w, r, http.StatusConflict, "NOTIFICATION_NOT_RETRYABLE", "Notification job cannot be retried in its current state.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected notification error occurred.")
	}
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := s
	return &v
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
