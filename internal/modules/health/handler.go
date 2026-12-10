package health

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// ReadinessChecker verifies critical downstream dependencies (e.g., PostgreSQL).
type ReadinessChecker interface {
	CheckReadiness(ctx context.Context) error
}

// Handler serves /healthz (liveness) and /readyz (readiness) probes.
type Handler struct {
	ServiceName string
	Version     string
	Checker     ReadinessChecker
}

type healthResponse struct {
	Status    string `json:"status"`
	Service   string `json:"service"`
	Version   string `json:"version"`
	Timestamp string `json:"timestamp"`
}

func (h Handler) Healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{
		Status:    "ok",
		Service:   h.ServiceName,
		Version:   h.Version,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
}

func (h Handler) Readyz(w http.ResponseWriter, r *http.Request) {
	if h.Checker != nil {
		if err := h.Checker.CheckReadiness(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]any{
					"code":       "SERVICE_UNAVAILABLE",
					"message":    "Required dependency is not ready.",
					"request_id": r.Header.Get("X-Request-ID"),
				},
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, healthResponse{
		Status:    "ok",
		Service:   h.ServiceName,
		Version:   h.Version,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
