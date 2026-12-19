package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/netiputil"
)

const localDefaultJWTSecret = "tevvit-local-dev-jwt-secret-change-in-production-32b"

// Config holds validated startup configuration for the Tevvit backend.
// Configuration is loaded once at process startup (fail-fast).
type Config struct {
	AppEnv                       string
	LogLevel                     string
	APIHost                      string
	APIPort                      string
	ReadTimeout                  time.Duration
	WriteTimeout                 time.Duration
	IdleTimeout                  time.Duration
	DatabaseURL                  string
	WhatsAppProvider             string
	EmailProvider                string
	StorageProvider              string
	JWTSecret                    string
	AccessTokenTTL               time.Duration
	RefreshTokenTTL              time.Duration
	SessionPolicies              domain.SessionPolicies
	AuthResetTokenTTL            time.Duration
	AppPublicWebURL              string
	SMTPHost                     string
	SMTPPort                     string
	SMTPFrom                     string
	SMTPUsername                 string
	SMTPPassword                 string
	CloudinaryCloudName          string
	CloudinaryAPIKey             string
	CloudinaryAPISecret          string
	CloudinaryUploadBaseURL      string
	CloudinaryDeliveryBaseURL    string
	CloudinarySignatureAlgorithm string
	CloudinaryUploadPreset       string
	MFAEncryptionKey             string
	CookieSecure                 bool
	CORSAllowedOrigins           []string
	TrustedProxies               []string
}

