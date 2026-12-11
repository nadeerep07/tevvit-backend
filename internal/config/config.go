package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const localDefaultJWTSecret = "tevvit-local-dev-jwt-secret-change-in-production-32b"

// Config holds validated startup configuration for the Tevvit backend.
// Configuration is loaded once at process startup (fail-fast).
type Config struct {
	AppEnv             string
	LogLevel           string
	APIHost            string
	APIPort            string
	ReadTimeout        time.Duration
	WriteTimeout       time.Duration
	IdleTimeout        time.Duration
	DatabaseURL        string
	WhatsAppProvider   string
	EmailProvider      string
	StorageProvider    string
	JWTSecret          string
	AccessTokenTTL     time.Duration
	RefreshTokenTTL    time.Duration
	CookieSecure       bool
	CORSAllowedOrigins []string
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

	cfg := Config{
		AppEnv:             appEnv,
		LogLevel:           getEnv("LOG_LEVEL", "info"),
		APIHost:            getEnv("API_HOST", "0.0.0.0"),
		APIPort:            getEnv("API_PORT", "8080"),
		ReadTimeout:        parseDuration("API_READ_TIMEOUT", 15*time.Second),
		WriteTimeout:       parseDuration("API_WRITE_TIMEOUT", 30*time.Second),
		IdleTimeout:        parseDuration("API_IDLE_TIMEOUT", 60*time.Second),
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		WhatsAppProvider:   getEnv("WHATSAPP_PROVIDER", "mock"),
		EmailProvider:      getEnv("EMAIL_PROVIDER", "mock"),
		StorageProvider:    getEnv("STORAGE_PROVIDER", "mock"),
		JWTSecret:          jwtSecret,
		AccessTokenTTL:     parseDuration("ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL:    parseDuration("REFRESH_TOKEN_TTL", 7*24*time.Hour),
		CookieSecure:       parseBool("COOKIE_SECURE", appEnv != "local"),
		CORSAllowedOrigins: corsOrigins,
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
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

	if c.AppEnv == "staging" || c.AppEnv == "production" {
		if len(strings.TrimSpace(c.JWTSecret)) < 32 {
			return errors.New("JWT_SECRET must be at least 32 characters in staging and production")
		}
	} else if strings.TrimSpace(c.JWTSecret) == "" {
		return errors.New("JWT_SECRET must not be empty")
	}

	if c.AppEnv == "production" {
		if strings.TrimSpace(c.DatabaseURL) == "" {
			return errors.New("DATABASE_URL is required in production")
		}
		if c.WhatsAppProvider == "mock" || c.EmailProvider == "mock" || c.StorageProvider == "mock" {
			return errors.New("mock providers are forbidden in production")
		}
	}

	return nil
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
