package application

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
)

const testOrg = "org-1"

type fakeCustomers map[string]*MessageCustomer

func newMessenger(t *testing.T, auto bool, customers fakeCustomers) (*Service, *InMemoryMessageStore, *int) {
	t.Helper()
	store := NewInMemoryMessageStore()
	links := 0
	svc := NewService(nil).WithMessages(store, MessageDeps{
		Customer: func(_ context.Context, _, id string) (*MessageCustomer, error) { return customers[id], nil },
		ShopName: func(context.Context, string) string { return "Fix It Shop" },
		TrackingLink: func(context.Context, string, string, string) (string, error) {
			links++
			return "https://web.tevvit.com/t/tok" + strings.Repeat("x", links), nil
		},
		AutoSendAvailable: auto,
	})
	return svc, store, &links
}

var alice = fakeCustomers{
	"c-yes": {FullName: "Alice Smith", PhoneE164: "+971501234567", WhatsAppConsent: true},
	"c-no":  {FullName: "Bob", PhoneE164: "+971501111111", WhatsAppConsent: false},
}

func received(customer string) MessageEventInput {
	return MessageEventInput{Event: EventWorkOrderReceived, WorkOrderID: "wo-1", ReferenceID: "WO-0001", CustomerID: customer, ItemName: "iPhone 15"}
}

func TestMessages_DefaultsAskAndNeverSendWithoutApproval(t *testing.T) {
	svc, store, _ := newMessenger(t, true, alice)
	ctx := context.Background()
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
	msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{})
	if len(msgs) != 1 || msgs[0].Status != MessageAwaitingReview {
		t.Fatalf("default must wait for review, got %+v", msgs)
	}
	if !strings.HasPrefix(msgs[0].Text, "Hello Alice, Fix It Shop has received iPhone 15. Your job number is WO-0001.") {
		t.Fatalf("unexpected text %q", msgs[0].Text)
	}
	// Delivered is off by default.
	svc.NotifyWorkOrderEvent(ctx, testOrg, MessageEventInput{Event: EventDelivered, WorkOrderID: "wo-1", CustomerID: "c-yes"})
	if msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{}); len(msgs) != 1 {
		t.Fatalf("delivered must be off by default, got %d messages", len(msgs))
	}
}

func TestMessages_CustomerWithoutWhatsAppGetsNothing(t *testing.T) {
	svc, store, _ := newMessenger(t, true, alice)
	ctx := context.Background()
	_, _ = svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventWorkOrderReceived, Mode: ModeAuto}}, "u1")
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-no"))
	if msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{}); len(msgs) != 0 {
		t.Fatalf("customer without WhatsApp must not get messages, got %+v", msgs)
	}
}

func TestMessages_OffCreatesNothingAndRepeatsAreIgnored(t *testing.T) {
	svc, store, _ := newMessenger(t, false, alice)
	ctx := context.Background()
	_, _ = svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventWorkOrderReceived, Mode: ModeOff}}, "u1")
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
	if msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{}); len(msgs) != 0 {
		t.Fatalf("OFF must create nothing")
	}
	_, _ = svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventWorkOrderReceived, Mode: ModeAsk}}, "u1")
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
	if msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{}); len(msgs) != 1 {
		t.Fatalf("repeat event must not duplicate, got %d", len(msgs))
	}
}

func TestMessages_AutoQueuesOnlyWhenWhatsAppBusinessConnected(t *testing.T) {
	ctx := context.Background()
	for _, connected := range []bool{false, true} {
		svc, store, _ := newMessenger(t, connected, alice)
		_, _ = svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventWorkOrderReceived, Mode: ModeAuto, ExtraNote: "Open 9am-9pm."}}, "u1")
		svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
		msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{})
		want := MessageAwaitingReview
		if connected {
			want = MessagePending
		}
		if len(msgs) != 1 || msgs[0].Status != want {
			t.Fatalf("connected=%v: status %+v, want %s", connected, msgs, want)
		}
		if !strings.HasSuffix(msgs[0].Text, "\n\nOpen 9am-9pm.") {
			t.Fatalf("extra note missing: %q", msgs[0].Text)
		}
		if connected && strings.Contains(msgs[0].Text, TrackingLinkPlaceholder) {
			t.Fatalf("automatic message must carry a real link: %q", msgs[0].Text)
		}
	}
}

