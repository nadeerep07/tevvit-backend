package whatsapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const signaturePrefix = "sha256="

var (
	// ErrInvalidWebhookChallenge indicates a failed Meta GET webhook verification handshake.
	ErrInvalidWebhookChallenge = errors.New("invalid webhook verification challenge")
	// ErrInvalidSignature indicates a missing, malformed, or mismatched X-Hub-Signature-256 header.
	ErrInvalidSignature = errors.New("invalid X-Hub-Signature-256 signature")
)

// VerifyWebhookChallenge validates Meta's GET webhook verification handshake using
// constant-time comparison to prevent timing side-channel leaks.
func VerifyWebhookChallenge(mode, verifyToken, challenge, expectedToken string) (string, error) {
	if strings.TrimSpace(expectedToken) == "" {
		return "", fmt.Errorf("%w: expected verify token is not configured", ErrInvalidWebhookChallenge)
	}
	if mode != "subscribe" {
		return "", fmt.Errorf("%w: unexpected hub.mode %q", ErrInvalidWebhookChallenge, mode)
	}
	if strings.TrimSpace(challenge) == "" {
		return "", fmt.Errorf("%w: empty hub.challenge", ErrInvalidWebhookChallenge)
	}
	if subtle.ConstantTimeCompare([]byte(verifyToken), []byte(expectedToken)) != 1 {
		return "", fmt.Errorf("%w: verify token mismatch", ErrInvalidWebhookChallenge)
	}
	return challenge, nil
}

// VerifySignature256 validates Meta's X-Hub-Signature-256 header ("sha256=<hex>")
// against the raw unparsed HTTP request body using HMAC-SHA256 and hmac.Equal.
func VerifySignature256(rawBody []byte, headerValue, appSecret string) error {
	if strings.TrimSpace(appSecret) == "" {
		return fmt.Errorf("%w: app secret is not configured", ErrInvalidSignature)
	}
	trimmed := strings.TrimSpace(headerValue)
	if !strings.HasPrefix(trimmed, signaturePrefix) {
		return fmt.Errorf("%w: missing sha256= prefix", ErrInvalidSignature)
	}
	hexSig := strings.TrimPrefix(trimmed, signaturePrefix)
	if len(hexSig) != sha256.Size*2 {
		return fmt.Errorf("%w: unexpected signature length", ErrInvalidSignature)
	}
	providedMAC, err := hex.DecodeString(hexSig)
	if err != nil {
		return fmt.Errorf("%w: invalid hex encoding", ErrInvalidSignature)
	}

	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(rawBody)
	expectedMAC := mac.Sum(nil)

	if !hmac.Equal(providedMAC, expectedMAC) {
		return fmt.Errorf("%w: HMAC mismatch", ErrInvalidSignature)
	}
	return nil
}

// ComputeSignature256 computes a valid X-Hub-Signature-256 header value for rawBody.
// Useful for deterministic testing and local PoC verification.
func ComputeSignature256(rawBody []byte, appSecret string) string {
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(rawBody)
	return signaturePrefix + hex.EncodeToString(mac.Sum(nil))
}

// ButtonReplyEvent represents a structured quick-reply button tap received from Meta.
type ButtonReplyEvent struct {
	MessageID        string
	PhoneNumberID    string
	SenderDigits     string
	Timestamp        string
	RawPayload       string
	ButtonTitle      string
	ContextMessageID string
}

// DeliveryStatusEvent represents a Meta outbound message delivery status callback.
type DeliveryStatusEvent struct {
	MessageID     string
	PhoneNumberID string
	RecipientID   string
	Status        string // sent, delivered, read, failed
	Timestamp     string
	ErrorCode     int
	ErrorTitle    string
}

// ParsedWebhookEvents contains ONLY structured quick-reply button taps and delivery statuses.
// Free-text message bodies, media, voice notes, and all other incoming content are
// intentionally discarded and NEVER retained.
type ParsedWebhookEvents struct {
	ButtonReplies    []ButtonReplyEvent
	DeliveryStatuses []DeliveryStatusEvent
	// TypedMessages records who wrote something other than a button tap (text, photo, voice
	// note…) so Tevvit can answer once. The content itself is never decoded or kept.
	TypedMessages     []TypedMessageEvent
	DiscardedMessages int
}

// TypedMessageEvent is a customer message Tevvit does not read, without its content.
type TypedMessageEvent struct {
	MessageID     string
	PhoneNumberID string
	SenderDigits  string
}

// autoReplyTypes are the message types a person types or sends on purpose. Reactions, system
// notices and unsupported types never get an automatic answer.
var autoReplyTypes = map[string]bool{
	"text": true, "image": true, "audio": true, "video": true, "document": true,
	"sticker": true, "location": true, "contacts": true,
}

