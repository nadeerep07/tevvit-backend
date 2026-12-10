package httpserver

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/health"
)

// NewRouter builds the core HTTP handler with standard security headers, request recovery,
// health/readiness probes, and initial /api/v1 endpoints aligned with contracts/openapi/openapi.v1.yaml.
func NewRouter(logger *slog.Logger, checker health.ReadinessChecker) http.Handler {
	mux := http.NewServeMux()

	healthHandler := health.Handler{
		ServiceName: "tevvit-api",
		Version:     "0.1.0",
		Checker:     checker,
	}

	mux.HandleFunc("GET /healthz", healthHandler.Healthz)
	mux.HandleFunc("GET /readyz", healthHandler.Readyz)
	mux.HandleFunc("GET /api/v1/app-config", handleAppConfig)

	return withSecurityHeaders(withRecovery(logger, mux))
}

func handleAppConfig(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	if platform != "android" && platform != "ios" && platform != "web" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":       "INVALID_PLATFORM",
				"message":    "Query parameter 'platform' must be one of: android, ios, web.",
				"request_id": r.Header.Get("X-Request-ID"),
			},
		})
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"platform":                  platform,
		"latest_version":            "1.0.0+1",
		"minimum_supported_version": "1.0.0+1",
		"recommended_update":        false,
		"force_update":              false,
		"maintenance_mode":          false,
		"update_message":            "",
		"store_url":                 "https://tevvit.com",
		"checked_at":                time.Now().UTC().Format(time.RFC3339),
	})
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func withRecovery(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if logger != nil {
					logger.Error("panic recovered in http handler", "panic", rec, "path", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"code":       "INTERNAL_ERROR",
						"message":    "An unexpected server error occurred.",
						"request_id": r.Header.Get("X-Request-ID"),
					},
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}
