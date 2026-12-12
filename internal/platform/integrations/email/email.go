package email

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"sync"
)

// ErrEmailUnavailable indicates email delivery is disabled (EMAIL_PROVIDER=none) or unconfigured.
var ErrEmailUnavailable = errors.New("email delivery unavailable")

// Message represents a single outbound transactional email message.
type Message struct {
	To       string
	Subject  string
	TextBody string
}

// EmailSender is the provider-independent port for outbound transactional email.
type EmailSender interface {
	Send(ctx context.Context, msg Message) error
	Enabled() bool
}

// NoopEmailSender is used when EMAIL_PROVIDER=none (administrator-assisted recovery only).
type NoopEmailSender struct{}

func (NoopEmailSender) Enabled() bool {
	return false
}

func (NoopEmailSender) Send(_ context.Context, _ Message) error {
	return ErrEmailUnavailable
}

// MockEmailSender captures outbound messages in memory for local dev and automated tests.
type MockEmailSender struct {
	mu       sync.Mutex
	messages []Message
}

// NewMockEmailSender constructs a new in-memory MockEmailSender.
func NewMockEmailSender() *MockEmailSender {
	return &MockEmailSender{}
}

func (m *MockEmailSender) Enabled() bool {
	return true
}

func (m *MockEmailSender) Send(_ context.Context, msg Message) error {
	if strings.TrimSpace(msg.To) == "" {
		return errors.New("email recipient is required")
	}
	m.mu.Lock()
	m.messages = append(m.messages, msg)
	m.mu.Unlock()
	return nil
}

// Messages returns a copy of all captured messages.
func (m *MockEmailSender) Messages() []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Message, len(m.messages))
	copy(out, m.messages)
	return out
}

// Reset clears all captured messages.
func (m *MockEmailSender) Reset() {
	m.mu.Lock()
	m.messages = nil
	m.mu.Unlock()
}

// SMTPConfig configures stdlib net/smtp delivery (for Mailpit in local dev or live SMTP).
type SMTPConfig struct {
	Host     string
	Port     string
	From     string
	Username string
	Password string
}

// SMTPSender delivers email using Go's standard library net/smtp without third-party dependencies.
type SMTPSender struct {
	cfg      SMTPConfig
	sendMail func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
}

// NewSMTPSender constructs an SMTPSender after validating required configuration.
func NewSMTPSender(cfg SMTPConfig) (*SMTPSender, error) {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.Port = strings.TrimSpace(cfg.Port)
	cfg.From = strings.TrimSpace(cfg.From)
	if cfg.Port == "" {
		cfg.Port = "587"
	}
	if cfg.Host == "" || cfg.From == "" {
		return nil, ErrEmailUnavailable
	}
	return &SMTPSender{
		cfg:      cfg,
		sendMail: smtp.SendMail,
	}, nil
}

func (s *SMTPSender) Enabled() bool {
	return s != nil && s.cfg.Host != "" && s.cfg.From != ""
}

func (s *SMTPSender) Send(ctx context.Context, msg Message) error {
	if !s.Enabled() {
		return ErrEmailUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	to := sanitizeHeaderValue(msg.To)
	if to == "" {
		return errors.New("email recipient is required")
	}
	subject := sanitizeHeaderValue(msg.Subject)
	from := sanitizeHeaderValue(s.cfg.From)

	var auth smtp.Auth
	if strings.TrimSpace(s.cfg.Username) != "" {
		auth = smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
	}

	raw := fmt.Sprintf(
		"From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		from, to, subject, msg.TextBody,
	)

	addr := net.JoinHostPort(s.cfg.Host, s.cfg.Port)
	sendFn := s.sendMail
	if sendFn == nil {
		sendFn = smtp.SendMail
	}
	return sendFn(addr, auth, from, []string{to}, []byte(raw))
}

func sanitizeHeaderValue(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	return strings.TrimSpace(v)
}

// NewSenderFromConfig constructs the appropriate EmailSender from provider settings.
func NewSenderFromConfig(provider string, smtpCfg SMTPConfig) EmailSender {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "mock":
		return NewMockEmailSender()
	case "smtp":
		sender, err := NewSMTPSender(smtpCfg)
		if err != nil {
			return NoopEmailSender{}
		}
		return sender
	default:
		return NoopEmailSender{}
	}
}
