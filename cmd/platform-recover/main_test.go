package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

func TestValidateRecoverConfig(t *testing.T) {
	t.Run("missing DATABASE_URL", func(t *testing.T) {
		cfg := recoverConfig{Email: "founder@tevvit.com"}
		_, err := validateRecoverConfig(&cfg, nil, nil)
		if !errors.Is(err, errMissingDatabase) {
			t.Fatalf("got %v, want errMissingDatabase", err)
		}
	})

	t.Run("invalid email", func(t *testing.T) {
		cfg := recoverConfig{DatabaseURL: "postgres://localhost/tevvit", Email: "not-an-email"}
		_, err := validateRecoverConfig(&cfg, nil, nil)
		if !errors.Is(err, errInvalidEmail) {
			t.Fatalf("got %v, want errInvalidEmail", err)
		}
	})

	t.Run("weak explicit password rejected", func(t *testing.T) {
		cfg := recoverConfig{
			DatabaseURL: "postgres://localhost/tevvit",
			Email:       "founder@tevvit.com",
			Password:    "weak",
		}
		_, err := validateRecoverConfig(&cfg, nil, nil)
		if !errors.Is(err, authdomain.ErrWeakPassword) {
			t.Fatalf("got %v, want ErrWeakPassword", err)
		}
	})

	t.Run("auto-generates strong password when omitted", func(t *testing.T) {
		cfg := recoverConfig{
			DatabaseURL: "postgres://localhost/tevvit",
			Email:       "Founder@Tevvit.com",
		}
		generated, err := validateRecoverConfig(&cfg, nil, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !generated {
			t.Fatalf("expected generated=true")
		}
		if cfg.Email != "founder@tevvit.com" {
			t.Fatalf("expected normalized email, got %q", cfg.Email)
		}
		if err := authdomain.ValidatePasswordStrength(cfg.Password); err != nil {
			t.Fatalf("generated password failed strength check: %v", err)
		}
	})

	t.Run("interactive stdin reads password", func(t *testing.T) {
		cfg := recoverConfig{
			DatabaseURL: "postgres://localhost/tevvit",
			Email:       "founder@tevvit.com",
			Interactive: true,
		}
		var out bytes.Buffer
		generated, err := validateRecoverConfig(&cfg, strings.NewReader("StrongInteractive123\n"), &out)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if generated || cfg.Password != "StrongInteractive123" {
			t.Fatalf("unexpected interactive result: generated=%v pw=%q", generated, cfg.Password)
		}
	})
}
