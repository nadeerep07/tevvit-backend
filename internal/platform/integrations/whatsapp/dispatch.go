package whatsapp

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
)

// Outbox parameters written by the customer message service and read here.
const (
	ParamTemplateStyle = "template_style"
	ParamWorkOrderID   = "work_order_id"
	ParamItemName      = "item_name"
	ParamTrackingToken = "tracking_token"
	ParamPriceKind     = "price_kind"
)

var trackingTokenRe = regexp.MustCompile(`/t/([A-Za-z0-9_-]{6,128})`)

// TrackingTokenFrom finds the tracking token in a tracking link or a message that contains one.
func TrackingTokenFrom(texts ...string) string {
	for _, t := range texts {
		if m := trackingTokenRe.FindStringSubmatch(t); m != nil {
			return m[1]
		}
	}
	return ""
}

// TemplateSendFor builds the catalogue template for a queued customer message. ok is false when
// the message has no template style (older messages), which are then sent as plain text.
func TemplateSendFor(req integrations.NotificationRequest) (send TemplateSend, ok bool, err error) {
	p := req.Parameters
	style := TemplateStyle(strings.TrimSpace(p[ParamTemplateStyle]))
	if style == "" {
		return TemplateSend{}, false, nil
	}
	if !ValidTemplateStyle(string(style)) {
		return TemplateSend{}, true, fmt.Errorf("unknown template style %q", style)
	}
	extra := req.QuotationVersion > 1 // messages queued by older versions do not say
	if v := p[ParamPriceKind]; v != "" {
		extra = v == "extra"
	}
	kind, known := TemplateKindForEvent(string(req.Event), extra)
	if !known {
		return TemplateSend{}, true, fmt.Errorf("no template for event %q", req.Event)
	}
	tpl, found := LookupTemplate(kind, style)
	if !found {
		return TemplateSend{}, true, fmt.Errorf("no %s template in style %s", kind, style)
	}
	send = TemplateSend{
		RecipientE164: req.Recipient,
		Template:      tpl,
		Vars: map[string]string{
			VarFirstName: FirstName(p["customer_name"]),
			VarShop:      req.ShopName,
			VarItem:      p[ParamItemName],
			VarRef:       req.WorkOrderRef,
			VarAmount:    p["amount_formatted"],
		},
		ButtonPayloads: map[ButtonKind]string{},
		TrackingToken:  strings.TrimSpace(p[ParamTrackingToken]),
	}
	if send.TrackingToken == "" {
		send.TrackingToken = TrackingTokenFrom(req.TrackingURL, req.MessageSummary)
	}
	for _, b := range tpl.QuickReplies() {
		var payload string
		switch b.Kind {
		case ButtonApprove:
			payload, err = EncodeButtonPayload(ActionQuoteApprove, req.OrganizationID, req.QuotationID, req.QuotationVersion)
		case ButtonDecline:
			payload, err = EncodeButtonPayload(ActionQuoteDecline, req.OrganizationID, req.QuotationID, req.QuotationVersion)
		case ButtonCancelBooking:
			payload, err = EncodeCancelRequestPayload(req.OrganizationID, p[ParamWorkOrderID])
		}
		if err != nil {
			return TemplateSend{}, true, fmt.Errorf("%s button: %w", b.Kind, err)
		}
		send.ButtonPayloads[b.Kind] = payload
	}
	return send, true, nil
}
