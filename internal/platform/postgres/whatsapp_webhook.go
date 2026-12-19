package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	notifapp "github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/outbox"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

var (
	_ whatsapp.DeliveryRecorder      = (*OutboxRepo)(nil)
	_ whatsapp.QuotationReplyHandler = rtWhatsAppReplyAdapter{}
	_ whatsapp.CancelRequestHandler  = rtWhatsAppReplyAdapter{}
)

// HandleCancelRequest records a "Cancel booking" tap for staff to confirm in Workspace.
func (a rtWhatsAppReplyAdapter) HandleCancelRequest(ctx context.Context, reply whatsapp.QuotationReply) error {
	orgID, woID := reply.Payload.OrganizationID, reply.Payload.WorkOrderID
	if !uuidRegex.MatchString(orgID) || !uuidRegex.MatchString(woID) {
		return fmt.Errorf("%w: malformed identifiers", whatsapp.ErrReplyRejected)
	}
	err := a.wo.RequestCancellationFromCustomer(ctx, orgID, woID, "+"+strings.TrimPrefix(reply.SenderDigits, "+"), reply.MessageID)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, woapp.ErrCancelRequestWrongSender):
		return whatsapp.ErrReplyWrongSender
	case errors.Is(err, woapp.ErrCancelNotPossible), errors.Is(err, woapp.ErrCancelRequestsUnavailable):
		return fmt.Errorf("%w: %w", whatsapp.ErrReplyRejected, err)
	}
	return classifyReplyError(err)
}

// RecordDelivery applies a provider delivery callback to the job that sent the message.
// Duplicate and out-of-order callbacks match but change nothing. A FAILED callback also
// dead-letters the job, so it shows up in the shop's failed notifications and can be retried.
func (r *OutboxRepo) RecordDelivery(ctx context.Context, update whatsapp.DeliveryUpdate) (bool, error) {
	messageID := strings.TrimSpace(update.ProviderMessageID)
	if messageID == "" || !update.Status.IsValid() {
		return false, nil
	}
	occurredAt := update.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now()
	}

	tenants, err := listActiveReadyTenants(ctx, r.starter)
	if err != nil {
		return false, err
	}
	for _, info := range tenants {
		tctx, err := tenant.WithInfo(ctx, info)
		if err != nil {
			return false, err
		}
		matched := false
		err = tenant.WithTenantTx(tctx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
			var id, current string
			var rawPayload []byte
			err := tx.QueryRow(ctx, `
				SELECT id::text, COALESCE(delivery_status, 'SENT'), payload_json
				FROM notification_outbox
				WHERE provider_message_id = $1
				FOR UPDATE
			`, messageID).Scan(&id, &current, &rawPayload)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("find notification by provider message id: %w", err)
			}
			matched = true
			if !integrations.DeliveryStatus(current).CanTransitionTo(update.Status) {
				return nil
			}

			if update.Status != integrations.DeliveryStatusFailed {
				return tx.Exec(ctx, `
					UPDATE notification_outbox
					SET delivery_status = $2, delivery_updated_at = $3, updated_at = NOW()
					WHERE id = $1
				`, id, string(update.Status), occurredAt.UTC())
			}

			var env outboxPayloadEnvelope
			if err := json.Unmarshal(rawPayload, &env); err != nil {
				return fmt.Errorf("decode notification payload: %w", err)
			}
			env.Status = string(outbox.StatusDeadLettered)
			payload, err := json.Marshal(env)
			if err != nil {
				return fmt.Errorf("encode notification payload: %w", err)
			}
			return tx.Exec(ctx, `
				UPDATE notification_outbox
				SET delivery_status = $2, delivery_updated_at = $3, updated_at = NOW(),
					status = 'DEAD_LETTER', last_error = $4, payload_json = $5::jsonb
				WHERE id = $1
			`, id, string(update.Status), occurredAt.UTC(),
				fmt.Sprintf("WhatsApp delivery failed (%d): %s", update.ErrorCode, update.ErrorTitle), string(payload))
		})
		if err != nil {
			return false, fmt.Errorf("record delivery in %s: %w", info.SchemaName, err)
		}
		if matched {
			return true, nil
		}
	}
	return false, nil
}

