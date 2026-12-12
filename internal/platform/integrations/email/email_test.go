package email

import (
	"context"
	"errors"
	"net/smtp"
	"strings"
	"testing"
)

func TestNoopEmailSender(t *testing.T) {
	s := NoopEmailSender{}
	if s.Enabled() {
		t.Fatalf("expected NoopEmailSender.Enabled() == false")
	}
	if err := s.Send(context.Background(), Message{To: "a@b.com", Subject: "Hi", TextBody: "Body"}); !errors.Is(err, ErrEmailUnavailable) {
		t.Fatalf("expected ErrEmailUnavailable, got %v", err)
	}
}

func TestMockEmailSender(t *testing.T) {
	s := NewMockEmailSender()
	if !s.Enabled() {
		t.Fatalf("expected MockEmailSender.Enabled() == true")
	}
	if err := s.Send(context.Background(), Message{To: "user@shop.ae", Subject: "Reset", TextBody: "Link"}); err != nil {
		t.Fatalf("Send error = %v", err)
	}
	msgs := s.Messages()
	if len(msgs) != 1 || msgs[0].To != "user@shop.ae" {
		t.Fatalf("unexpected captured messages: %+v", msgs)
	}
	s.Reset()
	if len(s.Messages()) != 0 {
		t.Fatalf("expected 0 messages after Reset")
	}
}

func TestSMTPSender_HeaderSanitizationAndSend(t *testing.T) {
	s, err := NewSMTPSender(SMTPConfig{
		Host: "localhost",
		Port: "1025",
		From: "no-reply@tevvit.com",
	})
	if err != nil {
		t.Fatalf("NewSMTPSender error = %v", err)
	}

	var gotAddr, gotFrom string
	var gotTo []string
	var gotPayload string
	s.sendMail = func(addr string, _ smtp.Auth, from string, to []string, msg []byte) error {
		gotAddr = addr
		gotFrom = from
		gotTo = to
		gotPayload = string(msg)
		return nil
	}

	err = s.Send(context.Background(), Message{
		To:       "owner@shop.ae\r\nBcc:evil@attacker.com",
		Subject:  "Reset Password\r\n",
		TextBody: "Hello",
	})
	if err != nil {
		t.Fatalf("SMTPSender.Send error = %v", err)
	}
	if gotAddr != "localhost:1025" || gotFrom != "no-reply@tevvit.com" {
		t.Fatalf("unexpected addr/from: %q %q", gotAddr, gotFrom)
	}
	if len(gotTo) != 1 || strings.ContainsAny(gotTo[0], "\r\n") {
		t.Fatalf("expected sanitized To header, got %+v", gotTo)
	}
	if strings.Contains(gotPayload, "\r\nBcc:evil@attacker.com") {
		t.Fatalf("CRLF injection was not stripped from payload: %q", gotPayload)
	}
}
