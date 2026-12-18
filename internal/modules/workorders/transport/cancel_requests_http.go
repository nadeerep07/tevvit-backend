package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

func writeCancelRequestError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, application.ErrCancelRequestNotFound):
		writeError(w, r, http.StatusNotFound, "CANCEL_REQUEST_NOT_FOUND", "There is no open cancel request for this order.")
	case errors.Is(err, application.ErrCancelNotPossible):
		writeError(w, r, http.StatusConflict, "CANCEL_NOT_POSSIBLE", "Work has started, so this order can no longer be cancelled.")
	case errors.Is(err, application.ErrCancelRequestsUnavailable):
		writeError(w, r, http.StatusServiceUnavailable, "CANCEL_REQUESTS_UNAVAILABLE", "Cancel requests are not available.")
	default:
		writeWorkOrderError(w, r, err)
	}
}

// ListCancelRequests handles GET /api/v1/work-orders/cancel-requests: customers who tapped
// "Cancel booking" on WhatsApp and are waiting for staff.
func (h Handler) ListCancelRequests(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	items, err := h.Service.ListCancelRequests(r.Context(), id.ActiveOrganizationID)
	if err != nil {
		writeCancelRequestError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GetCancelRequest handles GET /api/v1/work-orders/{id}/cancel-request.
func (h Handler) GetCancelRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	cr, err := h.Service.GetCancelRequest(r.Context(), id.ActiveOrganizationID, strings.TrimSpace(r.PathValue("id")))
	if err != nil {
		writeCancelRequestError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancel_request": cr})
}

// ResolveCancelRequest handles POST /api/v1/work-orders/{id}/cancel-request/resolve with
// {"decision": "CANCEL" | "KEEP"}.
func (h Handler) ResolveCancelRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	var req struct {
		Decision string `json:"decision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	decision := strings.ToUpper(strings.TrimSpace(req.Decision))
	if decision == application.CancelDecisionCancel {
		if perm, has := requiredPermissionForAction(domain.ActionCancel); has && !id.HasPermission(perm) {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Insufficient permissions to cancel work orders.")
			return
		}
	}
	wo, err := h.Service.ResolveCancelRequest(r.Context(), id.ActiveOrganizationID, strings.TrimSpace(r.PathValue("id")),
		application.ResolveCancelRequestInput{Decision: decision, ActorUserID: id.UserID})
	if err != nil {
		writeCancelRequestError(w, r, err)
		return
	}
	var custName string
	if cust := h.Service.GetCustomerSummary(r.Context(), id.ActiveOrganizationID, wo.CustomerID); cust != nil {
		custName = cust.FullName
	}
	writeJSON(w, http.StatusOK, toWorkOrderDTO(wo, custName))
}
