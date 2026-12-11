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
