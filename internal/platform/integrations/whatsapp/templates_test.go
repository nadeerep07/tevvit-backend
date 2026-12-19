package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
)

func TestTemplateCatalogueFollowsMetaRules(t *testing.T) {
	if err := validateCatalogue(); err != nil {
		t.Fatal(err)
	}
	if n := len(MessageTemplates()); n != 15 {
		t.Fatalf("templates = %d, want 5 updates x 3 styles", n)
	}
	for _, tpl := range MessageTemplates() {
		req := tpl.CreateRequest()
		raw, _ := json.Marshal(req)
		if !strings.Contains(string(raw), `"category":"UTILITY"`) {
			t.Fatalf("%s must be a utility template: %s", tpl.Name, raw)
		}
		if strings.Contains(tpl.Example(), "{{") {
			t.Fatalf("%s example left a placeholder: %s", tpl.Name, tpl.Example())
		}
		if tpl.Style == StyleArabic && !HasArabic(tpl.Body) {
			t.Fatalf("%s should be Arabic", tpl.Name)
		}
	}
}

func TestTemplateKindForEvent(t *testing.T) {
	cases := map[string]TemplateKind{"WORK_ORDER_RECEIVED": KindReceived, "READY_FOR_COLLECTION": KindReady, "DELIVERED": KindHandedOver}
	for ev, want := range cases {
		if got, _ := TemplateKindForEvent(ev, false); got != want {
			t.Fatalf("%s = %s", ev, got)
		}
	}
	if got, _ := TemplateKindForEvent("QUOTATION_READY", false); got != KindQuote {
		t.Fatalf("first quotation = %s", got)
	}
	if got, _ := TemplateKindForEvent("QUOTATION_READY", true); got != KindExtraCharge {
		t.Fatalf("after an agreed price = %s, want extra charge", got)
	}
	if _, ok := TemplateKindForEvent("SOMETHING", false); ok {
		t.Fatal("unknown event matched")
	}
}

func TestRenderFillsValuesAndFallbacks(t *testing.T) {
	got, ok := RenderForEvent("READY_FOR_COLLECTION", false, "en", map[string]string{VarFirstName: "Omar", VarItem: "Galaxy S24", VarRef: "R-7", VarShop: "Fix It"})
	if !ok || got != "Hello Omar, good news: your Galaxy S24 (job R-7) is ready for collection at Fix It. See you soon." {
		t.Fatalf("render = %q", got)
	}
	got, _ = RenderForEvent("READY_FOR_COLLECTION", false, "en", map[string]string{VarItem: "Galaxy\n  S24"})
	if !strings.HasPrefix(got, "Hello there, good news: your Galaxy S24 (job -)") {
		t.Fatalf("fallbacks = %q", got)
	}
}

func baseRequest(event string, version int) integrations.NotificationRequest {
	return integrations.NotificationRequest{
		OrganizationID: "11111111-1111-4111-8111-111111111111", Event: integrations.BusinessEvent(event),
		Recipient: "+971501234567", ShopName: "Fix It", WorkOrderRef: "R-7",
		QuotationID: "22222222-2222-4222-8222-222222222222", QuotationVersion: version,
		MessageSummary: "Hello, see https://web.tevvit.com/t/tok_ABC-123 for details",
		Parameters: map[string]string{
			ParamTemplateStyle: "en", "customer_name": "Omar Ali", ParamItemName: "Galaxy S24",
			ParamWorkOrderID: "33333333-3333-4333-8333-333333333333", "amount_formatted": "AED 99.00",
		},
	}
}

