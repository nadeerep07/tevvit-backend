package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
)

func newTemplateMessenger(t *testing.T) (*Service, *InMemoryMessageStore) {
	t.Helper()
	svc, store, _ := newMessenger(t, true, alice)
	svc.msgDeps.RenderTemplate = whatsapp.RenderForEvent
	svc.msgDeps.TemplatePreviews = func() any { return whatsapp.PreviewsByKind() }
	return svc, store
}

func TestMessages_StyleDefaultsAndValidation(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTemplateMessenger(t)
	settings, _ := svc.GetMessageSettings(ctx, testOrg)
	for _, st := range settings {
		if st.Style != StyleEnglish {
			t.Fatalf("default style %+v", st)
		}
	}
	if _, err := svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventReadyForCollection, Mode: ModeAuto, Style: "fr"}}, "u1"); !errors.Is(err, domain.ErrInvalidMessageSettings) {
		t.Fatalf("unknown style accepted: %v", err)
	}
	saved, err := svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventReadyForCollection, Mode: ModeAuto, Style: StyleArabic}}, "u1")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range saved {
		if st.Event == EventReadyForCollection && st.Style != StyleArabic {
			t.Fatalf("style not kept: %+v", st)
		}
	}
	p, _ := svc.TemplatePreviews().(map[string]map[string]whatsapp.TemplatePreview)
	if p["extra_charge"]["ar"].Text == "" || len(p["received"]["en_short"].Buttons) != 2 || p["received"]["en"].Buttons[0] != "Cancel booking" {
		t.Fatalf("previews = %v", p)
	}
}

func TestMessages_AutomaticUsesApprovedWording(t *testing.T) {
	ctx := context.Background()
	svc, store := newTemplateMessenger(t)
	_, _ = svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: EventWorkOrderReceived, Mode: ModeAuto, Style: StyleArabic, ExtraNote: "ignored for automatic"}}, "u1")
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
	msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{})
	if len(msgs) != 1 || msgs[0].Status != MessagePending {
		t.Fatalf("messages %+v", msgs)
	}
	m := msgs[0]
	if !whatsapp.HasArabic(m.Text) || !strings.Contains(m.Text, "Alice") || !strings.Contains(m.Text, "WO-0001") {
		t.Fatalf("stored text should be the Arabic template: %q", m.Text)
	}
	if m.Params["template_style"] != "ar" || m.Params["work_order_id"] != "wo-1" || m.Params["item_name"] != "iPhone 15" {
		t.Fatalf("params %v", m.Params)
	}
	if !strings.Contains(m.Params["tracking_url"], "/t/tok") || !strings.Contains(m.Params["message_summary"], "/t/tok") {
		t.Fatalf("tracking link must travel with the message: %v", m.Params)
	}
}

func TestMessages_StaffChooseAutomaticOrPhone(t *testing.T) {
	ctx := context.Background()
	svc, store := newTemplateMessenger(t)
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes")) // default: Ask me first
	svc.NotifyWorkOrderEvent(ctx, testOrg, MessageEventInput{Event: EventReadyForCollection, WorkOrderID: "wo-1", ReferenceID: "WO-0001", CustomerID: "c-yes", ItemName: "iPhone 15"})
	list, err := svc.ListCustomerMessages(ctx, testOrg, MessageFilter{Status: MessageAwaitingReview})
	if err != nil || len(list) != 2 {
		t.Fatalf("list %v %+v", err, list)
	}
	byEvent := map[string]CustomerMessage{}
	for _, m := range list {
		byEvent[m.Event] = m
		if !strings.HasPrefix(m.AutomaticText, "Hello Alice") {
			t.Fatalf("staff should see the approved wording before sending: %+v", m)
		}
	}

	res, err := svc.SendCustomerMessage(ctx, testOrg, byEvent[EventWorkOrderReceived].ID, "My own words", ViaPhone, "u1")
	if err != nil || res.Delivery != "open_whatsapp" || !strings.Contains(res.WhatsAppURL, "My%20own%20words") || res.Message.Status != MessageSentManually {
		t.Fatalf("phone send: %v %+v", err, res)
	}

	res, err = svc.SendCustomerMessage(ctx, testOrg, byEvent[EventReadyForCollection].ID, "edits are ignored", ViaAutomatic, "u1")
	if err != nil || res.Delivery != "automatic" || res.Message.Status != MessagePending {
		t.Fatalf("automatic send: %v %+v", err, res)
	}
	stored, _ := store.GetCustomerMessage(ctx, testOrg, byEvent[EventReadyForCollection].ID)
	if !strings.HasPrefix(stored.Text, "Hello Alice, good news: your iPhone 15") || stored.Params["template_style"] != "en" {
		t.Fatalf("automatic send must use the template: %q %v", stored.Text, stored.Params)
	}
	if _, err := svc.SendCustomerMessage(ctx, testOrg, byEvent[EventReadyForCollection].ID, "", "carrier pigeon", "u1"); !errors.Is(err, domain.ErrInvalidMessageSettings) && !errors.Is(err, domain.ErrMessageNotAwaitingReview) {
		t.Fatalf("bad via: %v", err)
	}
}