// rtWhatsAppReplyAdapter applies WhatsApp button taps through the same quotation decision
// service used by staff and the customer portal.
type rtWhatsAppReplyAdapter struct {
	wo *woapp.Service
}

func (a rtWhatsAppReplyAdapter) HandleQuotationReply(ctx context.Context, reply whatsapp.QuotationReply) error {
	orgID, quoteID := reply.Payload.OrganizationID, reply.Payload.QuotationID
	if !uuidRegex.MatchString(orgID) || !uuidRegex.MatchString(quoteID) {
		return fmt.Errorf("%w: malformed identifiers", whatsapp.ErrReplyRejected)
	}

	var decision wodomain.QuotationDecision
	switch reply.Payload.Action {
	case whatsapp.ActionQuoteApprove:
		decision = wodomain.QuotationDecisionApproved
	case whatsapp.ActionQuoteDecline:
		decision = wodomain.QuotationDecisionRejected
	default:
		return fmt.Errorf("%w: unsupported action", whatsapp.ErrReplyRejected)
	}

	q, err := a.wo.GetQuotationByID(ctx, orgID, quoteID)
	if err != nil {
		return classifyReplyError(err)
	}
	if q == nil {
		return fmt.Errorf("%w: unknown quotation", whatsapp.ErrReplyRejected)
	}
	detail, err := a.wo.GetWorkOrderDetail(ctx, orgID, q.WorkOrderID)
	if err != nil {
		return classifyReplyError(err)
	}
	if detail.Customer == nil {
		return fmt.Errorf("%w: customer not found", whatsapp.ErrReplyRejected)
	}
	sender, senderErr := whatsapp.NormalizeE164Digits(reply.SenderDigits)
	customer, customerErr := whatsapp.NormalizeE164Digits(detail.Customer.Phone)
	if senderErr != nil || customerErr != nil || sender != customer {
		return whatsapp.ErrReplyWrongSender
	}

	_, err = a.wo.RecordQuotationResponse(ctx, orgID, quoteID, woapp.RecordQuotationResponseInput{
		Decision:        string(decision),
		Source:          wodomain.DecisionSourceWhatsAppButton,
		ExpectedVersion: reply.Payload.Version,
		ActorType:       wodomain.ActorTypeCustomerWhatsApp,
		IdempotencyKey:  "whatsapp:" + reply.MessageID,
	})
	var earlier *woapp.AlreadyAnsweredError
	if errors.As(err, &earlier) {
		return &whatsapp.AlreadyAnsweredError{
			Approved: earlier.Earlier == wodomain.QuotationDecisionApproved, StaffTold: earlier.StaffTold,
		}
	}
	var changed *woapp.PriceChangedError
	if errors.As(err, &changed) {
		return &whatsapp.PriceChangedError{Amount: notifapp.FormatMinorAmount(changed.TotalMinor, changed.Currency)}
	}
	return classifyReplyError(err)
}

// classifyReplyError marks business-rule failures as permanent. Everything else, including an
// optimistic version conflict, stays transient so Meta redelivers and the rules are re-evaluated.
func classifyReplyError(err error) error {
	if err == nil {
		return nil
	}
	for _, permanent := range []error{
		wodomain.ErrQuotationNotFound,
		wodomain.ErrWorkOrderNotFound,
		wodomain.ErrQuotationNotDecidable,
		wodomain.ErrInvalidTransition,
		wodomain.ErrInvalidQuotation,
		wodomain.ErrSubscriptionReadOnly,
		orgdomain.ErrOrganizationNotFound,
		orgdomain.ErrOrganizationSuspended,
		orgdomain.ErrOrganizationArchived,
	} {
		if errors.Is(err, permanent) {
			return fmt.Errorf("%w: %w", whatsapp.ErrReplyRejected, err)
		}
	}
	return err
}
