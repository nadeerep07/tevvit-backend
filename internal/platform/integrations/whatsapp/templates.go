package whatsapp

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Message template catalogue.
//
// Meta only delivers business-initiated messages (the customer has not written in the last 24
// hours) when they use a template Meta has approved. Every customer update Tevvit sends
// automatically therefore maps to one template here, in one of three wording styles the shop
// picks per update. The catalogue is the single source of truth: cmd/whatsapp-templates submits
// it to Meta, the worker fills it in when sending, and the apps show it as a preview.

// TemplateStyle is the wording a shop picks for an automatic update.
type TemplateStyle string

const (
	StyleEnglish      TemplateStyle = "en"
	StyleEnglishShort TemplateStyle = "en_short"
	StyleArabic       TemplateStyle = "ar"
)

// TemplateStyles lists the styles in the order the apps show them.
var TemplateStyles = []TemplateStyle{StyleEnglish, StyleEnglishShort, StyleArabic}

// ValidTemplateStyle reports whether s is a known style.
func ValidTemplateStyle(s string) bool {
	for _, st := range TemplateStyles {
		if string(st) == s {
			return true
		}
	}
	return false
}

// TemplateKind is the customer update a template is for. An extra charge is a revised quotation
// (version 2 and later) and has its own wording so the customer knows the cost is additional.
type TemplateKind string

const (
	KindReceived    TemplateKind = "received"
	KindQuote       TemplateKind = "quote"
	KindExtraCharge TemplateKind = "extra_charge"
	KindReady       TemplateKind = "ready"
	KindHandedOver  TemplateKind = "handed_over"
)

// Template variables, filled in per message.
const (
	VarFirstName = "first_name"
	VarShop      = "shop"
	VarItem      = "item"
	VarRef       = "ref"
	VarAmount    = "amount"
)

// ButtonKind says what a template button does.
type ButtonKind string

const (
	// ButtonCancelBooking asks the shop to cancel (staff confirm in Workspace).
	ButtonCancelBooking ButtonKind = "cancel_booking"
	ButtonApprove       ButtonKind = "approve"
	ButtonDecline       ButtonKind = "decline"
	// ButtonTrack opens the customer's tracking page: TrackingURLPrefix + token.
	ButtonTrack ButtonKind = "track"
)

// TemplateButton is one button in a template. Quick replies come first, then the link.
type TemplateButton struct {
	Kind ButtonKind
	Text string
}

// IsQuickReply reports whether the button sends a reply back to Tevvit.
func (b TemplateButton) IsQuickReply() bool { return b.Kind != ButtonTrack }

// MessageTemplate is one approved wording.
type MessageTemplate struct {
	Name     string
	Language string // Meta language code
	Kind     TemplateKind
	Style    TemplateStyle
	// Body uses {{1}}, {{2}}… in the order of Vars.
	Body    string
	Vars    []string
	Buttons []TemplateButton
}

// TrackingURLPrefix is the fixed part of the "Track repair" button; the token is appended.
// It must match TRACKING_BASE_URL in production.
const TrackingURLPrefix = "https://web.tevvit.com/t/"

// Examples Meta needs to review each template.
var templateExamples = map[string]string{
	VarFirstName: "Aisha",
	VarShop:      "BURJ SALALA MOBILES",
	VarItem:      "iPhone 15",
	VarRef:       "BSM-0042",
	VarAmount:    "AED 250.00",
}

const exampleTrackingToken = "AbC123xYz"

