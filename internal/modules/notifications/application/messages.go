package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
)

// Customer message events, matching the work order milestones.
const (
	EventWorkOrderReceived  = "WORK_ORDER_RECEIVED"
	EventQuotationReady     = "QUOTATION_READY"
	EventReadyForCollection = "READY_FOR_COLLECTION"
	EventDelivered          = "DELIVERED"
)

// MessageEvents lists the configurable events in display order.
var MessageEvents = []string{EventWorkOrderReceived, EventQuotationReady, EventReadyForCollection, EventDelivered}

// MessageMode controls what happens when an event occurs.
type MessageMode string

const (
	// ModeAuto sends without asking (once WhatsApp Business is connected; until then it behaves like ModeAsk).
	ModeAuto MessageMode = "AUTO"
	// ModeAsk prepares the message and waits for staff to press Send or Skip.
	ModeAsk MessageMode = "ASK"
	// ModeOff never creates a message.
	ModeOff MessageMode = "OFF"
)

// Message statuses stored in notification_outbox.status.
const (
	MessageAwaitingReview = "AWAITING_REVIEW"
	MessagePending        = "PENDING"
	MessageSentManually   = "SENT_MANUALLY"
	MessageSkipped        = "SKIPPED"
)

// MaxExtraNoteLength bounds the shop's own sentence appended to a message.
const MaxExtraNoteLength = 300

// MaxMessageLength bounds a staff-edited message body.
const MaxMessageLength = 1000

// TrackingLinkPlaceholder is replaced with a fresh tracking link when the message is sent.
const TrackingLinkPlaceholder = "{tracking_link}"

// MessageSetting is the shop's choice for one event.
type MessageSetting struct {
	Event     string      `json:"event"`
	Mode      MessageMode `json:"mode"`
	ExtraNote string      `json:"extra_note"`
	// Style is the approved wording used when the message is sent automatically:
	// "en" (English), "en_short" (English, short) or "ar" (Arabic).
	Style string `json:"style"`
}

// Template styles a shop can pick for automatic messages.
const (
	StyleEnglish      = "en"
	StyleEnglishShort = "en_short"
	StyleArabic       = "ar"
)

// MessageStyles lists the styles in display order.
var MessageStyles = []string{StyleEnglish, StyleEnglishShort, StyleArabic}

func validStyle(s string) bool {
	for _, st := range MessageStyles {
		if st == s {
			return true
		}
	}
	return false
}

// Send channels a member of staff can choose for a message awaiting review.
const (
	ViaAutomatic = "automatic"
	ViaPhone     = "phone"
)