// Load reads environment variables with safe local defaults and validates critical invariants.
func Load() (Config, error) {
	appEnv := getEnv("APP_ENV", "local")
	jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if jwtSecret == "" && appEnv == "local" {
		jwtSecret = localDefaultJWTSecret
	}

	corsOrigins := parseCSV("CORS_ALLOWED_ORIGINS")
	if len(corsOrigins) == 0 && appEnv == "local" {
		corsOrigins = []string{
			"http://localhost:3000",
			"http://localhost:3001",
			"http://localhost:3002",
		}
	}

	publicWebURL := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_PUBLIC_WEB_URL")), "/")
	if publicWebURL == "" && appEnv == "local" {
		publicWebURL = "http://localhost:3000"
	}

	smtpPort := getEnv("SMTP_PORT", "")
	if smtpPort == "" {
		if appEnv == "local" {
			smtpPort = "1025"
		} else {
			smtpPort = "587"
		}
	}

	sessionPolicies, err := loadSessionPolicies()
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		AppEnv:                       appEnv,
		LogLevel:                     getEnv("LOG_LEVEL", "info"),
		APIHost:                      getEnv("API_HOST", "0.0.0.0"),
		APIPort:                      getEnv("API_PORT", "8080"),
		ReadTimeout:                  parseDuration("API_READ_TIMEOUT", 15*time.Second),
		WriteTimeout:                 parseDuration("API_WRITE_TIMEOUT", 30*time.Second),
		IdleTimeout:                  parseDuration("API_IDLE_TIMEOUT", 60*time.Second),
		DatabaseURL:                  os.Getenv("DATABASE_URL"),
		WhatsAppProvider:             strings.ToLower(getEnv("WHATSAPP_PROVIDER", "mock")),
		EmailProvider:                strings.ToLower(getEnv("EMAIL_PROVIDER", "mock")),
		StorageProvider:              strings.ToLower(getEnv("STORAGE_PROVIDER", "mock")),
		JWTSecret:                    jwtSecret,
		AccessTokenTTL:               parseDuration("ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL:              parseDuration("REFRESH_TOKEN_TTL", 12*time.Hour),
		SessionPolicies:              sessionPolicies,
		AuthResetTokenTTL:            parseDuration("AUTH_RESET_TOKEN_TTL", 15*time.Minute),
		AppPublicWebURL:              publicWebURL,
		SMTPHost:                     strings.TrimSpace(os.Getenv("SMTP_HOST")),
		SMTPPort:                     smtpPort,
		SMTPFrom:                     strings.TrimSpace(os.Getenv("SMTP_FROM")),
		SMTPUsername:                 strings.TrimSpace(os.Getenv("SMTP_USERNAME")),
		SMTPPassword:                 os.Getenv("SMTP_PASSWORD"),
		CloudinaryCloudName:          strings.TrimSpace(os.Getenv("CLOUDINARY_CLOUD_NAME")),
		CloudinaryAPIKey:             strings.TrimSpace(os.Getenv("CLOUDINARY_API_KEY")),
		CloudinaryAPISecret:          strings.TrimSpace(os.Getenv("CLOUDINARY_API_SECRET")),
		CloudinaryUploadBaseURL:      strings.TrimRight(strings.TrimSpace(os.Getenv("CLOUDINARY_UPLOAD_BASE_URL")), "/"),
		CloudinaryDeliveryBaseURL:    strings.TrimRight(strings.TrimSpace(os.Getenv("CLOUDINARY_DELIVERY_BASE_URL")), "/"),
		CloudinarySignatureAlgorithm: strings.ToLower(getEnv("CLOUDINARY_SIGNATURE_ALGORITHM", "sha1")),
		CloudinaryUploadPreset:       strings.TrimSpace(os.Getenv("CLOUDINARY_UPLOAD_PRESET")),
		MFAEncryptionKey:             strings.TrimSpace(os.Getenv("MFA_ENCRYPTION_KEY")),
		CookieSecure:                 parseBool("COOKIE_SECURE", appEnv != "local"),
		CORSAllowedOrigins:           corsOrigins,
		TrustedProxies:               parsePlainCSV("TRUSTED_PROXIES"),
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// RequirePlatformMFA reports whether every HQ admin must use two-step sign-in.
func (c Config) RequirePlatformMFA() bool {
	return c.AppEnv == "staging" || c.AppEnv == "production"
}

// Validate enforces fail-fast configuration safety.
func (c Config) Validate() error {
	switch c.AppEnv {
	case "local", "staging", "production":
	default:
		return fmt.Errorf("invalid APP_ENV %q: must be local, staging, or production", c.AppEnv)
	}

	if strings.TrimSpace(c.APIPort) == "" {
		return errors.New("API_PORT must not be empty")
	}

	if c.AccessTokenTTL <= 0 {
		return errors.New("ACCESS_TOKEN_TTL must be positive")
	}
	if c.RefreshTokenTTL <= 0 {
		return errors.New("REFRESH_TOKEN_TTL must be positive")
	}
	if c.SessionPolicies != nil {
		if err := c.SessionPolicies.Validate(); err != nil {
			return fmt.Errorf("invalid session policy configuration: %w", err)
		}
	}
	if c.AuthResetTokenTTL < 0 {
		return errors.New("AUTH_RESET_TOKEN_TTL must be positive")
	}

	emailProv := strings.ToLower(strings.TrimSpace(c.EmailProvider))
	if emailProv == "" {
		emailProv = "none"
	}
	switch emailProv {
	case "none", "mock", "smtp", "ses":
	default:
		return fmt.Errorf("invalid EMAIL_PROVIDER %q: must be none, mock, smtp, or ses", c.EmailProvider)
	}
	if emailProv == "smtp" {
		if strings.TrimSpace(c.SMTPHost) == "" {
			return errors.New("SMTP_HOST is required when EMAIL_PROVIDER=smtp")
		}
		if strings.TrimSpace(c.SMTPFrom) == "" {
			return errors.New("SMTP_FROM is required when EMAIL_PROVIDER=smtp")
		}
	}

	storageProv := strings.ToLower(strings.TrimSpace(c.StorageProvider))
	if storageProv == "" {
		storageProv = "mock"
	}
	switch storageProv {
	case "mock", "cloudinary", "s3":
	default:
		return fmt.Errorf("invalid STORAGE_PROVIDER %q: must be mock, cloudinary, or s3", c.StorageProvider)
	}

	if c.AppEnv == "staging" || c.AppEnv == "production" {
		if len(strings.TrimSpace(c.JWTSecret)) < 32 {
			return errors.New("JWT_SECRET must be at least 32 characters in staging and production")
		}
	} else if strings.TrimSpace(c.JWTSecret) == "" {
		return errors.New("JWT_SECRET must not be empty")
	}

	if c.AppEnv == "staging" || c.AppEnv == "production" {
		// SEC-T401-01: HQ admins must use two-step sign-in outside local development.
		if len(c.MFAEncryptionKey) != 64 {
			return errors.New("MFA_ENCRYPTION_KEY (64 hex characters) is required in staging and production")
		}
	}

	if c.AppEnv == "production" {
		if strings.TrimSpace(c.DatabaseURL) == "" {
			return errors.New("DATABASE_URL is required in production")
		}
		if c.WhatsAppProvider == "mock" || emailProv == "mock" || storageProv == "mock" {
			return errors.New("mock providers are forbidden in production")
		}
		if storageProv == "cloudinary" && (c.CloudinaryCloudName == "" || c.CloudinaryAPIKey == "" || c.CloudinaryAPISecret == "") {
			return errors.New("CLOUDINARY_CLOUD_NAME, CLOUDINARY_API_KEY and CLOUDINARY_API_SECRET are required when STORAGE_PROVIDER=cloudinary in production")
		}
	}

	if _, err := netiputil.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("invalid TRUSTED_PROXIES: %w", err)
	}

	return nil
}

func loadSessionPolicies() (domain.SessionPolicies, error) {
	policies := domain.DefaultSessionPolicies()
	prefixes := map[domain.SessionPolicyKey]string{
		domain.SessionPolicyHQ:              "SESSION_HQ",
		domain.SessionPolicyOwner:           "SESSION_OWNER_ADMIN",
		domain.SessionPolicyWorkspace:       "SESSION_WORKSPACE",
		domain.SessionPolicyWorkspaceDevice: "SESSION_WORKSPACE_DEVICE",
		domain.SessionPolicyMobile:          "SESSION_MOBILE",
	}
	for key, prefix := range prefixes {
		policy := policies[key]
		for _, setting := range []struct {
			name string
			dst  *time.Duration
		}{
			{name: prefix + "_ACCESS_TOKEN_TTL", dst: &policy.AccessTokenTTL},
			{name: prefix + "_IDLE_TIMEOUT", dst: &policy.IdleTimeout},
			{name: prefix + "_ABSOLUTE_TIMEOUT", dst: &policy.AbsoluteTimeout},
		} {
			if raw := strings.TrimSpace(os.Getenv(setting.name)); raw != "" {
				value, err := time.ParseDuration(raw)
				if err != nil || value <= 0 {
					return nil, fmt.Errorf("%s must be a positive Go duration", setting.name)
				}
				*setting.dst = value
			}
		}
		policies[key] = policy
	}
	if err := policies.Validate(); err != nil {
		return nil, err
	}
	return policies, nil
}

// ListenAddr returns host:port for net/http.Server.
func (c Config) ListenAddr() string {
	return c.APIHost + ":" + c.APIPort
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func parseDuration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func parseBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func parseCSV(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimRight(strings.TrimSpace(p), "/"); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parsePlainCSV(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
