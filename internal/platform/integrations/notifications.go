package integrations

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// NotificationChannel identifies the delivery channel for an outbound customer notification.
type NotificationChannel string

const (
	ChannelWhatsAppCloudAPI    NotificationChannel = "WHATSAPP_CLOUD_API"
	ChannelWhatsAppManualShare NotificationChannel = "WHATSAPP_MANUAL_SHARE"
	ChannelSMS                 NotificationChannel = "SMS"
	ChannelEmail               NotificationChannel = "EMAIL"
)

// IsValid reports whether the channel is one of Tevvit's supported communication channels.
func (c NotificationChannel) IsValid() bool {
	switch c {
	case ChannelWhatsAppCloudAPI, ChannelWhatsAppManualShare, ChannelSMS, ChannelEmail:
		return true
	default:
		return false
	}
}

// BusinessEvent identifies a channel-independent operational milestone in Tevvit.
type BusinessEvent string

const (
	EventWorkOrderReceived  BusinessEvent = "WORK_ORDER_RECEIVED"
	EventQuotationReady     BusinessEvent = "QUOTATION_READY"
	EventReadyForCollection BusinessEvent = "READY_FOR_COLLECTION"
	EventDelivered          BusinessEvent = "DELIVERED"
)

// IsValid reports whether the business event is recognized.
func (e BusinessEvent) IsValid() bool {
	switch e {
	case EventWorkOrderReceived, EventQuotationReady, EventReadyForCollection, EventDelivered:
		return true
	default:
		return false
	}
}

// DeliveryStatus tracks the lifecycle of a notification attempt independently of channel.
type DeliveryStatus string

const (
	DeliveryStatusQueued         DeliveryStatus = "QUEUED"
	DeliveryStatusSent           DeliveryStatus = "SENT"
	DeliveryStatusDelivered      DeliveryStatus = "DELIVERED"
	DeliveryStatusRead           DeliveryStatus = "READ"
	DeliveryStatusFailed         DeliveryStatus = "FAILED"
	DeliveryStatusManualPrepared DeliveryStatus = "MANUAL_PREPARED"
)

// IsValid reports whether the delivery status is recognized.
func (s DeliveryStatus) IsValid() bool {
	switch s {
	case DeliveryStatusQueued,
		DeliveryStatusSent,
		DeliveryStatusDelivered,
		DeliveryStatusRead,
		DeliveryStatusFailed,
		DeliveryStatusManualPrepared:
		return true
	default:
		return false
	}
}

// CanTransitionTo enforces monotonic delivery status progression so out-of-order
// provider webhooks (e.g. "sent" arriving after "read") never downgrade state.
func (s DeliveryStatus) CanTransitionTo(next DeliveryStatus) bool {
	if !s.IsValid() || !next.IsValid() {
		return false
	}
	if s == next {
		return false
	}
	switch s {
	case DeliveryStatusQueued:
		return next == DeliveryStatusSent || next == DeliveryStatusDelivered || next == DeliveryStatusRead || next == DeliveryStatusFailed
	case DeliveryStatusSent:
		return next == DeliveryStatusDelivered || next == DeliveryStatusRead || next == DeliveryStatusFailed
	case DeliveryStatusDelivered:
		return next == DeliveryStatusRead || next == DeliveryStatusFailed
	case DeliveryStatusRead, DeliveryStatusFailed, DeliveryStatusManualPrepared:
		return false
	default:
		return false
	}
}

// NotificationRequest is a channel-independent outbound notification command.
type NotificationRequest struct {
	OrganizationID   string
	Channel          NotificationChannel
	Event            BusinessEvent
	Recipient        string
	IdempotencyKey   string
	ShopName         string
	WorkOrderRef     string
	QuotationID      string
	QuotationVersion int
	TrackingURL      string
	TemplateName     string
	MessageSummary   string
	Parameters       map[string]string
}

// NotificationDispatchResult describes the outcome of dispatching or preparing a notification.
type NotificationDispatchResult struct {
	Channel           NotificationChannel
	Status            DeliveryStatus
	ProviderMessageID string
	ManualShareURL    string
	PreparedAt        time.Time
}

// NotificationDispatcher is the channel-independent port for outbound customer notifications.
type NotificationDispatcher interface {
	Dispatch(ctx context.Context, req NotificationRequest) (NotificationDispatchResult, error)
}

// ChannelRouterDispatcher routes channel-independent notification requests to registered
// channel-specific adapters (e.g., WhatsApp Cloud API, Manual WhatsApp Share, SMS, Email).
type ChannelRouterDispatcher struct {
	adapters map[NotificationChannel]NotificationDispatcher
}

// NewChannelRouterDispatcher creates a router with the provided channel adapters.
func NewChannelRouterDispatcher(adapters map[NotificationChannel]NotificationDispatcher) *ChannelRouterDispatcher {
	cloned := make(map[NotificationChannel]NotificationDispatcher, len(adapters))
	for ch, adapter := range adapters {
		if adapter != nil {
			cloned[ch] = adapter
		}
	}
	return &ChannelRouterDispatcher{adapters: cloned}
}