// CustomerMessage is one message to a customer, waiting for review or already handled.
type CustomerMessage struct {
	ID            string `json:"id"`
	Event         string `json:"event"`
	WorkOrderID   string `json:"work_order_id"`
	WorkOrderRef  string `json:"work_order_ref"`
	CustomerName  string `json:"customer_name"`
	RecipientE164 string `json:"recipient_e164"`
	Text          string `json:"text"`
	Status        string `json:"status"`
	// DeliveryStatus is what WhatsApp reported after sending: SENT, DELIVERED or READ.
	DeliveryStatus string     `json:"delivery_status,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ReviewedAt     *time.Time `json:"reviewed_at,omitempty"`
	// AutomaticText is what the customer receives if the message is sent automatically
	// (the shop's approved wording); empty when automatic sending is not available.
	AutomaticText string `json:"automatic_text,omitempty"`
	// Params are the values stored with the message (never sent to the apps).
	Params map[string]string `json:"-"`
}

// NewCustomerMessage is written when an event produces a message.
type NewCustomerMessage struct {
	IdempotencyKey string
	Event          string
	WorkOrderID    string
	WorkOrderRef   string
	CustomerName   string
	RecipientE164  string
	Text           string
	Status         string
	Params         map[string]string
	CreatedAt      time.Time
}

// MessageFilter narrows message listings.
type MessageFilter struct {
	WorkOrderID string
	Status      string
	Limit       int
}

// MessageStore persists settings and messages in the shop's tenant schema.
type MessageStore interface {
	GetMessageSettings(ctx context.Context, organizationID string) (map[string]MessageSetting, error)
	SaveMessageSettings(ctx context.Context, organizationID string, settings []MessageSetting, actorUserID string, now time.Time) error
	// CreateCustomerMessage is idempotent on IdempotencyKey (returns created=false for a repeat).
	CreateCustomerMessage(ctx context.Context, organizationID string, m NewCustomerMessage) (CustomerMessage, bool, error)
	ListCustomerMessages(ctx context.Context, organizationID string, f MessageFilter) ([]CustomerMessage, error)
	GetCustomerMessage(ctx context.Context, organizationID, messageID string) (CustomerMessage, error)
	// ResolveCustomerMessage moves an AWAITING_REVIEW message to status; domain.ErrMessageNotAwaitingReview otherwise.
	// params are merged into the stored delivery parameters.
	ResolveCustomerMessage(ctx context.Context, organizationID, messageID, status, text string, params map[string]string, actorUserID string, now time.Time) (CustomerMessage, error)
}

// MessageCustomer is the customer data a message needs.
type MessageCustomer struct {
	FullName        string
	PhoneE164       string
	WhatsAppConsent bool
}

// MessageDeps are the lookups the messenger needs from other modules.
type MessageDeps struct {
	Customer     func(ctx context.Context, organizationID, customerID string) (*MessageCustomer, error)
	ShopName     func(ctx context.Context, organizationID string) string
	TrackingLink func(ctx context.Context, organizationID, workOrderID, actorUserID string) (string, error)
	// AutoSendAvailable reports whether WhatsApp Business (Meta) sending is configured.
	AutoSendAvailable bool
	// RenderTemplate fills the approved wording for an event and style (quotation version 2+ is
	// an extra charge). vars use the keys first_name, shop, item, ref, amount.
	RenderTemplate func(event string, extraCharge bool, style string, vars map[string]string) (string, bool)
	// TemplatePreviews returns kind → style → example for the settings screen. The values are
	// JSON-ready (text and button labels).
	TemplatePreviews func() any
	Logger           *slog.Logger
}

// ParamPriceKind tells the sender which wording a price message uses: "first" or "extra".
const ParamPriceKind = "price_kind"

// MessageEventInput is a committed work order milestone.
type MessageEventInput struct {
	Event            string
	WorkOrderID      string
	ReferenceID      string
	CustomerID       string
	ItemName         string
	ActorUserID      string
	QuotationID      string
	QuotationVersion int
	QuoteTotalMinor  int64
	Currency         string
	// ExtraCharge is true when the customer had already agreed to a price for this order.
	ExtraCharge bool
	// WhatsAppMode of the work order: "DISABLED" sends nothing, "MANUAL" never sends without review.
	WhatsAppMode string
}

// WithMessages enables customer messages.
func (s *Service) WithMessages(store MessageStore, deps MessageDeps) *Service {
	s.messages = store
	s.msgDeps = deps
	if s.msgDeps.Logger == nil {
		s.msgDeps.Logger = slog.Default()
	}
	return s
}

// AutoSendAvailable reports whether automatic WhatsApp sending is configured.
func (s *Service) AutoSendAvailable() bool { return s.msgDeps.AutoSendAvailable }

// DefaultMessageSettings: nothing is ever sent without a person pressing Send, except that
// "Delivered" is off because staff are usually talking to the customer at that moment.
func DefaultMessageSettings() map[string]MessageSetting {
	return map[string]MessageSetting{
		EventWorkOrderReceived:  {Event: EventWorkOrderReceived, Mode: ModeAsk, Style: StyleEnglish},
		EventQuotationReady:     {Event: EventQuotationReady, Mode: ModeAsk, Style: StyleEnglish},
		EventReadyForCollection: {Event: EventReadyForCollection, Mode: ModeAsk, Style: StyleEnglish},
		EventDelivered:          {Event: EventDelivered, Mode: ModeOff, Style: StyleEnglish},
	}
}

func (s *Service) requireMessages() error {
	if s.messages == nil {
		return domain.ErrMessagesUnavailable
	}
	return nil
}

// GetMessageSettings returns the shop's settings for every event (defaults filled in).
func (s *Service) GetMessageSettings(ctx context.Context, organizationID string) ([]MessageSetting, error) {
	if err := s.requireMessages(); err != nil {
		return nil, err
	}
	stored, err := s.messages.GetMessageSettings(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	defaults := DefaultMessageSettings()
	out := make([]MessageSetting, 0, len(MessageEvents))
	for _, ev := range MessageEvents {
		if st, ok := stored[ev]; ok {
			if !validStyle(st.Style) {
				st.Style = StyleEnglish
			}
			out = append(out, st)
		} else {
			out = append(out, defaults[ev])
		}
	}
	return out, nil
}

// SaveMessageSettings validates and stores the shop's choices.
func (s *Service) SaveMessageSettings(ctx context.Context, organizationID string, in []MessageSetting, actorUserID string) ([]MessageSetting, error) {
	if err := s.requireMessages(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	clean := make([]MessageSetting, 0, len(in))
	for _, st := range in {
		st.Event = strings.ToUpper(strings.TrimSpace(st.Event))
		if _, ok := DefaultMessageSettings()[st.Event]; !ok {
			return nil, fmt.Errorf("%w: unknown message %q", domain.ErrInvalidMessageSettings, st.Event)
		}
		if seen[st.Event] {
			return nil, fmt.Errorf("%w: %s listed twice", domain.ErrInvalidMessageSettings, st.Event)
		}
		seen[st.Event] = true
		st.Mode = MessageMode(strings.ToUpper(string(st.Mode)))
		if st.Mode != ModeAuto && st.Mode != ModeAsk && st.Mode != ModeOff {
			return nil, fmt.Errorf("%w: mode must be AUTO, ASK or OFF", domain.ErrInvalidMessageSettings)
		}
		st.Style = strings.TrimSpace(st.Style)
		if st.Style == "" {
			st.Style = StyleEnglish
		}
		if !validStyle(st.Style) {
			return nil, fmt.Errorf("%w: wording must be en, en_short or ar", domain.ErrInvalidMessageSettings)
		}
		st.ExtraNote = strings.TrimSpace(st.ExtraNote)
		if utf8.RuneCountInString(st.ExtraNote) > MaxExtraNoteLength {
			return nil, fmt.Errorf("%w: extra note is limited to %d characters", domain.ErrInvalidMessageSettings, MaxExtraNoteLength)
		}
		clean = append(clean, st)
	}
	if err := s.messages.SaveMessageSettings(ctx, organizationID, clean, actorUserID, s.now().UTC()); err != nil {
		return nil, err
	}
	return s.GetMessageSettings(ctx, organizationID)
}

// RenderMessage builds the message text for an event. firstName and the shop name personalise it.
func RenderMessage(event, shopName, customerName, ref, itemName, amount, extraNote string) string {
	first := strings.TrimSpace(customerName)
	if i := strings.IndexAny(first, " \t"); i > 0 {
		first = first[:i]
	}
	greeting := "Hello"
	if first != "" {
		greeting = "Hello " + first
	}
	shop := strings.TrimSpace(shopName)
	if shop == "" {
		shop = "our shop"
	}
	item := strings.TrimSpace(itemName)
	if item == "" {
		item = "your item"
	}
	var body string
	switch event {
	case EventWorkOrderReceived:
		body = fmt.Sprintf("%s, %s has received %s. Your job number is %s. Follow the progress here: %s", greeting, shop, item, ref, TrackingLinkPlaceholder)
	case EventQuotationReady:
		price := ""
		if amount != "" {
			price = " The total is " + amount + "."
		}
		body = fmt.Sprintf("%s, the quotation for %s (job %s) is ready.%s Please review and approve it here: %s", greeting, item, ref, price, TrackingLinkPlaceholder)
	case EventReadyForCollection:
		body = fmt.Sprintf("%s, good news: %s (job %s) is ready for collection at %s.", greeting, item, ref, shop)
	case EventDelivered:
		body = fmt.Sprintf("%s, thank you for choosing %s. %s (job %s) has been handed over.", greeting, shop, item, ref)
	default:
		body = fmt.Sprintf("%s, there is an update on job %s from %s.", greeting, ref, shop)
	}
	if note := strings.TrimSpace(extraNote); note != "" {
		body += "\n\n" + note
	}
	return body
}

// FormatMinorAmount renders 12345 AED as "AED 123.45" (2-decimal currencies only; others as whole units).
func FormatMinorAmount(minor int64, currency string) string {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		return ""
	}
	switch currency {
	case "JPY", "KRW":
		return fmt.Sprintf("%s %d", currency, minor)
	case "BHD", "KWD", "OMR":
		return fmt.Sprintf("%s %d.%03d", currency, minor/1000, abs64(minor%1000))
	}
	return fmt.Sprintf("%s %d.%02d", currency, minor/100, abs64(minor%100))
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// NotifyWorkOrderEvent creates the message for a milestone according to the shop's settings.
// Errors are logged, never returned: a message problem must not break the work order.
func (s *Service) NotifyWorkOrderEvent(ctx context.Context, organizationID string, ev MessageEventInput) {
	if s.messages == nil {
		return
	}
	log := s.msgDeps.Logger.With("organization_id", organizationID, "work_order_id", ev.WorkOrderID, "event", ev.Event)
	settings, err := s.GetMessageSettings(ctx, organizationID)
	if err != nil {
		log.Warn("customer message skipped: settings unavailable", "error", err)
		return
	}
	var setting MessageSetting
	for _, st := range settings {
		if st.Event == ev.Event {
			setting = st
		}
	}
	if setting.Event == "" || setting.Mode == ModeOff {
		return
	}
	switch strings.ToUpper(strings.TrimSpace(ev.WhatsAppMode)) {
	case "DISABLED":
		return
	case "MANUAL":
		setting.Mode = ModeAsk
	}
	if s.msgDeps.Customer == nil {
		return
	}
	cust, err := s.msgDeps.Customer(ctx, organizationID, ev.CustomerID)
	if err != nil || cust == nil {
		log.Warn("customer message skipped: customer unavailable", "error", err)
		return
	}
	// The customer's own choice always wins over the shop's settings.
	if !cust.WhatsAppConsent || strings.TrimSpace(cust.PhoneE164) == "" {
		return
	}
	shop := ""
	if s.msgDeps.ShopName != nil {
		shop = s.msgDeps.ShopName(ctx, organizationID)
	}
	amount := ""
	if ev.Event == EventQuotationReady {
		amount = FormatMinorAmount(ev.QuoteTotalMinor, ev.Currency)
	}
	text := RenderMessage(ev.Event, shop, cust.FullName, ev.ReferenceID, ev.ItemName, amount, setting.ExtraNote)

	status := MessageAwaitingReview
	if setting.Mode == ModeAuto && s.msgDeps.AutoSendAvailable {
		status = MessagePending
	}
	key := "msg:" + ev.Event + ":" + ev.WorkOrderID
	if ev.QuotationID != "" {
		key += fmt.Sprintf(":%s:v%d", ev.QuotationID, ev.QuotationVersion)
	}
	params := map[string]string{
		"shop_name":      shop,
		"work_order_ref": ev.ReferenceID,
		"customer_name":  cust.FullName,
		"work_order_id":  ev.WorkOrderID,
		"item_name":      ev.ItemName,
	}
	if ev.QuotationID != "" {
		params["quotation_id"] = ev.QuotationID
		params["quotation_version"] = fmt.Sprint(ev.QuotationVersion)
		params["amount_formatted"] = amount
		params[ParamPriceKind] = "first"
		if ev.ExtraCharge {
			params[ParamPriceKind] = "extra"
		}
	}
	if status == MessagePending {
		text = s.fillTrackingLink(ctx, organizationID, ev.WorkOrderID, ev.ActorUserID, text)
		params["message_summary"] = text
		// Sent automatically: the customer receives the shop's approved wording.
		if auto, ok := s.automaticText(ev.Event, params, setting.Style); ok {
			params["template_style"] = setting.Style
			params["tracking_url"] = s.templateTrackingURL(ctx, organizationID, ev.WorkOrderID, ev.ActorUserID, text)
			text = auto
		}
	}
	if _, _, err := s.messages.CreateCustomerMessage(ctx, organizationID, NewCustomerMessage{
		IdempotencyKey: key, Event: ev.Event, WorkOrderID: ev.WorkOrderID, WorkOrderRef: ev.ReferenceID,
		CustomerName: cust.FullName, RecipientE164: cust.PhoneE164, Text: text, Status: status,
		Params: params, CreatedAt: s.now().UTC(),
	}); err != nil {
		log.Warn("customer message could not be saved", "error", err)
	}
}

// automaticText renders the approved wording for a message's stored values.
func (s *Service) automaticText(event string, params map[string]string, style string) (string, bool) {
	if s.msgDeps.RenderTemplate == nil || !s.msgDeps.AutoSendAvailable {
		return "", false
	}
	version := 0
	_, _ = fmt.Sscan(params["quotation_version"], &version)
	extra := version > 1 // older stored messages do not say
	if kind := params[ParamPriceKind]; kind != "" {
		extra = kind == "extra"
	}
	first := strings.TrimSpace(params["customer_name"])
	if i := strings.IndexAny(first, " \t"); i > 0 {
		first = first[:i]
	}
	return s.msgDeps.RenderTemplate(event, extra, style, map[string]string{
		"first_name": first,
		"shop":       params["shop_name"],
		"item":       params["item_name"],
		"ref":        params["work_order_ref"],
		"amount":     params["amount_formatted"],
	})
}

// templateTrackingURL returns the tracking link for the template's link button. Every approved
// wording has that button, but only some texts contain the link, so one is created when missing.
func (s *Service) templateTrackingURL(ctx context.Context, orgID, workOrderID, actorUserID, text string) string {
	if link := extractTrackingLink(text); link != "" {
		return link
	}
	return extractTrackingLink(s.fillTrackingLink(ctx, orgID, workOrderID, actorUserID, TrackingLinkPlaceholder))
}

// extractTrackingLink returns the first tracking link in text, ignoring other links (such as a
// map link in the shop's own sentence).
func extractTrackingLink(text string) string {
	for _, f := range strings.Fields(text) {
		if (strings.HasPrefix(f, "https://") || strings.HasPrefix(f, "http://")) && strings.Contains(f, "/t/") {
			return strings.TrimRight(f, ".,;)")
		}
	}
	return ""
}

// styleFor returns the shop's wording for an event.
func (s *Service) styleFor(ctx context.Context, organizationID, event string) string {
	settings, err := s.GetMessageSettings(ctx, organizationID)
	if err == nil {
		for _, st := range settings {
			if st.Event == event && validStyle(st.Style) {
				return st.Style
			}
		}
	}
	return StyleEnglish
}

// withAutomaticText fills AutomaticText on messages still waiting for review.
func (s *Service) withAutomaticText(ctx context.Context, organizationID string, items []CustomerMessage) []CustomerMessage {
	styles := map[string]string{}
	for i := range items {
		m := &items[i]
		if m.Status != MessageAwaitingReview {
			continue
		}
		style, ok := styles[m.Event]
		if !ok {
			style = s.styleFor(ctx, organizationID, m.Event)
			styles[m.Event] = style
		}
		if text, ok := s.automaticText(m.Event, m.Params, style); ok {
			m.AutomaticText = text
		}
	}
	return items
}

// TemplatePreviews returns kind → style → example (text and buttons), or nil when unavailable.
func (s *Service) TemplatePreviews() any {
	if s.msgDeps.TemplatePreviews == nil {
		return nil
	}
	return s.msgDeps.TemplatePreviews()
}

func (s *Service) fillTrackingLink(ctx context.Context, orgID, workOrderID, actorUserID, text string) string {
	if !strings.Contains(text, TrackingLinkPlaceholder) {
		return text
	}
	link := ""
	if s.msgDeps.TrackingLink != nil {
		if l, err := s.msgDeps.TrackingLink(ctx, orgID, workOrderID, actorUserID); err == nil {
			link = l
		} else {
			s.msgDeps.Logger.Warn("tracking link unavailable for message", "error", err)
		}
	}
	if link == "" {
		// Drop the sentence that pointed at the link rather than sending a broken placeholder.
		text = strings.ReplaceAll(text, " Follow the progress here: "+TrackingLinkPlaceholder, "")
		text = strings.ReplaceAll(text, " Please review and approve it here: "+TrackingLinkPlaceholder, " Please contact us to approve it.")
		return strings.ReplaceAll(text, TrackingLinkPlaceholder, "")
	}
	return strings.ReplaceAll(text, TrackingLinkPlaceholder, link)
}

// ListCustomerMessages lists messages, newest first.
func (s *Service) ListCustomerMessages(ctx context.Context, organizationID string, f MessageFilter) ([]CustomerMessage, error) {
	if err := s.requireMessages(); err != nil {
		return nil, err
	}
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 50
	}
	f.Status = strings.ToUpper(strings.TrimSpace(f.Status))
	items, err := s.messages.ListCustomerMessages(ctx, organizationID, f)
	if err != nil {
		return nil, err
	}
	return s.withAutomaticText(ctx, organizationID, items), nil
}

// SendResult tells the app how the message leaves: queued for WhatsApp Business, or a
// wa.me link that opens WhatsApp on the staff member's device with the text filled in.
type SendResult struct {
	Message     CustomerMessage `json:"message"`
	Delivery    string          `json:"delivery"` // "automatic" or "open_whatsapp"
	WhatsAppURL string          `json:"whatsapp_url,omitempty"`
}

// PrepareMessage returns the final text (tracking link filled in) and wa.me link for a message
// awaiting review, without changing it. The app opens the link synchronously on tap.
func (s *Service) PrepareMessage(ctx context.Context, organizationID, messageID, actorUserID string) (SendResult, error) {
	if err := s.requireMessages(); err != nil {
		return SendResult{}, err
	}
	m, err := s.messages.GetCustomerMessage(ctx, organizationID, messageID)
	if err != nil {
		return SendResult{}, err
	}
	if m.Status != MessageAwaitingReview {
		return SendResult{}, domain.ErrMessageNotAwaitingReview
	}
	if strings.Contains(m.Text, TrackingLinkPlaceholder) {
		// Create the tracking link once and keep it, so reopening the preview reuses it.
		filled := s.fillTrackingLink(ctx, organizationID, m.WorkOrderID, actorUserID, m.Text)
		if m, err = s.messages.ResolveCustomerMessage(ctx, organizationID, messageID, MessageAwaitingReview, filled, nil, actorUserID, s.now().UTC()); err != nil {
			return SendResult{}, err
		}
	}
	link, err := WhatsAppLink(m.RecipientE164, m.Text)
	if err != nil {
		return SendResult{}, err
	}
	return SendResult{Message: m, Delivery: "open_whatsapp", WhatsAppURL: link}, nil
}

// SendCustomerMessage approves a message. via "automatic" queues the shop's approved wording for
// WhatsApp Business; via "phone" records it as sent from the staff member's WhatsApp (their edits
// kept). An empty via picks automatic when WhatsApp Business is connected.
func (s *Service) SendCustomerMessage(ctx context.Context, organizationID, messageID, editedText, via, actorUserID string) (SendResult, error) {
	if err := s.requireMessages(); err != nil {
		return SendResult{}, err
	}
	m, err := s.messages.GetCustomerMessage(ctx, organizationID, messageID)
	if err != nil {
		return SendResult{}, err
	}
	if m.Status != MessageAwaitingReview {
		return SendResult{}, domain.ErrMessageNotAwaitingReview
	}
	text := strings.TrimSpace(editedText)
	if text == "" {
		text = m.Text
	}
	if utf8.RuneCountInString(text) > MaxMessageLength {
		return SendResult{}, fmt.Errorf("%w: messages are limited to %d characters", domain.ErrInvalidMessageSettings, MaxMessageLength)
	}
	text = s.fillTrackingLink(ctx, organizationID, m.WorkOrderID, actorUserID, text)
	via = strings.ToLower(strings.TrimSpace(via))
	switch via {
	case "":
		via = ViaPhone
		if s.msgDeps.AutoSendAvailable {
			via = ViaAutomatic
		}
	case ViaAutomatic:
		if !s.msgDeps.AutoSendAvailable {
			return SendResult{}, fmt.Errorf("%w: automatic sending is not connected", domain.ErrInvalidMessageSettings)
		}
	case ViaPhone:
	default:
		return SendResult{}, fmt.Errorf("%w: via must be automatic or phone", domain.ErrInvalidMessageSettings)
	}
	status, delivery := MessageSentManually, "open_whatsapp"
	var params map[string]string
	if via == ViaAutomatic {
		status, delivery = MessagePending, "automatic"
		params = map[string]string{"message_summary": text}
		style := s.styleFor(ctx, organizationID, m.Event)
		if auto, ok := s.automaticText(m.Event, m.Params, style); ok {
			// The approved wording is what goes out; staff edits only apply when sending from the phone.
			params["template_style"] = style
			params["tracking_url"] = s.templateTrackingURL(ctx, organizationID, m.WorkOrderID, actorUserID, text)
			text = auto
		}
	}
	updated, err := s.messages.ResolveCustomerMessage(ctx, organizationID, messageID, status, text, params, actorUserID, s.now().UTC())
	if err != nil {
		return SendResult{}, err
	}
	res := SendResult{Message: updated, Delivery: delivery}
	if delivery == "open_whatsapp" {
		if res.WhatsAppURL, err = WhatsAppLink(updated.RecipientE164, updated.Text); err != nil {
			return SendResult{}, err
		}
	}
	return res, nil
}

// SkipCustomerMessage discards a message that should not go out.
func (s *Service) SkipCustomerMessage(ctx context.Context, organizationID, messageID, actorUserID string) (CustomerMessage, error) {
	if err := s.requireMessages(); err != nil {
		return CustomerMessage{}, err
	}
	m, err := s.messages.GetCustomerMessage(ctx, organizationID, messageID)
	if err != nil {
		return CustomerMessage{}, err
	}
	return s.messages.ResolveCustomerMessage(ctx, organizationID, messageID, MessageSkipped, m.Text, nil, actorUserID, s.now().UTC())
}

// WhatsAppLink builds https://wa.me/<digits>?text=<message>.
func WhatsAppLink(phoneE164, text string) (string, error) {
	var digits strings.Builder
	for _, r := range phoneE164 {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	if n := digits.Len(); n < 7 || n > 15 {
		return "", errors.New("customer phone number is not valid for WhatsApp")
	}
	// QueryEscape writes spaces as "+", which WhatsApp shows literally; use %20.
	return "https://wa.me/" + digits.String() + "?text=" + strings.ReplaceAll(url.QueryEscape(text), "+", "%20"), nil
}
