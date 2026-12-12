package config

import (
	"testing"
	"time"
)

func TestLoad_LocalDefaults(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("COOKIE_SECURE", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() local error = %v", err)
	}
	if len(cfg.JWTSecret) < 32 {
		t.Fatalf("expected safe local default JWTSecret >= 32 chars, got len=%d", len(cfg.JWTSecret))
	}
	if cfg.AccessTokenTTL != 15*time.Minute {
		t.Fatalf("AccessTokenTTL = %v, want 15m", cfg.AccessTokenTTL)
	}
	if cfg.RefreshTokenTTL != 7*24*time.Hour {
		t.Fatalf("RefreshTokenTTL = %v, want 168h", cfg.RefreshTokenTTL)
	}
	if cfg.AuthResetTokenTTL != 15*time.Minute {
		t.Fatalf("AuthResetTokenTTL = %v, want 15m", cfg.AuthResetTokenTTL)
	}
	if cfg.AppPublicWebURL != "http://localhost:3000" {
		t.Fatalf("AppPublicWebURL = %q, want http://localhost:3000", cfg.AppPublicWebURL)
	}
	if cfg.CookieSecure {
		t.Fatalf("CookieSecure = true in local default, want false")
	}
}

func TestValidate_StagingAndProductionRequireStrongJWTSecret(t *testing.T) {
	for _, env := range []string{"staging", "production"} {
		cfg := Config{
			AppEnv:           env,
			APIPort:          "8080",
			DatabaseURL:      "postgres://user:pass@localhost/tevvit",
			WhatsAppProvider: "meta",
			EmailProvider:    "ses",
			StorageProvider:  "s3",
			JWTSecret:        "too-short",
			AccessTokenTTL:   15 * time.Minute,
			RefreshTokenTTL:  7 * 24 * time.Hour,
			CookieSecure:     true,
		}
		if err := cfg.Validate(); err == nil {
			t.Errorf("expected Validate() error for short JWT_SECRET in %s", env)
		}

		cfg.JWTSecret = "a-very-strong-production-secret-key-32-chars-min"
		if err := cfg.Validate(); err != nil {
			t.Errorf("unexpected Validate() error in %s with strong secret: %v", env, err)
		}
	}
}

func TestValidate_EmailAndStorageProviders(t *testing.T) {
	base := Config{
		AppEnv:           "production",
		APIPort:          "8080",
		DatabaseURL:      "postgres://user:pass@localhost/tevvit",
		WhatsAppProvider: "meta",
		EmailProvider:    "none",
		StorageProvider:  "cloudinary",
		JWTSecret:        "a-very-strong-production-secret-key-32-chars-min",
		AccessTokenTTL:   15 * time.Minute,
		RefreshTokenTTL:  7 * 24 * time.Hour,
		CookieSecure:     true,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("expected EMAIL_PROVIDER=none and STORAGE_PROVIDER=cloudinary to be valid in production, got %v", err)
	}

	mockEmail := base
	mockEmail.EmailProvider = "mock"
	if err := mockEmail.Validate(); err == nil {
		t.Fatalf("expected EMAIL_PROVIDER=mock to be forbidden in production")
	}

	smtpMissingHost := base
	smtpMissingHost.EmailProvider = "smtp"
	if err := smtpMissingHost.Validate(); err == nil {
		t.Fatalf("expected EMAIL_PROVIDER=smtp without SMTP_HOST to fail validation")
	}

	smtpValid := base
	smtpValid.EmailProvider = "smtp"
	smtpValid.SMTPHost = "smtp.example.com"
	smtpValid.SMTPPort = "587"
	smtpValid.SMTPFrom = "no-reply@tevvit.com"
	if err := smtpValid.Validate(); err != nil {
		t.Fatalf("expected valid smtp config to pass, got %v", err)
	}
}

func TestValidate_TrustedProxies(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	t.Setenv("TRUSTED_PROXIES", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() with empty TRUSTED_PROXIES error = %v", err)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Fatalf("expected default empty TrustedProxies, got %v", cfg.TrustedProxies)
	}

	t.Setenv("TRUSTED_PROXIES", "127.0.0.1, 10.0.0.0/8, ::1")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() with valid TRUSTED_PROXIES error = %v", err)
	}
	if len(cfg.TrustedProxies) != 3 {
		t.Fatalf("len(TrustedProxies) = %d, want 3", len(cfg.TrustedProxies))
	}

	t.Setenv("TRUSTED_PROXIES", "10.0.0.0/8, not-a-cidr")
	if _, err := Load(); err == nil {
		t.Fatalf("expected Load() to fail fast on invalid TRUSTED_PROXIES")
	}
}