var templateCatalogue = []MessageTemplate{
	// Item received: the customer may still cancel before work starts.
	{Name: "tevvit_item_received", Language: "en", Kind: KindReceived, Style: StyleEnglish,
		Body:    "Hello {{1}}, {{2}} has received your {{3}}. Your job number is {{4}}. You can follow the repair with the button below.",
		Vars:    []string{VarFirstName, VarShop, VarItem, VarRef},
		Buttons: []TemplateButton{{ButtonCancelBooking, "Cancel booking"}, {ButtonTrack, "Track repair"}}},
	{Name: "tevvit_item_received_short", Language: "en", Kind: KindReceived, Style: StyleEnglishShort,
		Body:    "Hi {{1}}, we received your {{2}} at {{3}}. Job no. {{4}}, tap below to track it.",
		Vars:    []string{VarFirstName, VarItem, VarShop, VarRef},
		Buttons: []TemplateButton{{ButtonCancelBooking, "Cancel booking"}, {ButtonTrack, "Track repair"}}},
	{Name: "tevvit_item_received_ar", Language: "ar", Kind: KindReceived, Style: StyleArabic,
		Body:    "مرحباً {{1}}، استلم {{2}} جهازك {{3}}. رقم الطلب {{4}}. يمكنك متابعة الإصلاح من الزر أدناه.",
		Vars:    []string{VarFirstName, VarShop, VarItem, VarRef},
		Buttons: []TemplateButton{{ButtonCancelBooking, "إلغاء الحجز"}, {ButtonTrack, "تتبع الإصلاح"}}},

	// Quotation: nothing starts without the customer's yes.
	{Name: "tevvit_quote_ready", Language: "en", Kind: KindQuote, Style: StyleEnglish,
		Body:    "Hello {{1}}, the quotation for your {{2}} (job {{3}}) is ready. The total is {{4}}. Please tap Approve or Decline below.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarAmount},
		Buttons: []TemplateButton{{ButtonApprove, "Approve"}, {ButtonDecline, "Decline"}, {ButtonTrack, "View details"}}},
	{Name: "tevvit_quote_ready_short", Language: "en", Kind: KindQuote, Style: StyleEnglishShort,
		Body:    "Hi {{1}}, quote for your {{2}} (job {{3}}) is {{4}}. Approve or decline below.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarAmount},
		Buttons: []TemplateButton{{ButtonApprove, "Approve"}, {ButtonDecline, "Decline"}, {ButtonTrack, "View details"}}},
	{Name: "tevvit_quote_ready_ar", Language: "ar", Kind: KindQuote, Style: StyleArabic,
		Body:    "مرحباً {{1}}، عرض السعر لإصلاح {{2}} (رقم الطلب {{3}}) جاهز. الإجمالي {{4}}. يرجى الموافقة أو الرفض من الأزرار أدناه.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarAmount},
		Buttons: []TemplateButton{{ButtonApprove, "موافقة"}, {ButtonDecline, "رفض"}, {ButtonTrack, "عرض التفاصيل"}}},

	// Extra charge found during the repair (revised quotation).
	{Name: "tevvit_extra_charge", Language: "en", Kind: KindExtraCharge, Style: StyleEnglish,
		Body:    "Hello {{1}}, while repairing your {{2}} (job {{3}}) we found that extra work is needed. The new total is {{4}}. Do you approve the extra charge?",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarAmount},
		Buttons: []TemplateButton{{ButtonApprove, "Approve extra"}, {ButtonDecline, "Decline"}, {ButtonTrack, "View details"}}},
	{Name: "tevvit_extra_charge_short", Language: "en", Kind: KindExtraCharge, Style: StyleEnglishShort,
		Body:    "Hi {{1}}, extra work is needed on your {{2}} (job {{3}}). New total {{4}}. Do you approve?",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarAmount},
		Buttons: []TemplateButton{{ButtonApprove, "Approve extra"}, {ButtonDecline, "Decline"}, {ButtonTrack, "View details"}}},
	{Name: "tevvit_extra_charge_ar", Language: "ar", Kind: KindExtraCharge, Style: StyleArabic,
		Body:    "مرحباً {{1}}، أثناء إصلاح {{2}} (رقم الطلب {{3}}) تبيّن أن هناك عملاً إضافياً مطلوباً. الإجمالي الجديد {{4}}. هل توافق على التكلفة الإضافية؟",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarAmount},
		Buttons: []TemplateButton{{ButtonApprove, "موافقة على الإضافة"}, {ButtonDecline, "رفض"}, {ButtonTrack, "عرض التفاصيل"}}},

	// Ready for collection: information only.
	{Name: "tevvit_ready_for_collection", Language: "en", Kind: KindReady, Style: StyleEnglish,
		Body:    "Hello {{1}}, good news: your {{2}} (job {{3}}) is ready for collection at {{4}}. See you soon.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarShop},
		Buttons: []TemplateButton{{ButtonTrack, "Track repair"}}},
	{Name: "tevvit_ready_for_collection_short", Language: "en", Kind: KindReady, Style: StyleEnglishShort,
		Body:    "Hi {{1}}, your {{2}} (job {{3}}) is ready to collect at {{4}}. Thank you.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarShop},
		Buttons: []TemplateButton{{ButtonTrack, "Track repair"}}},
	{Name: "tevvit_ready_for_collection_ar", Language: "ar", Kind: KindReady, Style: StyleArabic,
		Body:    "مرحباً {{1}}، يسعدنا إبلاغك بأن جهازك {{2}} (رقم الطلب {{3}}) أصبح جاهزاً للاستلام من {{4}}. نحن بانتظارك، شكراً لك.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarShop},
		Buttons: []TemplateButton{{ButtonTrack, "تتبع الإصلاح"}}},

	// Handed over: information only.
	{Name: "tevvit_handed_over", Language: "en", Kind: KindHandedOver, Style: StyleEnglish,
		Body:    "Hello {{1}}, your {{2}} (job {{3}}) has been handed over. Thank you for choosing {{4}}, please keep this message for your records.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarShop},
		Buttons: []TemplateButton{{ButtonTrack, "View details"}}},
	{Name: "tevvit_handed_over_short", Language: "en", Kind: KindHandedOver, Style: StyleEnglishShort,
		Body:    "Hi {{1}}, your {{2}} (job {{3}}) has been collected from {{4}}. Thank you for your visit, we hope to see you again.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarShop},
		Buttons: []TemplateButton{{ButtonTrack, "View details"}}},
	{Name: "tevvit_handed_over_ar", Language: "ar", Kind: KindHandedOver, Style: StyleArabic,
		Body:    "مرحباً {{1}}، تم تسليم جهازك {{2}} (رقم الطلب {{3}}). شكراً لاختيارك {{4}}، يرجى الاحتفاظ بهذه الرسالة.",
		Vars:    []string{VarFirstName, VarItem, VarRef, VarShop},
		Buttons: []TemplateButton{{ButtonTrack, "عرض التفاصيل"}}},
}