// Dispatch validates the request envelope and forwards it to the configured channel adapter.
func (r *ChannelRouterDispatcher) Dispatch(ctx context.Context, req NotificationRequest) (NotificationDispatchResult, error) {
	if !req.Channel.IsValid() {
		return NotificationDispatchResult{}, fmt.Errorf("unsupported notification channel %q", req.Channel)
	}
	if !req.Event.IsValid() {
		return NotificationDispatchResult{}, fmt.Errorf("unsupported business event %q", req.Event)
	}
	adapter, ok := r.adapters[req.Channel]
	if !ok {
		return NotificationDispatchResult{}, fmt.Errorf("no dispatcher registered for channel %q", req.Channel)
	}
	return adapter.Dispatch(ctx, req)
}

// ManualWhatsAppShareRequest contains the inputs needed to build an official WhatsApp click-to-chat URL.
type ManualWhatsAppShareRequest struct {
	RecipientE164  string
	ShopName       string
	Event          BusinessEvent
	WorkOrderRef   string
	MessageSummary string
	TrackingURL    string
}

// ManualWhatsAppShareBuilder builds official https://wa.me/<digits>?text=<urlencoded> links
// for staff-assisted manual sharing. It ALWAYS returns DeliveryStatusManualPrepared and
// NEVER claims automatic message delivery.
type ManualWhatsAppShareBuilder struct {
	Now func() time.Time
}

// BuildShareURL validates the recipient phone number and optional tracking link, then returns
// an official Meta click-to-chat URL.
func (b ManualWhatsAppShareBuilder) BuildShareURL(req ManualWhatsAppShareRequest) (string, error) {
	digits, err := sanitizePhoneDigits(req.RecipientE164)
	if err != nil {
		return "", err
	}
	if req.Event != "" && !req.Event.IsValid() {
		return "", fmt.Errorf("invalid business event %q", req.Event)
	}
	trackingURL := strings.TrimSpace(req.TrackingURL)
	if trackingURL != "" {
		if err := validateSafeHTTPURL(trackingURL); err != nil {
			return "", fmt.Errorf("invalid tracking URL: %w", err)
		}
	}

	text := formatManualShareText(req, trackingURL)
	query := url.Values{}
	query.Set("text", text)
	return fmt.Sprintf("https://wa.me/%s?%s", digits, query.Encode()), nil
}

// Dispatch implements NotificationDispatcher for ChannelWhatsAppManualShare.
func (b ManualWhatsAppShareBuilder) Dispatch(_ context.Context, req NotificationRequest) (NotificationDispatchResult, error) {
	if req.Channel != "" && req.Channel != ChannelWhatsAppManualShare {
		return NotificationDispatchResult{}, fmt.Errorf("manual share builder cannot dispatch channel %q", req.Channel)
	}
	shareURL, err := b.BuildShareURL(ManualWhatsAppShareRequest{
		RecipientE164:  req.Recipient,
		ShopName:       req.ShopName,
		Event:          req.Event,
		WorkOrderRef:   req.WorkOrderRef,
		MessageSummary: req.MessageSummary,
		TrackingURL:    req.TrackingURL,
	})
	if err != nil {
		return NotificationDispatchResult{}, err
	}

	nowFn := b.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return NotificationDispatchResult{
		Channel:        ChannelWhatsAppManualShare,
		Status:         DeliveryStatusManualPrepared,
		ManualShareURL: shareURL,
		PreparedAt:     nowFn().UTC(),
	}, nil
}

func formatManualShareText(req ManualWhatsAppShareRequest, trackingURL string) string {
	var parts []string
	shop := strings.TrimSpace(req.ShopName)
	if shop != "" {
		parts = append(parts, shop+":")
	}

	switch req.Event {
	case EventWorkOrderReceived:
		parts = append(parts, "Your work order has been received.")
	case EventQuotationReady:
		parts = append(parts, "Your repair quotation is ready for review.")
	case EventReadyForCollection:
		parts = append(parts, "Your item is ready for collection.")
	case EventDelivered:
		parts = append(parts, "Your item has been marked as delivered.")
	default:
		parts = append(parts, "Service update regarding your work order.")
	}

	if ref := strings.TrimSpace(req.WorkOrderRef); ref != "" {
		parts = append(parts, "Ref: "+ref+".")
	}
	if summary := strings.TrimSpace(req.MessageSummary); summary != "" {
		parts = append(parts, summary)
	}
	if trackingURL != "" {
		parts = append(parts, "Track status: "+trackingURL)
	}

	return strings.Join(parts, " ")
}

func sanitizePhoneDigits(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("recipient phone number is required")
	}

	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' || r == '-' || r == '(' || r == ')' || unicode.IsSpace(r):
			continue
		default:
			return "", fmt.Errorf("recipient phone number contains invalid character %q", r)
		}
	}

	digits := b.String()
	if len(digits) < 7 || len(digits) > 15 {
		return "", fmt.Errorf("recipient phone number must contain 7 to 15 E.164 digits, got %d", len(digits))
	}
	return digits, nil
}

func validateSafeHTTPURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return fmt.Errorf("unsupported URL scheme %q", parsed.Scheme)
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return errors.New("URL host must not be empty")
	}
	return nil
}
