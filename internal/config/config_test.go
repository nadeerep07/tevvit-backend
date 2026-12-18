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
	if cfg.RefreshTokenTTL != 12*time.Hour {
		t.Fatalf("RefreshTokenTTL = %v, want 12h", cfg.RefreshTokenTTL)
	}
	if got := cfg.SessionPolicies["hq"]; got.AccessTokenTTL != 5*time.Minute || got.IdleTimeout != 10*time.Minute || got.AbsoluteTimeout != 4*time.Hour {
		t.Fatalf("HQ session policy = %+v, want 5m/10m/4h", got)
	}
	if got := cfg.SessionPolicies["owner_admin"]; got.AccessTokenTTL != 10*time.Minute || got.IdleTimeout != 15*time.Minute || got.AbsoluteTimeout != 8*time.Hour {
		t.Fatalf("Owner Admin session policy = %+v, want 10m/15m/8h", got)
	}
	if got := cfg.SessionPolicies["workspace"]; got.AccessTokenTTL != 15*time.Minute || got.IdleTimeout != 30*time.Minute || got.AbsoluteTimeout != 12*time.Hour {
		t.Fatalf("Workspace session policy = %+v, want 15m/30m/12h", got)
	}
	if got := cfg.SessionPolicies["mobile"]; got.AccessTokenTTL != 15*time.Minute || got.IdleTimeout != 30*time.Minute || got.AbsoluteTimeout != 12*time.Hour {
		t.Fatalf("Mobile session policy = %+v, want 15m/30m/12h", got)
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

func TestLoad_SessionPolicyOverrides(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	t.Setenv("SESSION_HQ_ACCESS_TOKEN_TTL", "4m")
	t.Setenv("SESSION_OWNER_ADMIN_IDLE_TIMEOUT", "12m")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}
	if got := cfg.SessionPolicies["hq"].AccessTokenTTL; got != 4*time.Minute {
		t.Fatalf("HQ access TTL = %v, want 4m", got)
	}
	if got := cfg.SessionPolicies["owner_admin"].IdleTimeout; got != 12*time.Minute {
		t.Fatalf("Owner Admin idle timeout = %v, want 12m", got)
	}
	t.Setenv("SESSION_HQ_IDLE_TIMEOUT", "not-a-duration")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid session policy duration to fail configuration loading")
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
			MFAEncryptionKey: testMFAKey,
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

		CloudinaryCloudName: "demo-cloud",
		CloudinaryAPIKey:    "demo-key",
		CloudinaryAPISecret: "demo-secret",
		MFAEncryptionKey:    testMFAKey,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("expected EMAIL_PROVIDER=none and STORAGE_PROVIDER=cloudinary to be valid in production, got %v", err)
	}

	noCloudinaryKeys := base
	noCloudinaryKeys.CloudinaryAPISecret = ""
	if err := noCloudinaryKeys.Validate(); err == nil {
		t.Fatalf("expected STORAGE_PROVIDER=cloudinary without credentials to fail in production")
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

const testMFAKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestValidate_StagingAndProductionRequireMFAKey(t *testing.T) {
	for _, env := range []string{"staging", "production"} {
		cfg := Config{
			AppEnv: env, APIPort: "8080", DatabaseURL: "postgres://u:p@h/db", WhatsAppProvider: "meta",
			EmailProvider: "none", StorageProvider: "cloudinary", CloudinaryCloudName: "c", CloudinaryAPIKey: "k",
			CloudinaryAPISecret: "s", JWTSecret: "a-very-strong-production-secret-key-32-chars-min",
			AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: time.Hour, CookieSecure: true,
		}
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s without MFA_ENCRYPTION_KEY must fail", env)
		}
		cfg.MFAEncryptionKey = testMFAKey
		if err := cfg.Validate(); err != nil {
			t.Errorf("%s with MFA key: %v", env, err)
		}
		if !cfg.RequirePlatformMFA() {
			t.Errorf("%s must require platform MFA", env)
		}
	}
	if (Config{AppEnv: "local"}).RequirePlatformMFA() {
		t.Errorf("local must not require platform MFA")
	}
}