// MessageTemplates returns the whole catalogue.
func MessageTemplates() []MessageTemplate {
	out := make([]MessageTemplate, len(templateCatalogue))
	copy(out, templateCatalogue)
	return out
}

// LookupTemplate returns the template for a kind and style.
func LookupTemplate(kind TemplateKind, style TemplateStyle) (MessageTemplate, bool) {
	for _, t := range templateCatalogue {
		if t.Kind == kind && t.Style == style {
			return t, true
		}
	}
	return MessageTemplate{}, false
}

// TemplateKindForEvent maps a customer message event to a template kind. A quotation with
// version 2 or later is an extra charge.
func TemplateKindForEvent(event string, quotationVersion int) (TemplateKind, bool) {
	switch event {
	case "WORK_ORDER_RECEIVED":
		return KindReceived, true
	case "QUOTATION_READY":
		if quotationVersion > 1 {
			return KindExtraCharge, true
		}
		return KindQuote, true
	case "READY_FOR_COLLECTION":
		return KindReady, true
	case "DELIVERED":
		return KindHandedOver, true
	}
	return "", false
}

// FirstName returns the first word of a full name.
func FirstName(full string) string {
	full = strings.TrimSpace(full)
	if i := strings.IndexAny(full, " \t"); i > 0 {
		return full[:i]
	}
	return full
}