func TestTemplateSendForBuildsButtons(t *testing.T) {
	send, ok, err := TemplateSendFor(baseRequest("WORK_ORDER_RECEIVED", 0))
	if err != nil || !ok || send.Template.Name != "tevvit_item_received" {
		t.Fatalf("received: %v %v %+v", ok, err, send.Template.Name)
	}
	if send.TrackingToken != "tok_ABC-123" {
		t.Fatalf("token = %q", send.TrackingToken)
	}
	if p := send.ButtonPayloads[ButtonCancelBooking]; p != "wo_cancel:11111111-1111-4111-8111-111111111111:33333333-3333-4333-8333-333333333333:v1" {
		t.Fatalf("cancel payload = %q", p)
	}
	payload, err := buildCatalogueTemplatePayload("971501234567", send)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(payload)
	for _, want := range []string{`"name":"tevvit_item_received"`, `"code":"en"`, `"text":"Omar"`, `{"index":"0","parameters":[{"payload":"wo_cancel:`, `"sub_type":"quick_reply"`, `{"index":"1","parameters":[{"text":"tok_ABC-123","type":"text"}],"sub_type":"url"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("payload missing %s: %s", want, raw)
		}
	}

	extra, _, err := TemplateSendFor(baseRequest("QUOTATION_READY", 3))
	if err != nil || extra.Template.Kind != KindExtraCharge {
		t.Fatalf("extra charge: %v %+v", err, extra.Template.Name)
	}
	if extra.ButtonPayloads[ButtonApprove] != "quote_approve:11111111-1111-4111-8111-111111111111:22222222-2222-4222-8222-222222222222:v3" ||
		!strings.HasPrefix(extra.ButtonPayloads[ButtonDecline], "quote_decline:") {
		t.Fatalf("quote payloads = %+v", extra.ButtonPayloads)
	}

	ar := baseRequest("DELIVERED", 0)
	ar.Parameters[ParamTemplateStyle] = "ar"
	if s, _, err := TemplateSendFor(ar); err != nil || s.Template.Language != "ar" {
		t.Fatalf("arabic: %v %+v", err, s.Template)
	}
}

func TestTemplateSendForEdgeCases(t *testing.T) {
	old := baseRequest("WORK_ORDER_RECEIVED", 0)
	delete(old.Parameters, ParamTemplateStyle)
	if _, ok, err := TemplateSendFor(old); ok || err != nil {
		t.Fatalf("messages without a style must use plain text: ok=%v err=%v", ok, err)
	}
	bad := baseRequest("WORK_ORDER_RECEIVED", 0)
	bad.Parameters[ParamTemplateStyle] = "fr"
	if _, ok, err := TemplateSendFor(bad); !ok || err == nil {
		t.Fatal("unknown style must fail visibly")
	}
	noLink := baseRequest("READY_FOR_COLLECTION", 0)
	noLink.MessageSummary = "no link here"
	send, _, err := TemplateSendFor(noLink)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildCatalogueTemplatePayload("971501234567", send); err == nil {
		t.Fatal("a template with a tracking button needs a token")
	}
}

func TestCancelPayloadRoundTrip(t *testing.T) {
	raw, err := EncodeCancelRequestPayload("org-1", "wo-1")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseButtonPayload(raw)
	if err != nil || p.Action != ActionCancelRequest || p.WorkOrderID != "wo-1" || p.QuotationID != "" {
		t.Fatalf("parsed %+v %v", p, err)
	}
}

// --- webhook answers ---

type fakeCancels struct {
	got []QuotationReply
	err error
}

func (f *fakeCancels) HandleCancelRequest(_ context.Context, r QuotationReply) error {
	f.got = append(f.got, r)
	return f.err
}

type fakeResponder struct{ sent []string }

func (f *fakeResponder) SendReply(_ context.Context, to, body string) (SendResult, error) {
	f.sent = append(f.sent, to+"|"+body)
	return SendResult{MessageID: "wamid.reply"}, nil
}

type fakeDirectory struct {
	claimed map[string]time.Time
	lookups int
}

func (f *fakeDirectory) ClaimReply(_ context.Context, key string, now time.Time, window time.Duration) (bool, error) {
	if at, ok := f.claimed[key]; ok && now.Sub(at) < window {
		return false, nil
	}
	f.claimed[key] = now
	return true, nil
}

func (f *fakeDirectory) HasReply(_ context.Context, key string) (bool, error) {
	_, ok := f.claimed[key]
	return ok, nil
}

func (f *fakeDirectory) ShopForCustomer(context.Context, string) (ShopContact, error) {
	f.lookups++
	return ShopContact{Name: "Fix It", Phone: "+971 4 000 0000"}, nil
}

func answeringHandler(now *time.Time) (WebhookHandler, *fakeReplies, *fakeCancels, *fakeResponder, *fakeDirectory) {
	r, c, resp := &fakeReplies{}, &fakeCancels{}, &fakeResponder{}
	dir := &fakeDirectory{claimed: map[string]time.Time{}}
	h := newTestHandler(&fakeDeliveries{}, r)
	h.CancelRequests, h.Responder, h.Directory = c, resp, dir
	h.Now = func() time.Time { return *now }
	return h, r, c, resp, dir
}

func messageBody(id, msgType, extra string) string {
	return fmt.Sprintf(`{"entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},"messages":[{"id":%q,"from":"971500000001","type":%q%s}]}}]}]}`, testPhone, id, msgType, extra)
}

func send(t *testing.T, h WebhookHandler, body string) {
	t.Helper()
	if code := post(h, body, ComputeSignature256([]byte(body), testSecret)); code != 200 {
		t.Fatalf("status = %d", code)
	}
}

func TestWebhookCancelTapIsRoutedAndConfirmedOnce(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	h, replies, cancels, resp, _ := answeringHandler(&now)
	body := messageBody("wamid.c1", "button", `,"button":{"payload":"wo_cancel:org:wo-9:v1","text":"Cancel booking"}`)
	send(t, h, body)
	send(t, h, body) // Meta redelivery
	if len(cancels.got) != 2 || cancels.got[0].Payload.WorkOrderID != "wo-9" || len(replies.got) != 0 {
		t.Fatalf("cancel routing: cancels=%+v replies=%d", cancels.got, len(replies.got))
	}
	if len(resp.sent) != 1 || !strings.Contains(resp.sent[0], "+971500000001|Your cancellation request has been sent") {
		t.Fatalf("answers = %q", resp.sent)
	}
}

func TestWebhookAnswersInTheButtonsLanguage(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	h, _, _, resp, _ := answeringHandler(&now)
	send(t, h, messageBody("wamid.a1", "button", `,"button":{"payload":"quote_approve:org:q:v1","text":"موافقة"}`))
	if len(resp.sent) != 1 || !HasArabic(resp.sent[0]) {
		t.Fatalf("answers = %q", resp.sent)
	}
}

func TestWebhookRejectedTapGetsNoticeButWrongSenderDoesNot(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	h, replies, _, resp, _ := answeringHandler(&now)
	replies.err = fmt.Errorf("%w: stale version", ErrReplyRejected)
	send(t, h, messageBody("wamid.r1", "button", `,"button":{"payload":"quote_approve:org:q:v1","text":"Approve"}`))
	replies.err = ErrReplyWrongSender
	send(t, h, messageBody("wamid.r2", "button", `,"button":{"payload":"quote_approve:org:q:v1","text":"Approve"}`))
	if len(resp.sent) != 1 || !strings.Contains(resp.sent[0], "no longer valid") {
		t.Fatalf("answers = %q", resp.sent)
	}
}

func TestWebhookTypedMessagesGetOneAnswerPerDay(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	h, _, _, resp, dir := answeringHandler(&now)
	send(t, h, messageBody("wamid.t1", "text", `,"text":{"body":"is my phone ready?"}`))
	send(t, h, messageBody("wamid.t2", "image", `,"image":{"id":"m1"}`))
	send(t, h, messageBody("wamid.t3", "reaction", `,"reaction":{"emoji":"👍"}`))
	if len(resp.sent) != 1 || !strings.Contains(resp.sent[0], "contact Fix It on +971 4 000 0000") || !HasArabic(resp.sent[0]) {
		t.Fatalf("answers = %q", resp.sent)
	}
	if strings.Contains(resp.sent[0], "is my phone ready") {
		t.Fatal("customer text must never be echoed or kept")
	}
	if dir.lookups != 1 {
		t.Fatalf("shop lookups = %d, want only when answering", dir.lookups)
	}
	now = now.Add(25 * time.Hour)
	send(t, h, messageBody("wamid.t4", "text", `,"text":{"body":"hello?"}`))
	if len(resp.sent) != 2 {
		t.Fatalf("a day later the customer should get one more answer, got %d", len(resp.sent))
	}
}

func TestWebhookWithoutResponderStillProcesses(t *testing.T) {
	r := &fakeReplies{}
	h := newTestHandler(&fakeDeliveries{}, r)
	body := messageBody("wamid.x", "button", `,"button":{"payload":"wo_cancel:org:wo:v1","text":"Cancel booking"}`)
	send(t, h, body) // no cancel handler: rejected, acknowledged, nothing sent
	if !errors.Is(fmt.Errorf("%w", ErrReplyWrongSender), ErrReplyRejected) {
		t.Fatal("wrong sender must be a rejection")
	}
}
