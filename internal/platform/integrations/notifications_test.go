package integrations

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestManualWhatsAppShareBuilder_BuildShareURL(t *testing.T) {
	fixedNow := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	builder := ManualWhatsAppShareBuilder{
		Now: func() time.Time { return fixedNow },
	}

	res, err := builder.Dispatch(context.Background(), NotificationRequest{
		OrganizationID: "org_001",
		Channel:        ChannelWhatsAppManualShare,
		Event:          EventQuotationReady,
		Recipient:      "+971 50-123 4567",
		ShopName:       "Al Noor Repair",
		WorkOrderRef:   "WO-2026-0042",
		MessageSummary: "Total: AED 350.00",
		TrackingURL:    "https://track.tevvit.com/t/abc123token",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Channel != ChannelWhatsAppManualShare {
		t.Fatalf("expected channel %q, got %q", ChannelWhatsAppManualShare, res.Channel)
	}
	if res.Status != DeliveryStatusManualPrepared {
		t.Fatalf("expected status %q (never automatic SENT), got %q", DeliveryStatusManualPrepared, res.Status)
	}
	if res.ProviderMessageID != "" {
		t.Fatalf("expected empty ProviderMessageID for manual share, got %q", res.ProviderMessageID)
	}
	if !res.PreparedAt.Equal(fixedNow) {
		t.Fatalf("expected PreparedAt=%v, got %v", fixedNow, res.PreparedAt)
	}

	parsed, err := url.Parse(res.ManualShareURL)
	if err != nil {
		t.Fatalf("failed to parse ManualShareURL: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "wa.me" || parsed.Path != "/971501234567" {
		t.Fatalf("unexpected wa.me URL base: %s", res.ManualShareURL)
	}
	text := parsed.Query().Get("text")
	for _, want := range []string{"Al Noor Repair:", "WO-2026-0042", "Total: AED 350.00", "https://track.tevvit.com/t/abc123token"} {
		if !strings.Contains(text, want) {
			t.Errorf("expected share text %q to contain %q", text, want)
		}
	}
}

func TestManualWhatsAppShareBuilder_Validation(t *testing.T) {
	builder := ManualWhatsAppShareBuilder{}

	cases := []struct {
		name string
		req  ManualWhatsAppShareRequest
	}{
		{
			name: "empty phone",
			req:  ManualWhatsAppShareRequest{Event: EventWorkOrderReceived},
		},
		{
			name: "too short phone",
			req:  ManualWhatsAppShareRequest{RecipientE164: "+9715", Event: EventWorkOrderReceived},
		},
		{
			name: "non-numeric phone",
			req:  ManualWhatsAppShareRequest{RecipientE164: "+971-50-CALL", Event: EventWorkOrderReceived},
		},
		{
			name: "unsafe javascript tracking url",
			req: ManualWhatsAppShareRequest{
				RecipientE164: "+971501234567",
				Event:         EventReadyForCollection,
				TrackingURL:   "javascript:alert(1)",
			},
		},
		{
			name: "invalid business event",
			req: ManualWhatsAppShareRequest{
				RecipientE164: "+971501234567",
				Event:         BusinessEvent("UNKNOWN_EVENT"),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := builder.BuildShareURL(tc.req); err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}
		})
	}
}

func TestDeliveryStatus_CanTransitionTo(t *testing.T) {
	allowed := [][2]DeliveryStatus{
		{DeliveryStatusQueued, DeliveryStatusSent},
		{DeliveryStatusQueued, DeliveryStatusFailed},
		{DeliveryStatusSent, DeliveryStatusDelivered},
		{DeliveryStatusSent, DeliveryStatusRead},
		{DeliveryStatusSent, DeliveryStatusFailed},
		{DeliveryStatusDelivered, DeliveryStatusRead},
	}
	for _, pair := range allowed {
		if !pair[0].CanTransitionTo(pair[1]) {
			t.Errorf("expected transition %s -> %s to be allowed", pair[0], pair[1])
		}
	}

	forbidden := [][2]DeliveryStatus{
		{DeliveryStatusRead, DeliveryStatusDelivered},
		{DeliveryStatusRead, DeliveryStatusSent},
		{DeliveryStatusDelivered, DeliveryStatusSent},
		{DeliveryStatusFailed, DeliveryStatusSent},
		{DeliveryStatusManualPrepared, DeliveryStatusSent},
		{DeliveryStatusSent, DeliveryStatusSent},
	}
	for _, pair := range forbidden {
		if pair[0].CanTransitionTo(pair[1]) {
			t.Errorf("expected transition %s -> %s to be forbidden", pair[0], pair[1])
		}
	}
}

func TestChannelRouterDispatcher(t *testing.T) {
	router := NewChannelRouterDispatcher(map[NotificationChannel]NotificationDispatcher{
		ChannelWhatsAppManualShare: ManualWhatsAppShareBuilder{},
	})

	res, err := router.Dispatch(context.Background(), NotificationRequest{
		Channel:      ChannelWhatsAppManualShare,
		Event:        EventDelivered,
		Recipient:    "+971501234567",
		WorkOrderRef: "WO-100",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != DeliveryStatusManualPrepared {
		t.Fatalf("expected MANUAL_PREPARED, got %s", res.Status)
	}

	if _, err := router.Dispatch(context.Background(), NotificationRequest{
		Channel: ChannelSMS,
		Event:   EventDelivered,
	}); err == nil {
		t.Fatal("expected error for unregistered SMS channel")
	}
}

func TestMocksBackwardCompatibility(t *testing.T) {
	var wa WhatsAppSender = MockWhatsAppSender{}
	msgID, err := wa.SendTemplate(context.Background(), WhatsAppTemplateRequest{
		OrganizationID: "org_1",
		RecipientE164:  "+971501234567",
		TemplateName:   "order_received",
		IdempotencyKey: "key-1",
	})
	if err != nil || msgID != "mock_wamid_key-1" {
		t.Fatalf("unexpected MockWhatsAppSender result: id=%q err=%v", msgID, err)
	}

	var em EmailSender = MockEmailSender{}
	if err := em.Send(context.Background(), EmailRequest{To: "a@example.com", Subject: "Hi", Body: "Test"}); err != nil {
		t.Fatalf("unexpected MockEmailSender error: %v", err)
	}
}
