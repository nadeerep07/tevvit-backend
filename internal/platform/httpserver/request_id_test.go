package httpserver_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/platform/httpserver"
)

func TestRequestIDMiddleware(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := httpserver.NewRouter(logger, nil)

	t.Run("generates request_id when omitted and populates error envelope", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/app-config?platform=invalid", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		headerID := rec.Header().Get("X-Request-ID")
		if headerID == "" {
			t.Fatal("expected non-empty X-Request-ID response header")
		}
		var env struct {
			Error struct {
				Code      string `json:"code"`
				RequestID string `json:"request_id"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal error envelope: %v", err)
		}
		if env.Error.RequestID != headerID {
			t.Fatalf("error.request_id = %q, want %q", env.Error.RequestID, headerID)
		}
	})

	t.Run("preserves caller-supplied X-Request-ID", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/app-config?platform=invalid", nil)
		req.Header.Set("X-Request-ID", "client-trace-123")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if got := rec.Header().Get("X-Request-ID"); got != "client-trace-123" {
			t.Fatalf("X-Request-ID header = %q, want client-trace-123", got)
		}
		var env struct {
			Error struct {
				RequestID string `json:"request_id"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal error envelope: %v", err)
		}
		if env.Error.RequestID != "client-trace-123" {
			t.Fatalf("error.request_id = %q, want client-trace-123", env.Error.RequestID)
		}
	})
}
