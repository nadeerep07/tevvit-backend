package transport

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
)

type lateAnswerDTO struct {
	WorkOrderID   string   `json:"work_order_id"`
	ReferenceID   string   `json:"reference_id"`
	ItemName      string   `json:"item_name"`
	CustomerName  string   `json:"customer_name"`
	CustomerPhone string   `json:"customer_phone"`
	Answer        string   `json:"answer"`
	Amount        moneyDTO `json:"amount"`
	AnsweredAt    string   `json:"answered_at"`
}

// ListLateAnswers handles GET /api/v1/work-orders/late-answers: customers who tapped the other
// answer after already answering a price.
func (h Handler) ListLateAnswers(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	items, err := h.Service.ListLateAnswers(r.Context(), id.ActiveOrganizationID)
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}
	out := make([]lateAnswerDTO, 0, len(items))
	for _, it := range items {
		out = append(out, lateAnswerDTO{
			WorkOrderID: it.WorkOrderID, ReferenceID: it.ReferenceID, ItemName: it.ItemName,
			CustomerName: it.CustomerName, CustomerPhone: it.CustomerPhone, Answer: string(it.Answer),
			Amount:     moneyDTO{AmountMinor: it.AmountMinor, Currency: it.Currency},
			AnsweredAt: it.AnsweredAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// ResolveLateAnswer handles POST /api/v1/work-orders/{id}/late-answer/resolve.
func (h Handler) ResolveLateAnswer(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	err := h.Service.ResolveLateAnswer(r.Context(), id.ActiveOrganizationID, strings.TrimSpace(r.PathValue("id")), id.UserID)
	if errors.Is(err, application.ErrLateAnswerNotFound) {
		writeError(w, r, http.StatusNotFound, "LATE_ANSWER_NOT_FOUND", "This alert was already closed.")
		return
	}
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"resolved": true})
}