// ParseWebhookPayload parses a raw Meta WhatsApp Cloud API webhook JSON payload.
// Free-text messages, media, and any non-button incoming messages are discarded immediately
// without copying or retaining their content.
func ParseWebhookPayload(rawBody []byte) (ParsedWebhookEvents, error) {
	if len(rawBody) == 0 {
		return ParsedWebhookEvents{}, errors.New("webhook payload is empty")
	}

	// Minimal envelope: deliberately omits text, image, audio, video, document,
	// sticker, location, contacts, and reaction fields so unnecessary customer
	// content is never decoded into memory or persisted.
	var envelope struct {
		Object string `json:"object"`
		Entry  []struct {
			Changes []struct {
				Field string `json:"field"`
				Value struct {
					Metadata struct {
						PhoneNumberID string `json:"phone_number_id"`
					} `json:"metadata"`
					Statuses []struct {
						ID          string `json:"id"`
						RecipientID string `json:"recipient_id"`
						Status      string `json:"status"`
						Timestamp   string `json:"timestamp"`
						Errors      []struct {
							Code  int    `json:"code"`
							Title string `json:"title"`
						} `json:"errors"`
					} `json:"statuses"`
					Messages []struct {
						ID        string `json:"id"`
						From      string `json:"from"`
						Timestamp string `json:"timestamp"`
						Type      string `json:"type"`
						Context   *struct {
							ID string `json:"id"`
						} `json:"context"`
						Button *struct {
							Payload string `json:"payload"`
							Text    string `json:"text"`
						} `json:"button"`
						Interactive *struct {
							Type        string `json:"type"`
							ButtonReply *struct {
								ID    string `json:"id"`
								Title string `json:"title"`
							} `json:"button_reply"`
						} `json:"interactive"`
					} `json:"messages"`
				} `json:"value"`
			} `json:"changes"`
		} `json:"entry"`
	}

	if err := json.Unmarshal(rawBody, &envelope); err != nil {
		return ParsedWebhookEvents{}, fmt.Errorf("parse webhook json: %w", err)
	}

	var out ParsedWebhookEvents
	for _, entry := range envelope.Entry {
		for _, change := range entry.Changes {
			if change.Field != "" && change.Field != "messages" {
				continue
			}
			phoneNumberID := strings.TrimSpace(change.Value.Metadata.PhoneNumberID)

			for _, st := range change.Value.Statuses {
				status := strings.ToLower(strings.TrimSpace(st.Status))
				if st.ID == "" || !isRecognizedMetaStatus(status) {
					continue
				}
				ev := DeliveryStatusEvent{
					MessageID:     strings.TrimSpace(st.ID),
					PhoneNumberID: phoneNumberID,
					RecipientID:   strings.TrimSpace(st.RecipientID),
					Status:        status,
					Timestamp:     strings.TrimSpace(st.Timestamp),
				}
				if len(st.Errors) > 0 {
					ev.ErrorCode = st.Errors[0].Code
					ev.ErrorTitle = st.Errors[0].Title
				}
				out.DeliveryStatuses = append(out.DeliveryStatuses, ev)
			}

			for _, msg := range change.Value.Messages {
				contextID := ""
				if msg.Context != nil {
					contextID = strings.TrimSpace(msg.Context.ID)
				}

				switch msg.Type {
				case "button":
					if msg.Button == nil || strings.TrimSpace(msg.Button.Payload) == "" {
						out.DiscardedMessages++
						continue
					}
					out.ButtonReplies = append(out.ButtonReplies, ButtonReplyEvent{
						MessageID:        strings.TrimSpace(msg.ID),
						PhoneNumberID:    phoneNumberID,
						SenderDigits:     strings.TrimSpace(msg.From),
						Timestamp:        strings.TrimSpace(msg.Timestamp),
						RawPayload:       strings.TrimSpace(msg.Button.Payload),
						ButtonTitle:      strings.TrimSpace(msg.Button.Text),
						ContextMessageID: contextID,
					})
				case "interactive":
					if msg.Interactive == nil ||
						msg.Interactive.Type != "button_reply" ||
						msg.Interactive.ButtonReply == nil ||
						strings.TrimSpace(msg.Interactive.ButtonReply.ID) == "" {
						out.DiscardedMessages++
						continue
					}
					out.ButtonReplies = append(out.ButtonReplies, ButtonReplyEvent{
						MessageID:        strings.TrimSpace(msg.ID),
						PhoneNumberID:    phoneNumberID,
						SenderDigits:     strings.TrimSpace(msg.From),
						Timestamp:        strings.TrimSpace(msg.Timestamp),
						RawPayload:       strings.TrimSpace(msg.Interactive.ButtonReply.ID),
						ButtonTitle:      strings.TrimSpace(msg.Interactive.ButtonReply.Title),
						ContextMessageID: contextID,
					})
				default:
					// Explicitly discard free-text messages, media, voice notes, stickers,
					// locations, reactions, and any other unstructured message content.
					out.DiscardedMessages++
					if autoReplyTypes[msg.Type] && strings.TrimSpace(msg.From) != "" {
						out.TypedMessages = append(out.TypedMessages, TypedMessageEvent{
							MessageID:     strings.TrimSpace(msg.ID),
							PhoneNumberID: phoneNumberID,
							SenderDigits:  strings.TrimSpace(msg.From),
						})
					}
				}
			}
		}
	}

	return out, nil
}

func isRecognizedMetaStatus(status string) bool {
	switch status {
	case "sent", "delivered", "read", "failed":
		return true
	default:
		return false
	}
}
