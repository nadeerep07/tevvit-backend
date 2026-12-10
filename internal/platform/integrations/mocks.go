package integrations

import (
	"context"
	"log/slog"
)

// WhatsAppTemplateRequest represents an outbound approved Meta template dispatch.
type WhatsAppTemplateRequest struct {
	OrganizationID  string
	RecipientE164   string
	TemplateName    string
	IdempotencyKey  string
	ButtonPayloadID string
}

// WhatsAppSender sends approved WhatsApp templates without blocking core domain transactions.
type WhatsAppSender interface {
	SendTemplate(ctx context.Context, req WhatsAppTemplateRequest) (providerMessageID string, err error)
}

// EmailRequest represents a transactional email payload.
type EmailRequest struct {
	To      string
	Subject string
	Body    string
}

// EmailSender dispatches transactional emails (invitations, password resets).
type EmailSender interface {
	Send(ctx context.Context, req EmailRequest) error
}

// MockWhatsAppSender logs template sends locally without ever contacting real customers.
type MockWhatsAppSender struct {
	Logger *slog.Logger
}

func (m MockWhatsAppSender) SendTemplate(_ context.Context, req WhatsAppTemplateRequest) (string, error) {
	if m.Logger != nil {
		m.Logger.Info("mock whatsapp template dispatched",
			"organization_id", req.OrganizationID,
			"template", req.TemplateName,
			"idempotency_key", req.IdempotencyKey,
		)
	}
	return "mock_wamid_" + req.IdempotencyKey, nil
}

// MockEmailSender logs transactional emails locally without calling external SMTP/SES.
type MockEmailSender struct {
	Logger *slog.Logger
}

func (m MockEmailSender) Send(_ context.Context, req EmailRequest) error {
	if m.Logger != nil {
		m.Logger.Info("mock email dispatched", "subject", req.Subject)
	}
	return nil
}
