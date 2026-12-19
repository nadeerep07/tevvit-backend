package transport

import (
	"encoding/json"
	"net/http"
	"strings"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

type setPromisedDateRequest struct {
	PromisedOn      *string `json:"promised_on"`
	ExpectedVersion int     `json:"expected_version"`
}

// SetPromisedDate handles PUT /api/v1/work-orders/{id}/promised-date. Null clears the date.
func (h Handler) SetPromisedDate(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	if !id.HasPermission(authdomain.PermWorkOrdersCreate) && !id.HasPermission(authdomain.PermWorkOrdersUpdateServiceProgress) {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Insufficient permissions to change the promised date.")
		return
	}
	var req setPromisedDateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	day := ""
	if req.PromisedOn != nil {
		day = *req.PromisedOn
	}
	wo, err := h.Service.SetPromisedDate(r.Context(), id.ActiveOrganizationID, strings.TrimSpace(r.PathValue("id")), day, req.ExpectedVersion)
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}
	var custName string
	if cust := h.Service.GetCustomerSummary(r.Context(), id.ActiveOrganizationID, wo.CustomerID); cust != nil {
		custName = cust.FullName
	}
	writeJSON(w, http.StatusOK, toWorkOrderDTO(wo, custName))
}
