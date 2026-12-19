package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
)

const (
	maxWebhookBodyBytes = 1 << 20 // 1 MiB
	// unmatchedRetryWindow covers the gap between Meta accepting a message and the worker
	// committing its message id: a status callback can win that race, so recent unmatched
	// callbacks are returned to Meta for redelivery instead of being lost.
	unmatchedRetryWindow = 2 * time.Minute
)

// ErrReplyRejected marks a button reply that failed a business rule (stale version, wrong sender,
// expired, already decided). It is permanent: the webhook is acknowledged and never retried.
var ErrReplyRejected = errors.New("whatsapp button reply rejected")

// DeliveryUpdate is a provider delivery callback to apply to a previously sent message.
type DeliveryUpdate struct {
	ProviderMessageID string
	Status            integrations.DeliveryStatus
	ErrorCode         int
	ErrorTitle        string
	OccurredAt        time.Time
}

// DeliveryRecorder persists delivery callbacks monotonically.
// matched is false when no tenant owns the provider message id.
type DeliveryRecorder interface {
	RecordDelivery(ctx context.Context, update DeliveryUpdate) (matched bool, err error)
}

// QuotationReply is a structured approve/decline tap received from a customer.
type QuotationReply struct {
	MessageID    string
	SenderDigits string
	Payload      ButtonPayload
}

// QuotationReplyHandler applies a customer's quotation decision. Implementations return an error
// wrapping ErrReplyRejected for permanent failures; any other error is treated as transient.
type QuotationReplyHandler interface {
	HandleQuotationReply(ctx context.Context, reply QuotationReply) error
}

// ErrReplyWrongSender marks a tap from a number that is not the order's customer (for example a
// forwarded message). It is rejected without any answer.
var ErrReplyWrongSender = fmt.Errorf("%w: sender does not match customer", ErrReplyRejected)

// AlreadyAnsweredError rejects a tap on a price the customer already answered. The first answer
// stands; Text needs to know which one it was and whether staff were told about the change.
type AlreadyAnsweredError struct {
	Approved  bool
	StaffTold bool
}

func (e *AlreadyAnsweredError) Error() string { return "the price was already answered" }
func (e *AlreadyAnsweredError) Unwrap() error { return ErrReplyRejected }

// PriceChangedError rejects a tap on an older message because a different price was sent later.
type PriceChangedError struct {
	// Amount is the new total, formatted as plain text.
	Amount string
}

func (e *PriceChangedError) Error() string { return "a different price was sent later" }
func (e *PriceChangedError) Unwrap() error { return ErrReplyRejected }

// CancelRequestHandler records a customer's "Cancel booking" tap for staff to confirm.
// Errors follow the QuotationReplyHandler rules.
type CancelRequestHandler interface {
	HandleCancelRequest(ctx context.Context, reply QuotationReply) error
}

// Responder sends a free-text answer inside the customer's open 24-hour window.
type Responder interface {
	SendReply(ctx context.Context, recipientE164, body string) (SendResult, error)
}

// ReplyDirectory remembers which answers were sent and finds the shop a customer deals with.
type ReplyDirectory interface {
	// ClaimReply returns true if no answer with this key was sent within window, and records one.
	ClaimReply(ctx context.Context, key string, now time.Time, window time.Duration) (bool, error)
	// HasReply reports whether an answer with this key was recorded.
	HasReply(ctx context.Context, key string) (bool, error)
	// ShopForCustomer returns the shop that last messaged this number, if any.
	ShopForCustomer(ctx context.Context, senderDigits string) (ShopContact, error)
}

// ShopContact is what the automatic answer tells a customer about their shop.
type ShopContact struct {
	Name  string
	Phone string
}

// typedReplyWindow is how often a customer who keeps typing gets the automatic answer.
const typedReplyWindow = 24 * time.Hour

