package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
)

func TestPOCWebhookHTTPHandlers(t *testing.T) {
	cfg := whatsapp.Config{
		AppSecret:          "poc-app-secret",
		WebhookVerifyToken: "poc-verify-token",
	}
	proc := whatsapp.NewIdempotentWebhookProcessor(func() time.Time {
		return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	})
	proc.RegisterQuotation(whatsapp.QuotationState{
		OrganizationID:      defaultPOCOrgID,
		QuotationID:         defaultPOCQuoteID,
		WorkOrderRef:        defaultPOCWorkOrder,
		ActiveVersion:       1,
		CustomerPhoneDigits: "971501234567",
		Status:              whatsapp.QuotationStatusSent,
		ExpiresAt:           time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC),
	})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newWebhookMux(cfg, proc, logger)

	// 1. GET /webhook valid handshake
	req := httptest.NewRequest(http.MethodGet, "/webhook?hub.mode=subscribe&hub.verify_token=poc-verify-token&hub.challenge=987654", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "987654" {
		t.Fatalf("expected 200 challenge=987654, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 2. GET /webhook invalid token -> 403
	reqBad := httptest.NewRequest(http.MethodGet, "/webhook?hub.mode=subscribe&hub.verify_token=wrong&hub.challenge=987654", nil)
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong verify token, got %d", recBad.Code)
	}

	// 3. POST /webhook invalid signature -> 401
	body := []byte(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":"111"},"messages":[{"id":"wamid.1","from":"971501234567","timestamp":"1700000001","type":"interactive","interactive":{"type":"button_reply","button_reply":{"id":"quote_approve:org_poc_001:QT-POC-001:v1","title":"Approve"}}}]}}]}]}`)
	reqNoSig := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	recNoSig := httptest.NewRecorder()
	handler.ServeHTTP(recNoSig, reqNoSig)
	if recNoSig.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without valid signature, got %d", recNoSig.Code)
	}

	// 4. POST /webhook valid signature -> 200 and updates state
	sig := whatsapp.ComputeSignature256(body, cfg.AppSecret)
	reqOK := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	reqOK.Header.Set("X-Hub-Signature-256", sig)
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for signed webhook, got %d: %s", recOK.Code, recOK.Body.String())
	}
	var report whatsapp.ProcessReport
	if err := json.Unmarshal(recOK.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if report.ProcessedButtonReplies != 1 {
		t.Fatalf("expected 1 processed button reply, got %+v", report)
	}

	// 5. GET /poc/state reflects APPROVED status
	reqState := httptest.NewRequest(http.MethodGet, "/poc/state", nil)
	recState := httptest.NewRecorder()
	handler.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK {
		t.Fatalf("expected 200 from /poc/state, got %d", recState.Code)
	}
	if !strings.Contains(recState.Body.String(), `"status":"APPROVED"`) {
		t.Fatalf("expected APPROVED in /poc/state, got %s", recState.Body.String())
	}
}

func TestPOCMockCLI(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var out bytes.Buffer
	if err := run([]string{"send-test", "--mock", "--to", "+971501234567"}, logger, &out); err != nil {
		t.Fatalf("send-test --mock failed: %v", err)
	}
	if !strings.Contains(out.String(), "MOCK send-test succeeded") {
		t.Fatalf("unexpected send-test output: %s", out.String())
	}

	out.Reset()
	if err := run([]string{"send-quote", "--mock", "--to", "+971501234567"}, logger, &out); err != nil {
		t.Fatalf("send-quote --mock failed: %v", err)
	}
	if !strings.Contains(out.String(), "quote_approve:org_poc_001:QT-POC-001:v1") {
		t.Fatalf("unexpected send-quote output: %s", out.String())
	}
}
