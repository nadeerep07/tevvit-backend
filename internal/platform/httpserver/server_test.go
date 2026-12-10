package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type stubChecker struct {
	err error
}

func (s stubChecker) CheckReadiness(_ context.Context) error {
	return s.err
}

func TestHealthzAndReadyz(t *testing.T) {
	router := NewRouter(nil, stubChecker{err: nil})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing X-Content-Type-Options security header")
	}

	reqReady := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	recReady := httptest.NewRecorder()
	router.ServeHTTP(recReady, reqReady)
	if recReady.Code != http.StatusOK {
		t.Fatalf("GET /readyz status = %d, want 200", recReady.Code)
	}

	// Unhealthy dependency must return 503
	unhealthyRouter := NewRouter(nil, stubChecker{err: errors.New("db down")})
	recFail := httptest.NewRecorder()
	unhealthyRouter.ServeHTTP(recFail, reqReady)
	if recFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz when degraded status = %d, want 503", recFail.Code)
	}
}

func TestAppConfigEndpoint(t *testing.T) {
	router := NewRouter(nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/app-config?platform=android", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/app-config status = %d, want 200", rec.Code)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if body["platform"] != "android" {
		t.Errorf("got platform=%v, want android", body["platform"])
	}

	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/app-config?platform=unknown", nil)
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid platform, got %d", badRec.Code)
	}
}
