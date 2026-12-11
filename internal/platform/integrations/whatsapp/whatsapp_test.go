package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
)

func TestVerifyWebhookChallenge(t *testing.T) {
	challenge, err := VerifyWebhookChallenge("subscribe", "my-secret-token", "challenge-123", "my-secret-token")
	if err != nil {
		t.Fatalf("expected valid challenge, got err: %v", err)
	}
	if challenge != "challenge-123" {
		t.Fatalf("expected challenge-123, got %q", challenge)
	}

	invalidCases := []struct {
		name     string
		mode     string
		token    string
		chal     string
		expected string
	}{
		{"wrong token", "subscribe", "wrong", "123", "expected"},
		{"wrong mode", "unsubscribe", "expected", "123", "expected"},
		{"empty challenge", "subscribe", "expected", "", "expected"},
		{"empty expected", "subscribe", "", "123", ""},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := VerifyWebhookChallenge(tc.mode, tc.token, tc.chal, tc.expected); !errors.Is(err, ErrInvalidWebhookChallenge) {
				t.Fatalf("expected ErrInvalidWebhookChallenge, got %v", err)
			}
		})
	}
}

func TestVerifySignature256(t *testing.T) {
	body := []byte(`{"object":"whatsapp_business_account","entry":[]}`)
	secret := "test-meta-app-secret"
	validSig := ComputeSignature256(body, secret)

	if err := VerifySignature256(body, validSig, secret); err != nil {
		t.Fatalf("expected valid signature, got error: %v", err)
	}

	cases := []struct {
		name   string
		body   []byte
		header string
		secret string
	}{
		{"tampered body", []byte(`{"object":"tampered"}`), validSig, secret},
		{"wrong secret", body, validSig, "different-secret"},
		{"missing prefix", body, strings.TrimPrefix(validSig, "sha256="), secret},
		{"empty header", body, "", secret},
		{"invalid hex", body, "sha256=" + strings.Repeat("z", 64), secret},
		{"short hex", body, "sha256=abcd", secret},
		{"empty secret", body, validSig, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := VerifySignature256(tc.body, tc.header, tc.secret); !errors.Is(err, ErrInvalidSignature) {
				t.Fatalf("expected ErrInvalidSignature for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestButtonPayloadEncodeParse(t *testing.T) {
	encoded, err := EncodeButtonPayload(ActionQuoteApprove, "org_123", "QT-POC-001", 2)
	if err != nil {
		t.Fatalf("encode failed: %v", err)
	}
	if encoded != "quote_approve:org_123:QT-POC-001:v2" {
		t.Fatalf("unexpected encoded payload: %q", encoded)
	}

	parsed, err := ParseButtonPayload(encoded)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if parsed.Action != ActionQuoteApprove || parsed.OrganizationID != "org_123" || parsed.QuotationID != "QT-POC-001" || parsed.Version != 2 {
		t.Fatalf("unexpected parsed payload: %+v", parsed)
	}

	badPayloads := []string{
		"YES",
		"approve please",
		"quote_approve:org_1:QT-1",
		"quote_approve:org_1:QT-1:v0",
		"quote_approve:org_1:QT-1:2",
		"quote_unknown:org_1:QT-1:v1",
		"quote_decline::QT-1:v1",
	}
	for _, raw := range badPayloads {
		if _, err := ParseButtonPayload(raw); err == nil {
			t.Errorf("expected error for malformed payload %q", raw)
		}
	}
}

func TestWebhookProcessing_ApproveDeclineVersionIdempotencyStatusesAndDiscard(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	proc := NewIdempotentWebhookProcessor(func() time.Time { return now })

	proc.RegisterQuotation(QuotationState{
		OrganizationID:      "org_poc_001",
		QuotationID:         "QT-POC-001",
		WorkOrderRef:        "WO-POC-001",
		ActiveVersion:       2,
		CustomerPhoneDigits: "+971501234567",
		Status:              QuotationStatusSent,
		ExpiresAt:           now.Add(24 * time.Hour),
	})
	proc.RegisterQuotation(QuotationState{
		OrganizationID:      "org_poc_001",
		QuotationID:         "QT-POC-002",
		WorkOrderRef:        "WO-POC-002",
		ActiveVersion:       1,
		CustomerPhoneDigits: "+971501234567",
		Status:              QuotationStatusSent,
		ExpiresAt:           now.Add(24 * time.Hour),
	})

	// 1. Free-text + media messages MUST be discarded and never approve a quotation.
	freeTextPayload := []byte(`{
		"object": "whatsapp_business_account",
		"entry": [{
			"changes": [{
				"field": "messages",
				"value": {
					"metadata": {"phone_number_id": "12345"},
					"messages": [
						{"id": "wamid.text1", "from": "971501234567", "timestamp": "1700000001", "type": "text", "text": {"body": "Yes I approve QT-POC-001"}},
						{"id": "wamid.img1", "from": "971501234567", "timestamp": "1700000002", "type": "image", "image": {"id": "media_1"}}
					]
				}
			}]
		}]
	}`)
	events, err := ParseWebhookPayload(freeTextPayload)
	if err != nil {
		t.Fatalf("parse free-text payload failed: %v", err)
	}
	if len(events.ButtonReplies) != 0 || events.DiscardedMessages != 2 {
		t.Fatalf("expected 0 button replies and 2 discarded messages, got %+v", events)
	}
	report := proc.Process(events)
	if report.DiscardedMessages != 2 || report.ProcessedButtonReplies != 0 {
		t.Fatalf("unexpected report for free-text: %+v", report)
	}
	q1, _ := proc.GetQuotation("org_poc_001", "QT-POC-001")
	if q1.Status != QuotationStatusSent {
		t.Fatalf("free-text must never mutate quotation status, got %s", q1.Status)
	}

	// 2. Stale version (v1 when active is v2) must be rejected.
	staleBtnPayload := []byte(`{
		"object": "whatsapp_business_account",
		"entry": [{
			"changes": [{
				"field": "messages",
				"value": {
					"metadata": {"phone_number_id": "12345"},
					"messages": [{
						"id": "wamid.stale1",
						"from": "971501234567",
						"timestamp": "1700000003",
						"type": "interactive",
						"interactive": {
							"type": "button_reply",
							"button_reply": {"id": "quote_approve:org_poc_001:QT-POC-001:v1", "title": "Approve"}
						}
					}]
				}
			}]
		}]
	}`)
	staleEvents, err := ParseWebhookPayload(staleBtnPayload)
	if err != nil {
		t.Fatalf("parse stale payload failed: %v", err)
	}
	staleReport := proc.Process(staleEvents)
	if staleReport.ProcessedButtonReplies != 0 || len(staleReport.RejectedReplies) != 1 {
		t.Fatalf("expected stale version rejection, got %+v", staleReport)
	}
	if !strings.Contains(staleReport.RejectedReplies[0].Reason, "stale quotation version") {
		t.Fatalf("expected stale version reason, got %q", staleReport.RejectedReplies[0].Reason)
	}

	// 3. Valid interactive Approve button for active version v2 succeeds.
	approvePayload := []byte(`{
		"object": "whatsapp_business_account",
		"entry": [{
			"changes": [{
				"field": "messages",
				"value": {
					"metadata": {"phone_number_id": "12345"},
					"messages": [{
						"id": "wamid.approve1",
						"from": "971501234567",
						"timestamp": "1700000004",
						"type": "interactive",
						"interactive": {
							"type": "button_reply",
							"button_reply": {"id": "quote_approve:org_poc_001:QT-POC-001:v2", "title": "Approve"}
						}
					}]
				}
			}]
		}]
	}`)
	approveEvents, err := ParseWebhookPayload(approvePayload)
	if err != nil {
		t.Fatalf("parse approve payload failed: %v", err)
	}
	approveReport := proc.Process(approveEvents)
	if approveReport.ProcessedButtonReplies != 1 || approveReport.DuplicateEvents != 0 {
		t.Fatalf("expected 1 processed approval, got %+v", approveReport)
	}
	q1, _ = proc.GetQuotation("org_poc_001", "QT-POC-001")
	if q1.Status != QuotationStatusApproved || q1.ApprovalSource != "WHATSAPP_BUTTON" || q1.ApprovedAt == nil {
		t.Fatalf("expected APPROVED quotation with WHATSAPP_BUTTON source, got %+v", q1)
	}

	// 4. Duplicate webhook delivery of the exact same wamid is idempotently ignored.
	dupReport := proc.Process(approveEvents)
	if dupReport.DuplicateEvents != 1 || dupReport.ProcessedButtonReplies != 0 {
		t.Fatalf("expected duplicate event to be ignored, got %+v", dupReport)
	}

	// 5. Template quick-reply (type == "button") Decline works for QT-POC-002 v1.
	declinePayload := []byte(`{
		"object": "whatsapp_business_account",
		"entry": [{
			"changes": [{
				"field": "messages",
				"value": {
					"metadata": {"phone_number_id": "12345"},
					"messages": [{
						"id": "wamid.decline1",
						"from": "971501234567",
						"timestamp": "1700000005",
						"type": "button",
						"button": {"payload": "quote_decline:org_poc_001:QT-POC-002:v1", "text": "Decline"}
					}]
				}
			}]
		}]
	}`)
	declineEvents, err := ParseWebhookPayload(declinePayload)
	if err != nil {
		t.Fatalf("parse decline payload failed: %v", err)
	}
	declineReport := proc.Process(declineEvents)
	if declineReport.ProcessedButtonReplies != 1 {
		t.Fatalf("expected 1 processed decline, got %+v", declineReport)
	}
	q2, _ := proc.GetQuotation("org_poc_001", "QT-POC-002")
	if q2.Status != QuotationStatusDeclined || q2.DeclinedAt == nil {
		t.Fatalf("expected DECLINED quotation, got %+v", q2)
	}

	// 6. Delivery status transitions: sent -> delivered -> read, and out-of-order sent is ignored.
	for _, st := range []string{"sent", "delivered", "read"} {
		statusJSON := []byte(`{
			"object": "whatsapp_business_account",
			"entry": [{
				"changes": [{
					"field": "messages",
					"value": {
						"metadata": {"phone_number_id": "12345"},
						"statuses": [{
							"id": "wamid.out1",
							"recipient_id": "971501234567",
							"status": "` + st + `",
							"timestamp": "1700000010"
						}]
					}
				}]
			}]
		}`)
		ev, err := ParseWebhookPayload(statusJSON)
		if err != nil {
			t.Fatalf("parse status %s failed: %v", st, err)
		}
		rep := proc.Process(ev)
		if rep.UpdatedDeliveries != 1 {
			t.Fatalf("expected delivery update for status %s, got %+v", st, rep)
		}
	}
	rec, ok := proc.GetDelivery("wamid.out1")
	if !ok || rec.Status != integrations.DeliveryStatusRead {
		t.Fatalf("expected READ delivery status, got %+v (ok=%v)", rec, ok)
	}

	// Out-of-order downgrade attempt (different status after READ on a fresh message that jumped straight to read)
	jumpReadJSON := []byte(`{
		"object": "whatsapp_business_account",
		"entry": [{"changes": [{"field": "messages", "value": {
			"statuses": [
				{"id": "wamid.out2", "recipient_id": "971501234567", "status": "read", "timestamp": "1700000020"},
				{"id": "wamid.out2", "recipient_id": "971501234567", "status": "delivered", "timestamp": "1700000019"}
			]
		}}]}]
	}`)
	jumpEvents, err := ParseWebhookPayload(jumpReadJSON)
	if err != nil {
		t.Fatalf("parse jump events failed: %v", err)
	}
	jumpReport := proc.Process(jumpEvents)
	if jumpReport.UpdatedDeliveries != 1 || jumpReport.IgnoredStatusDowngrade != 1 {
		t.Fatalf("expected 1 update and 1 ignored downgrade, got %+v", jumpReport)
	}
	rec2, _ := proc.GetDelivery("wamid.out2")
	if rec2.Status != integrations.DeliveryStatusRead {
		t.Fatalf("expected wamid.out2 to remain READ, got %s", rec2.Status)
	}
}

// handlerRoundTripper executes an http.Handler in-process via httptest.NewRecorder,
// avoiding loopback TCP socket binds in restricted sandboxes while testing the full
// http.Client -> http.Request -> http.Response contract.
type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func newTestServerClient(handler http.Handler) (*httptest.Server, *http.Client) {
	srv := httptest.NewUnstartedServer(handler)
	return srv, &http.Client{Transport: handlerRoundTripper{handler: srv.Config.Handler}}
}

func TestCloudAPIClient_HTTPContracts(t *testing.T) {
	t.Run("SendTextTestMessage", func(t *testing.T) {
		var gotPath, gotAuth string
		var gotBody map[string]any

		srv, httpClient := newTestServerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Errorf("decode body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","contacts":[{"wa_id":"971501234567"}],"messages":[{"id":"wamid.test123"}]}`))
		}))
		defer srv.Close()

		client, err := NewCloudAPIClient(Config{
			AccessToken:   "secret-token-xyz",
			PhoneNumberID: "99887766",
			APIVersion:    "v21.0",
			BaseURL:       "https://graph.facebook.com",
		}, httpClient)
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		res, err := client.SendTextTestMessage(context.Background(), "+971 50 123 4567", "Hello Tevvit")
		if err != nil {
			t.Fatalf("SendTextTestMessage failed: %v", err)
		}
		if gotPath != "/v21.0/99887766/messages" {
			t.Errorf("unexpected path: %q", gotPath)
		}
		if gotAuth != "Bearer secret-token-xyz" {
			t.Errorf("unexpected Authorization header: %q", gotAuth)
		}
		if gotBody["to"] != "971501234567" || gotBody["type"] != "text" {
			t.Errorf("unexpected request body: %+v", gotBody)
		}
		if res.MessageID != "wamid.test123" || res.RecipientWAID != "971501234567" {
			t.Errorf("unexpected send result: %+v", res)
		}
	})

	t.Run("SendQuotationQuickReply_InteractiveAndTemplate", func(t *testing.T) {
		var captured []map[string]any
		srv, httpClient := newTestServerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
			}
			captured = append(captured, body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","contacts":[{"wa_id":"971501234567"}],"messages":[{"id":"wamid.quote1"}]}`))
		}))
		defer srv.Close()

		client, err := NewCloudAPIClient(Config{
			AccessToken:   "secret-token-xyz",
			PhoneNumberID: "99887766",
			BaseURL:       "https://graph.facebook.com",
		}, httpClient)
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		// Interactive mode
		_, err = client.SendQuotationQuickReply(context.Background(), QuotationQuickReplyRequest{
			OrganizationID:   "org_poc_001",
			QuotationID:      "QT-POC-001",
			QuotationVersion: 1,
			WorkOrderRef:     "WO-POC-001",
			RecipientE164:    "+971501234567",
			AmountFormatted:  "AED 350.00",
		})
		if err != nil {
			t.Fatalf("interactive send failed: %v", err)
		}

		// Template mode
		_, err = client.SendQuotationQuickReply(context.Background(), QuotationQuickReplyRequest{
			OrganizationID:   "org_poc_001",
			QuotationID:      "QT-POC-001",
			QuotationVersion: 1,
			WorkOrderRef:     "WO-POC-001",
			RecipientE164:    "+971501234567",
			AmountFormatted:  "AED 350.00",
			TemplateName:     "tevvit_quotation_approval",
			LanguageCode:     "en",
		})
		if err != nil {
			t.Fatalf("template send failed: %v", err)
		}

		if len(captured) != 2 {
			t.Fatalf("expected 2 captured requests, got %d", len(captured))
		}
		if captured[0]["type"] != "interactive" {
			t.Errorf("expected interactive payload, got %v", captured[0]["type"])
		}
		rawInteractive, _ := json.Marshal(captured[0])
		if !strings.Contains(string(rawInteractive), "quote_approve:org_poc_001:QT-POC-001:v1") ||
			!strings.Contains(string(rawInteractive), "quote_decline:org_poc_001:QT-POC-001:v1") {
			t.Errorf("interactive payload missing versioned button IDs: %s", string(rawInteractive))
		}

		if captured[1]["type"] != "template" {
			t.Errorf("expected template payload, got %v", captured[1]["type"])
		}
		rawTemplate, _ := json.Marshal(captured[1])
		if !strings.Contains(string(rawTemplate), "tevvit_quotation_approval") ||
			!strings.Contains(string(rawTemplate), "quote_approve:org_poc_001:QT-POC-001:v1") {
			t.Errorf("template payload missing template name or button payload: %s", string(rawTemplate))
		}
	})

	t.Run("GraphAPIErrorMapping", func(t *testing.T) {
		srv, httpClient := newTestServerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Recipient phone number not in allowed list","type":"OAuthException","code":131030,"error_subcode":0,"fbtrace_id":"trace-abc"}}`))
		}))
		defer srv.Close()

		client, err := NewCloudAPIClient(Config{
			AccessToken:   "secret-token-xyz",
			PhoneNumberID: "99887766",
			BaseURL:       "https://graph.facebook.com",
		}, httpClient)
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		_, err = client.SendTextTestMessage(context.Background(), "+971501234567", "Test")
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("expected *APIError, got %T (%v)", err, err)
		}
		if apiErr.StatusCode != http.StatusBadRequest || apiErr.Code != 131030 || apiErr.FBTraceID != "trace-abc" {
			t.Fatalf("unexpected APIError fields: %+v", apiErr)
		}
		if strings.Contains(apiErr.Error(), "secret-token-xyz") {
			t.Fatal("APIError must never leak access token")
		}
	})
}