// WebhookHandler serves Meta's webhook verification handshake and signed event callbacks.
type WebhookHandler struct {
	Config     Config
	Deliveries DeliveryRecorder
	Replies    QuotationReplyHandler
	// Optional: without them, cancel taps are rejected and no answers are sent.
	CancelRequests CancelRequestHandler
	Responder      Responder
	Directory      ReplyDirectory
	Logger         *slog.Logger
	Now            func() time.Time
}

func (h WebhookHandler) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}

// Verify handles GET: it echoes hub.challenge when the verify token matches.
func (h WebhookHandler) Verify(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(h.Config.WebhookVerifyToken) == "" {
		http.Error(w, "webhook not configured", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	challenge, err := VerifyWebhookChallenge(
		q.Get("hub.mode"), q.Get("hub.verify_token"), q.Get("hub.challenge"), h.Config.WebhookVerifyToken,
	)
	if err != nil {
		h.logger().Warn("whatsapp webhook verification failed")
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, challenge)
}

// Receive handles POST: it authenticates the raw body before parsing, then applies every event.
// A non-2xx response makes Meta redeliver the batch, so it is used only for transient failures;
// all effects are idempotent under redelivery.
func (h WebhookHandler) Receive(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(h.Config.AppSecret) == "" || h.Deliveries == nil || h.Replies == nil {
		http.Error(w, "webhook not configured", http.StatusServiceUnavailable)
		return
	}

	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}
	if err := VerifySignature256(rawBody, r.Header.Get("X-Hub-Signature-256"), h.Config.AppSecret); err != nil {
		h.logger().Warn("whatsapp webhook signature verification failed")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	events, err := ParseWebhookPayload(rawBody)
	if err != nil {
		h.logger().Warn("whatsapp webhook payload parse failed")
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}

	if h.process(r.Context(), events) {
		http.Error(w, "temporarily unable to process events", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// process applies every event independently and reports whether any needs redelivery.
func (h WebhookHandler) process(ctx context.Context, events ParsedWebhookEvents) (retry bool) {
	now := time.Now()
	if h.Now != nil {
		now = h.Now()
	}
	var updated, unmatched, decided, rejected, foreign int

	for _, st := range events.DeliveryStatuses {
		if !h.ownsNumber(st.PhoneNumberID) {
			foreign++
			continue
		}
		at := parseUnixTimestamp(st.Timestamp)
		matched, err := h.Deliveries.RecordDelivery(ctx, DeliveryUpdate{
			ProviderMessageID: st.MessageID,
			Status:            mapMetaDeliveryStatus(st.Status),
			ErrorCode:         st.ErrorCode,
			ErrorTitle:        st.ErrorTitle,
			OccurredAt:        at,
		})
		switch {
		case err != nil:
			h.logger().Error("whatsapp delivery status not recorded", "message_id", st.MessageID, "error", err)
			retry = true
		case matched, h.isOwnAnswer(ctx, st.MessageID):
			updated++
		default:
			unmatched++
			if !at.IsZero() && now.Sub(at) < unmatchedRetryWindow {
				retry = true
			}
		}
	}

	for _, reply := range events.ButtonReplies {
		if !h.ownsNumber(reply.PhoneNumberID) {
			foreign++
			continue
		}
		payload, err := ParseButtonPayload(reply.RawPayload)
		if err != nil || reply.MessageID == "" {
			rejected++
			continue
		}
		in := QuotationReply{MessageID: reply.MessageID, SenderDigits: reply.SenderDigits, Payload: payload}
		if payload.Action == ActionCancelRequest {
			if h.CancelRequests == nil {
				err = fmt.Errorf("%w: cancel requests not enabled", ErrReplyRejected)
			} else {
				err = h.CancelRequests.HandleCancelRequest(ctx, in)
			}
		} else {
			err = h.Replies.HandleQuotationReply(ctx, in)
		}
		switch {
		case err == nil:
			decided++
			h.answer(ctx, "ack:"+reply.MessageID, 0, reply.SenderDigits, fixedText(
				ButtonReplyAnswer(payload.Action, true, HasArabic(reply.ButtonTitle))))
		case errors.Is(err, ErrReplyRejected):
			rejected++
			h.logger().Info("whatsapp button reply rejected",
				"message_id", reply.MessageID, "action", payload.Action, "reason", err.Error())
			if !errors.Is(err, ErrReplyWrongSender) {
				arabic := HasArabic(reply.ButtonTitle)
				text := ButtonReplyAnswer(payload.Action, false, arabic)
				var earlier *AlreadyAnsweredError
				if errors.As(err, &earlier) {
					text = AlreadyAnsweredAnswer(earlier.Approved, earlier.StaffTold, arabic)
				}
				var changed *PriceChangedError
				if errors.As(err, &changed) {
					text = PriceChangedAnswer(changed.Amount, arabic)
				}
				h.answer(ctx, "ack:"+reply.MessageID, 0, reply.SenderDigits, fixedText(text))
			}
		default:
			h.logger().Error("whatsapp button reply not processed",
				"message_id", reply.MessageID, "action", payload.Action, "error", err)
			retry = true
		}
	}

	answered := 0
	for _, typed := range events.TypedMessages {
		if !h.ownsNumber(typed.PhoneNumberID) || h.Directory == nil {
			continue
		}
		sender := typed.SenderDigits
		if h.answer(ctx, "typed:"+sender, typedReplyWindow, sender, func() string {
			shop, err := h.Directory.ShopForCustomer(ctx, sender)
			if err != nil {
				h.logger().Warn("whatsapp auto-answer: shop lookup failed", "error", err)
			}
			return TypedMessageAnswer(shop)
		}) {
			answered++
		}
	}

	h.logger().Info("whatsapp webhook processed",
		"deliveries_matched", updated, "deliveries_unmatched", unmatched,
		"replies_decided", decided, "replies_rejected", rejected,
		"foreign_number", foreign, "discarded_messages", events.DiscardedMessages,
		"auto_answers", answered, "retry", retry)
	return retry
}

// isOwnAnswer recognises delivery reports for automatic answers. They are not in the outbox, and
// refusing them would make Meta send the same report again and again.
func (h WebhookHandler) isOwnAnswer(ctx context.Context, messageID string) bool {
	if h.Directory == nil || messageID == "" {
		return false
	}
	ok, err := h.Directory.HasReply(ctx, "sent:"+messageID)
	return err == nil && ok
}

// answer sends body once per key within window (window 0 means once ever). Failures are logged
// and never make Meta redeliver: an answer is a courtesy, not part of the decision.
func (h WebhookHandler) answer(ctx context.Context, key string, window time.Duration, senderDigits string, body func() string) bool {
	if h.Responder == nil || h.Directory == nil {
		return false
	}
	if window <= 0 {
		window = 100 * 365 * 24 * time.Hour
	}
	now := time.Now()
	if h.Now != nil {
		now = h.Now()
	}
	claimed, err := h.Directory.ClaimReply(ctx, key, now, window)
	if err != nil || !claimed {
		if err != nil {
			h.logger().Warn("whatsapp answer not claimed", "error", err)
		}
		return false
	}
	text := body()
	if strings.TrimSpace(text) == "" {
		return false
	}
	sendCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := h.Responder.SendReply(sendCtx, "+"+strings.TrimPrefix(senderDigits, "+"), text)
	if err != nil {
		h.logger().Warn("whatsapp answer not sent", "error", err)
		return false
	}
	if res.MessageID != "" {
		if _, err := h.Directory.ClaimReply(ctx, "sent:"+res.MessageID, now, window); err != nil {
			h.logger().Warn("whatsapp answer id not saved", "error", err)
		}
	}
	return true
}

// ownsNumber rejects events for other senders on the same Meta app. With no configured
// number, all correctly signed events are accepted.
func (h WebhookHandler) ownsNumber(phoneNumberID string) bool {
	want := strings.TrimSpace(h.Config.PhoneNumberID)
	return want == "" || phoneNumberID == want
}

func parseUnixTimestamp(raw string) time.Time {
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

func fixedText(s string) func() string { return func() string { return s } }