// templateFallbacks keep a message readable when a value is missing; Meta rejects empty values.
var templateFallbacks = map[TemplateStyle]map[string]string{
	StyleEnglish:      {VarFirstName: "there", VarShop: "our shop", VarItem: "item", VarRef: "-", VarAmount: "-"},
	StyleEnglishShort: {VarFirstName: "there", VarShop: "our shop", VarItem: "item", VarRef: "-", VarAmount: "-"},
	StyleArabic:       {VarFirstName: "عميلنا", VarShop: "المحل", VarItem: "", VarRef: "-", VarAmount: "-"},
}

// Values returns the body values in {{n}} order, with fallbacks for anything missing.
// Meta rejects values containing new lines, tabs or more than four spaces in a row.
func (t MessageTemplate) Values(vars map[string]string) []string {
	out := make([]string, len(t.Vars))
	for i, name := range t.Vars {
		v := strings.Join(strings.Fields(vars[name]), " ")
		if v == "" {
			v = templateFallbacks[t.Style][name]
		}
		if v == "" {
			v = "-"
		}
		out[i] = v
	}
	return out
}

var placeholderRe = regexp.MustCompile(`\{\{(\d+)\}\}`)

// Render fills the body for previews and for the shop's record of what was sent.
func (t MessageTemplate) Render(vars map[string]string) string {
	values := t.Values(vars)
	return placeholderRe.ReplaceAllStringFunc(t.Body, func(m string) string {
		var n int
		_, _ = fmt.Sscanf(m, "{{%d}}", &n)
		if n >= 1 && n <= len(values) {
			return values[n-1]
		}
		return m
	})
}

// Example renders the template with Meta review examples.
func (t MessageTemplate) Example() string { return t.Render(templateExamples) }

// QuickReplies returns the quick-reply buttons in order.
func (t MessageTemplate) QuickReplies() []TemplateButton {
	var out []TemplateButton
	for _, b := range t.Buttons {
		if b.IsQuickReply() {
			out = append(out, b)
		}
	}
	return out
}

// HasTrackButton reports whether the template ends with the tracking link button.
func (t MessageTemplate) HasTrackButton() bool {
	for _, b := range t.Buttons {
		if b.Kind == ButtonTrack {
			return true
		}
	}
	return false
}

// CreateRequest is the body for POST /{whatsapp-business-account-id}/message_templates.
func (t MessageTemplate) CreateRequest() map[string]any {
	examples := make([]string, len(t.Vars))
	for i, v := range t.Vars {
		examples[i] = templateExamples[v]
	}
	components := []map[string]any{{
		"type":    "BODY",
		"text":    t.Body,
		"example": map[string]any{"body_text": [][]string{examples}},
	}}
	if len(t.Buttons) > 0 {
		buttons := make([]map[string]any, 0, len(t.Buttons))
		for _, b := range t.Buttons {
			if b.Kind == ButtonTrack {
				buttons = append(buttons, map[string]any{
					"type": "URL", "text": b.Text, "url": TrackingURLPrefix + "{{1}}",
					"example": []string{TrackingURLPrefix + exampleTrackingToken},
				})
				continue
			}
			buttons = append(buttons, map[string]any{"type": "QUICK_REPLY", "text": b.Text})
		}
		components = append(components, map[string]any{"type": "BUTTONS", "buttons": buttons})
	}
	return map[string]any{
		"name":       t.Name,
		"language":   t.Language,
		"category":   "UTILITY",
		"components": components,
	}
}

// TemplatePreviews maps kind → style → example text, for the apps.
func TemplatePreviews() map[TemplateKind]map[TemplateStyle]string {
	out := map[TemplateKind]map[TemplateStyle]string{}
	for _, t := range templateCatalogue {
		if out[t.Kind] == nil {
			out[t.Kind] = map[TemplateStyle]string{}
		}
		out[t.Kind][t.Style] = t.Example()
	}
	return out
}