func TestMessages_AutomaticNeedsWhatsAppBusiness(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newMessenger(t, false, alice)
	svc.NotifyWorkOrderEvent(ctx, testOrg, received("c-yes"))
	list, _ := svc.ListCustomerMessages(ctx, testOrg, MessageFilter{})
	if list[0].AutomaticText != "" {
		t.Fatal("no approved wording to show when WhatsApp Business is not connected")
	}
	if _, err := svc.SendCustomerMessage(ctx, testOrg, list[0].ID, "", ViaAutomatic, "u1"); !errors.Is(err, domain.ErrInvalidMessageSettings) {
		t.Fatalf("automatic without connection: %v", err)
	}
}

// Every approved wording has a tracking button, so every event must carry a tracking link, both
// when sent automatically and when staff tap Send. The result must be a template Meta can accept.
func TestMessages_EveryTemplateCarriesATrackingLink(t *testing.T) {
	ctx := context.Background()
	const note = "Find us: https://maps.example.com/shop"
	for _, mode := range []MessageMode{ModeAuto, ModeAsk} {
		for _, event := range []string{EventWorkOrderReceived, EventQuotationReady, EventReadyForCollection, EventDelivered} {
			for _, style := range []string{StyleEnglish, StyleEnglishShort, StyleArabic} {
				svc, store := newTemplateMessenger(t)
				svc.msgDeps.TrackingLink = func(context.Context, string, string, string) (string, error) {
					return "https://web.tevvit.com/t/tokABCDEFGH123456", nil
				}
				if _, err := svc.SaveMessageSettings(ctx, testOrg, []MessageSetting{{Event: event, Mode: mode, Style: style, ExtraNote: note}}, "u1"); err != nil {
					t.Fatal(err)
				}
				in := received("c-yes")
				in.Event = event
				if event == EventQuotationReady {
					in.QuotationID, in.QuotationVersion, in.QuoteTotalMinor, in.Currency = "q-1", 1, 30000, "AED"
				}
				svc.NotifyWorkOrderEvent(ctx, testOrg, in)
				msgs, _ := store.ListCustomerMessages(ctx, testOrg, MessageFilter{})
				if len(msgs) != 1 {
					t.Fatalf("%s/%s/%s: %d messages", mode, event, style, len(msgs))
				}
				if mode == ModeAsk {
					if _, err := svc.SendCustomerMessage(ctx, testOrg, msgs[0].ID, "", ViaAutomatic, "u1"); err != nil {
						t.Fatal(err)
					}
				}
				m, _ := store.GetCustomerMessage(ctx, testOrg, msgs[0].ID)
				if got := whatsapp.TrackingTokenFrom(m.Params["tracking_url"]); !strings.HasPrefix(got, "tok") {
					t.Fatalf("%s/%s/%s: tracking_url %q", mode, event, style, m.Params["tracking_url"])
				}
			}
		}
	}
}
