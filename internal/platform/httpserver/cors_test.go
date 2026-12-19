package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCORS_AllowedOriginPreflightAndRequest(t *testing.T) {
	router := NewRouterWithDeps(Dependencies{
		CORSAllowedOrigins: []string{
			"http://localhost:3000",
			"http://localhost:3001",
			"http://localhost:3002",
			"*", // must be ignored by strict allowlist
		},
	})

	// Preflight OPTIONS for allowed origin -> 204 No Content
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "http://localhost:3002")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3002" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want http://localhost:3002", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("Access-Control-Allow-Credentials = %q, want true", got)
	}
	if got := rec.Header().Get("Access-Control-Expose-Headers"); got != "X-Request-ID" {
		t.Fatalf("Access-Control-Expose-Headers = %q, want X-Request-ID", got)
	}
	for _, hdr := range []string{"Authorization", "Content-Type", "X-CSRF-Token", "Idempotency-Key", "X-Request-ID", "If-Match", "X-Organization-Id", "X-Tevvit-App", "X-Tevvit-User-Activity"} {
		if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), hdr) {
			t.Errorf("Access-Control-Allow-Headers missing %q: %q", hdr, rec.Header().Get("Access-Control-Allow-Headers"))
		}
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Origin") {
		t.Fatalf("Vary = %q, want to include Origin", rec.Header().Get("Vary"))
	}

	// Regular GET for allowed origin -> 200 OK with ACAO + Vary: Origin
	getReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	getReq.Header.Set("Origin", "http://localhost:3000")
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)

	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", getRec.Code)
	}
	if got := getRec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Fatalf("GET Access-Control-Allow-Origin = %q, want http://localhost:3000", got)
	}
	if got := getRec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("GET Access-Control-Allow-Credentials = %q, want true", got)
	}
	if !strings.Contains(getRec.Header().Get("Vary"), "Origin") {
		t.Fatalf("GET Vary = %q, want to include Origin", getRec.Header().Get("Vary"))
	}
}

func TestCORS_DisallowedOriginRejected(t *testing.T) {
	router := NewRouterWithDeps(Dependencies{
		CORSAllowedOrigins: []string{
			"http://localhost:3000",
			"*", // wildcard must never allow arbitrary origins
		},
	})

	// Disallowed origin on GET -> no ACAO header, still sets Vary: Origin
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed origin received Access-Control-Allow-Origin = %q, want empty", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("disallowed origin received Access-Control-Allow-Credentials = %q, want empty", got)
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Origin") {
		t.Fatalf("Vary = %q, want to include Origin", rec.Header().Get("Vary"))
	}

	// Disallowed origin on OPTIONS -> does NOT return 204 or ACAO
	optReq := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	optReq.Header.Set("Origin", "https://evil.example.com")
	optRec := httptest.NewRecorder()
	router.ServeHTTP(optRec, optReq)

	if optRec.Code == http.StatusNoContent {
		t.Fatalf("disallowed origin preflight unexpectedly returned 204")
	}
	if got := optRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed origin preflight received Access-Control-Allow-Origin = %q, want empty", got)
	}
	if !strings.Contains(optRec.Header().Get("Vary"), "Origin") {
		t.Fatalf("disallowed preflight Vary = %q, want to include Origin", optRec.Header().Get("Vary"))
	}
}