// validateCatalogue checks the rules Meta enforces, so a bad edit fails tests rather than review.
func validateCatalogue() error {
	names := map[string]bool{}
	seen := map[string]bool{}
	for _, t := range templateCatalogue {
		if names[t.Name] {
			return fmt.Errorf("%s: duplicate name", t.Name)
		}
		names[t.Name] = true
		key := string(t.Kind) + "/" + string(t.Style)
		if seen[key] {
			return fmt.Errorf("%s: duplicate kind/style %s", t.Name, key)
		}
		seen[key] = true
		if !regexp.MustCompile(`^[a-z0-9_]{1,512}$`).MatchString(t.Name) {
			return fmt.Errorf("%s: name must be lowercase letters, digits and underscores", t.Name)
		}
		body := strings.TrimSpace(t.Body)
		if strings.HasPrefix(body, "{{") || strings.HasSuffix(strings.TrimRight(body, ".?!،؟ "), "}}") {
			return fmt.Errorf("%s: body must not start or end with a variable", t.Name)
		}
		got := placeholderRe.FindAllStringSubmatch(body, -1)
		if len(got) != len(t.Vars) {
			return fmt.Errorf("%s: %d placeholders for %d variables", t.Name, len(got), len(t.Vars))
		}
		for i, m := range got {
			if m[1] != fmt.Sprint(i+1) {
				return fmt.Errorf("%s: placeholders must be {{1}}..{{n}} in order", t.Name)
			}
		}
		if strings.Contains(body, "}} {{") || strings.Contains(body, "}}{{") {
			return fmt.Errorf("%s: two variables next to each other", t.Name)
		}
		if len([]rune(body)) > 1024 {
			return fmt.Errorf("%s: body too long", t.Name)
		}
		trackSeen := false
		for _, b := range t.Buttons {
			if len([]rune(b.Text)) > 25 || strings.TrimSpace(b.Text) == "" {
				return fmt.Errorf("%s: button %q must be 1-25 characters", t.Name, b.Text)
			}
			if b.Kind == ButtonTrack {
				trackSeen = true
			} else if trackSeen {
				return fmt.Errorf("%s: quick replies must come before the link button", t.Name)
			}
		}
	}
	for _, kind := range []TemplateKind{KindReceived, KindQuote, KindExtraCharge, KindReady, KindHandedOver} {
		for _, st := range TemplateStyles {
			if !seen[string(kind)+"/"+string(st)] {
				return fmt.Errorf("missing template for %s/%s", kind, st)
			}
		}
	}
	return nil
}

// TemplateNames returns all names, sorted.
func TemplateNames() []string {
	out := make([]string, 0, len(templateCatalogue))
	for _, t := range templateCatalogue {
		out = append(out, t.Name)
	}
	sort.Strings(out)
	return out
}

// RenderForEvent fills the approved wording for a customer message event and style, for the
// shop's record and previews. ok is false for unknown events or styles.
func RenderForEvent(event string, quotationVersion int, style string, vars map[string]string) (string, bool) {
	kind, ok := TemplateKindForEvent(event, quotationVersion)
	if !ok {
		return "", false
	}
	t, ok := LookupTemplate(kind, TemplateStyle(style))
	if !ok {
		return "", false
	}
	return t.Render(vars), true
}

// TemplatePreview is an example of one template for the apps: its text and button labels.
type TemplatePreview struct {
	Text    string   `json:"text"`
	Buttons []string `json:"buttons"`
}

// PreviewsByKind returns kind → style → example, with plain string keys, for the apps.
func PreviewsByKind() map[string]map[string]TemplatePreview {
	out := map[string]map[string]TemplatePreview{}
	for _, t := range templateCatalogue {
		if out[string(t.Kind)] == nil {
			out[string(t.Kind)] = map[string]TemplatePreview{}
		}
		buttons := make([]string, 0, len(t.Buttons))
		for _, b := range t.Buttons {
			buttons = append(buttons, b.Text)
		}
		out[string(t.Kind)][string(t.Style)] = TemplatePreview{Text: t.Example(), Buttons: buttons}
	}
	return out
}
