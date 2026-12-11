package whatsapp

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
)

const (
	QuotationStatusSent       = "SENT"
	QuotationStatusApproved   = "APPROVED"
	QuotationStatusDeclined   = "DECLINED"
	QuotationStatusSuperseded = "SUPERSEDED"
	QuotationStatusExpired    = "EXPIRED"
)

// QuotationState represents the approval state of a quotation tracked by the
// idempotent webhook processor (used in PoC and deterministic tests).
type QuotationState struct {
	OrganizationID       string     `json:"organization_id"`
	QuotationID          string     `json:"quotation_id"`
	WorkOrderRef         string     `json:"work_order_ref"`
	ActiveVersion        int        `json:"active_version"`
	CustomerPhoneDigits  string     `json:"customer_phone_digits,omitempty"`
	Status               string     `json:"status"`
	ExpiresAt            time.Time  `json:"expires_at,omitempty"`
	ApprovedAt           *time.Time `json:"approved_at,omitempty"`
	DeclinedAt           *time.Time `json:"declined_at,omitempty"`
	ApprovalSource       string     `json:"approval_source,omitempty"`
	LastWebhookMessageID string     `json:"last_webhook_message_id,omitempty"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// DeliveryRecord tracks monotonic delivery status updates for an outbound provider message ID.
type DeliveryRecord struct {
	MessageID   string                      `json:"message_id"`
	RecipientID string                      `json:"recipient_id,omitempty"`
	Status      integrations.DeliveryStatus `json:"status"`
	ErrorCode   int                         `json:"error_code,omitempty"`
	ErrorTitle  string                      `json:"error_title,omitempty"`
	UpdatedAt   time.Time                   `json:"updated_at"`
}

// RejectedReply records why a button reply did not mutate quotation state.
type RejectedReply struct {
	MessageID string `json:"message_id"`
	Reason    string `json:"reason"`
}

// ProcessReport summarizes the outcome of processing a single webhook batch.
type ProcessReport struct {
	ProcessedButtonReplies int             `json:"processed_button_replies"`
	DuplicateEvents        int             `json:"duplicate_events"`
	RejectedReplies        []RejectedReply `json:"rejected_replies,omitempty"`
	UpdatedDeliveries      int             `json:"updated_deliveries"`
	IgnoredStatusDowngrade int             `json:"ignored_status_downgrades"`
	DiscardedMessages      int             `json:"discarded_messages"`
}

// IdempotentWebhookProcessor deduplicates Meta webhook events, validates structured
// quick-reply button payloads against active quotation versions, updates approval state,
// and applies monotonic delivery status transitions.
type IdempotentWebhookProcessor struct {
	mu          sync.RWMutex
	now         func() time.Time
	seenEvents  map[string]struct{}
	quotations  map[string]QuotationState
	deliveries  map[string]DeliveryRecord
	lastUpdated time.Time
}

// NewIdempotentWebhookProcessor constructs a thread-safe processor.
func NewIdempotentWebhookProcessor(now func() time.Time) *IdempotentWebhookProcessor {
	if now == nil {
		now = time.Now
	}
	return &IdempotentWebhookProcessor{
		now:        now,
		seenEvents: make(map[string]struct{}),
		quotations: make(map[string]QuotationState),
		deliveries: make(map[string]DeliveryRecord),
	}
}

// RegisterQuotation seeds or updates a quotation tracked by the processor.
func (p *IdempotentWebhookProcessor) RegisterQuotation(q QuotationState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if q.Status == "" {
		q.Status = QuotationStatusSent
	}
	if q.CustomerPhoneDigits != "" {
		if normalized, err := NormalizeE164Digits(q.CustomerPhoneDigits); err == nil {
			q.CustomerPhoneDigits = normalized
		}
	}
	if q.UpdatedAt.IsZero() {
		q.UpdatedAt = p.now().UTC()
	}
	p.quotations[quotationKey(q.OrganizationID, q.QuotationID)] = q
}

// Process applies parsed webhook events idempotently.
func (p *IdempotentWebhookProcessor) Process(events ParsedWebhookEvents) ProcessReport {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now().UTC()
	report := ProcessReport{
		DiscardedMessages: events.DiscardedMessages,
	}

	for _, st := range events.DeliveryStatuses {
		dedupeKey := fmt.Sprintf("status:%s:%s", st.MessageID, st.Status)
		if _, exists := p.seenEvents[dedupeKey]; exists {
			report.DuplicateEvents++
			continue
		}
		p.seenEvents[dedupeKey] = struct{}{}

		nextStatus := mapMetaDeliveryStatus(st.Status)
		if nextStatus == "" {
			continue
		}

		existing, hasExisting := p.deliveries[st.MessageID]
		if hasExisting && !existing.Status.CanTransitionTo(nextStatus) {
			report.IgnoredStatusDowngrade++
			continue
		}

		p.deliveries[st.MessageID] = DeliveryRecord{
			MessageID:   st.MessageID,
			RecipientID: st.RecipientID,
			Status:      nextStatus,
			ErrorCode:   st.ErrorCode,
			ErrorTitle:  st.ErrorTitle,
			UpdatedAt:   now,
		}
		report.UpdatedDeliveries++
		p.lastUpdated = now
	}

	for _, reply := range events.ButtonReplies {
		if reply.MessageID == "" {
			report.RejectedReplies = append(report.RejectedReplies, RejectedReply{
				Reason: "missing webhook message id",
			})
			continue
		}

		dedupeKey := "msg:" + reply.MessageID
		if _, exists := p.seenEvents[dedupeKey]; exists {
			report.DuplicateEvents++
			continue
		}
		p.seenEvents[dedupeKey] = struct{}{}

		parsed, err := ParseButtonPayload(reply.RawPayload)
		if err != nil {
			report.RejectedReplies = append(report.RejectedReplies, RejectedReply{
				MessageID: reply.MessageID,
				Reason:    "invalid structured button payload",
			})
			continue
		}

		key := quotationKey(parsed.OrganizationID, parsed.QuotationID)
		q, exists := p.quotations[key]
		if !exists {
			report.RejectedReplies = append(report.RejectedReplies, RejectedReply{
				MessageID: reply.MessageID,
				Reason:    "unknown quotation",
			})
			continue
		}

		if q.CustomerPhoneDigits != "" {
			senderDigits, err := NormalizeE164Digits(reply.SenderDigits)
			if err != nil || senderDigits != q.CustomerPhoneDigits {
				report.RejectedReplies = append(report.RejectedReplies, RejectedReply{
					MessageID: reply.MessageID,
					Reason:    "sender phone mismatch",
				})
				continue
			}
		}

		if parsed.Version != q.ActiveVersion {
			report.RejectedReplies = append(report.RejectedReplies, RejectedReply{
				MessageID: reply.MessageID,
				Reason:    fmt.Sprintf("stale quotation version: got v%d, active v%d", parsed.Version, q.ActiveVersion),
			})
			continue
		}

		if q.Status != QuotationStatusSent {
			report.RejectedReplies = append(report.RejectedReplies, RejectedReply{
				MessageID: reply.MessageID,
				Reason:    fmt.Sprintf("quotation is not awaiting approval (status=%s)", q.Status),
			})
			continue
		}

		if !q.ExpiresAt.IsZero() && !now.Before(q.ExpiresAt) {
			report.RejectedReplies = append(report.RejectedReplies, RejectedReply{
				MessageID: reply.MessageID,
				Reason:    "quotation has expired",
			})
			continue
		}

		ts := now
		switch parsed.Action {
		case ActionQuoteApprove:
			q.Status = QuotationStatusApproved
			q.ApprovedAt = &ts
		case ActionQuoteDecline:
			q.Status = QuotationStatusDeclined
			q.DeclinedAt = &ts
		}
		q.ApprovalSource = "WHATSAPP_BUTTON"
		q.LastWebhookMessageID = reply.MessageID
		q.UpdatedAt = now
		p.quotations[key] = q
		p.lastUpdated = now
		report.ProcessedButtonReplies++
	}

	return report
}

// GetQuotation retrieves the current state of a tracked quotation.
func (p *IdempotentWebhookProcessor) GetQuotation(orgID, quoteID string) (QuotationState, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	q, ok := p.quotations[quotationKey(orgID, quoteID)]
	return q, ok
}

// ListQuotations returns all tracked quotations sorted deterministically.
func (p *IdempotentWebhookProcessor) ListQuotations() []QuotationState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]QuotationState, 0, len(p.quotations))
	for _, q := range p.quotations {
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].OrganizationID != out[j].OrganizationID {
			return out[i].OrganizationID < out[j].OrganizationID
		}
		return out[i].QuotationID < out[j].QuotationID
	})
	return out
}

// GetDelivery retrieves the latest tracked delivery record for a Meta message ID.
func (p *IdempotentWebhookProcessor) GetDelivery(messageID string) (DeliveryRecord, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	d, ok := p.deliveries[messageID]
	return d, ok
}

// ListDeliveries returns all tracked delivery records sorted deterministically by MessageID.
func (p *IdempotentWebhookProcessor) ListDeliveries() []DeliveryRecord {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]DeliveryRecord, 0, len(p.deliveries))
	for _, d := range p.deliveries {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].MessageID < out[j].MessageID
	})
	return out
}

func quotationKey(orgID, quoteID string) string {
	return strings.TrimSpace(orgID) + "::" + strings.TrimSpace(quoteID)
}

func mapMetaDeliveryStatus(status string) integrations.DeliveryStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "sent":
		return integrations.DeliveryStatusSent
	case "delivered":
		return integrations.DeliveryStatusDelivered
	case "read":
		return integrations.DeliveryStatusRead
	case "failed":
		return integrations.DeliveryStatusFailed
	default:
		return ""
	}
}
