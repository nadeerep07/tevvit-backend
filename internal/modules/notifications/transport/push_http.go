package transport

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/webpush"
)

// PushHandler lets staff turn phone alerts on and off for the device in their hand.
type PushHandler struct {
	Push *application.StaffPush
}

type pushSubscriptionRequest struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	Test bool `json:"test"`
	// AllDevices removes every device of this user (used with "sign out other devices").
	AllDevices bool `json:"all_devices"`
}

// Config handles GET /api/v1/organization/push. public_key is empty when alerts are not set up.
func (h PushHandler) Config(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireShopIdentity(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": h.Push.PublicKey()})
}

// Subscribe handles POST /api/v1/organization/push-subscriptions.
func (h PushHandler) Subscribe(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	var req pushSubscriptionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	sub := webpush.Subscription{Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth}
	err := h.Push.Subscribe(r.Context(), id.ActiveOrganizationID, id.UserID, sub, req.Test)
	switch {
	case errors.Is(err, application.ErrPushUnavailable):
		writeError(w, r, http.StatusServiceUnavailable, "PUSH_UNAVAILABLE", "Phone alerts are not available yet.")
	case errors.Is(err, webpush.ErrInvalidSubscription):
		writeError(w, r, http.StatusBadRequest, "INVALID_PUSH_SUBSCRIPTION", "This browser is not supported for phone alerts.")
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Could not turn on alerts.")
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"enabled": true})
	}
}

// Unsubscribe handles POST /api/v1/organization/push-subscriptions/remove.
func (h PushHandler) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	var req pushSubscriptionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	if err := h.Push.Unsubscribe(r.Context(), id.UserID, req.Endpoint, req.AllDevices); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Could not turn off alerts.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": false})
}