func TestMessages_PrepareSendSkip(t *testing.T) {
	svc, store, links := newMessenger(t, false, alice)
	ctx := context.Background()
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
	msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{})
	id := msgs[0].ID

	p1, err := svc.PrepareMessage(ctx, testOrg, id, "u1")
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := svc.PrepareMessage(ctx, testOrg, id, "u1")
	if *links != 1 || p1.Message.Text != p2.Message.Text {
		t.Fatalf("tracking link must be created once and reused (links=%d)", *links)
	}
	u, _ := url.Parse(p1.WhatsAppURL)
	if u.Host != "wa.me" || u.Path != "/971501234567" || strings.Contains(u.RawQuery, "+") || u.Query().Get("text") != p1.Message.Text {
		t.Fatalf("bad whatsapp link %s", p1.WhatsAppURL)
	}

	res, err := svc.SendCustomerMessage(ctx, testOrg, id, "Edited by staff", "", "u1")
	if err != nil || res.Delivery != "open_whatsapp" || res.Message.Status != MessageSentManually || res.Message.Text != "Edited by staff" {
		t.Fatalf("send = %+v, %v", res, err)
	}
	if _, err := svc.SendCustomerMessage(ctx, testOrg, id, "", "", "u1"); !errors.Is(err, domain.ErrMessageNotAwaitingReview) {
		t.Fatalf("second send must be refused, got %v", err)
	}
	if _, err := svc.SkipCustomerMessage(ctx, testOrg, id, "u1"); !errors.Is(err, domain.ErrMessageNotAwaitingReview) {
		t.Fatalf("skip after send must be refused, got %v", err)
	}
	if _, err := svc.SendCustomerMessage(ctx, testOrg, id+"x", "", "", "u1"); !errors.Is(err, domain.ErrMessageNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestMessages_SettingsValidation(t *testing.T) {
	svc, _, _ := newMessenger(t, false, alice)
	ctx := context.Background()
	bad := [][]MessageSetting{
		{{Event: "NOPE", Mode: ModeAsk}},
		{{Event: EventDelivered, Mode: "SOMETIMES"}},
		{{Event: EventDelivered, Mode: ModeAsk}, {Event: EventDelivered, Mode: ModeOff}},
		{{Event: EventDelivered, Mode: ModeAsk, ExtraNote: strings.Repeat("a", MaxExtraNoteLength+1)}},
	}
	for i, in := range bad {
		if _, err := svc.SaveMessageSettings(ctx, testOrg, in, "u1"); !errors.Is(err, domain.ErrInvalidMessageSettings) {
			t.Errorf("case %d: want invalid, got %v", i, err)
		}
	}
	got, err := svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: "delivered", Mode: "auto"}}, "u1")
	if err != nil || len(got) != 4 || got[3].Mode != ModeAuto || got[0].Mode != ModeAsk {
		t.Fatalf("save = %+v, %v", got, err)
	}
}

func TestRenderMessageAndAmounts(t *testing.T) {
	if got := FormatMinorAmount(12345, "aed"); got != "AED 123.45" {
		t.Errorf("AED: %s", got)
	}
	if got := FormatMinorAmount(12345, "KWD"); got != "KWD 12.345" {
		t.Errorf("KWD: %s", got)
	}
	q := RenderMessage(EventQuotationReady, "Shop", "", "WO-9", "", "AED 10.00", "")
	if !strings.HasPrefix(q, "Hello, the quotation for your item (job WO-9) is ready. The total is AED 10.00.") {
		t.Errorf("quote text %q", q)
	}
	if _, err := WhatsAppLink("12", "x"); err == nil {
		t.Errorf("short phone must be rejected")
	}
}

func TestMessages_WorkOrderChoiceOverridesShopSetting(t *testing.T) {
	svc, store, _ := newMessenger(t, true, alice)
	ctx := context.Background()
	_, _ = svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventWorkOrderReceived, Mode: ModeAuto}}, "u1")

	off := received("c-yes")
	off.WhatsAppMode = "DISABLED"
	svc.NotifyWorkOrderEvent(ctx, testOrg, off)
	if msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{}); len(msgs) != 0 {
		t.Fatalf("work order with no messages must create nothing, got %+v", msgs)
	}

	manual := received("c-yes")
	manual.WhatsAppMode = "MANUAL"
	svc.NotifyWorkOrderEvent(ctx, testOrg, manual)
	msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{})
	if len(msgs) != 1 || msgs[0].Status != MessageAwaitingReview {
		t.Fatalf("MANUAL work order must wait for review even when the shop chose automatic, got %+v", msgs)
	}
}
