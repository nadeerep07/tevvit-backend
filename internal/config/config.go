package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config holds validated startup configuration for the Tevvit backend.
// Configuration is loaded once at process startup (fail-fast).
type Config struct {
	AppEnv           string
	LogLevel         string
	APIHost          string
	APIPort          string
	ReadTimeout      time.Duration
	WriteTimeout     time.Duration
	IdleTimeout      time.Duration
	DatabaseURL      string
	WhatsAppProvider string
	EmailProvider    string
	StorageProvider  string
}

// Load reads environment variables with safe local defaults and validates critical invariants.
func Load() (Config, error) {
	cfg := Config{
		AppEnv:           getEnv("APP_ENV", "local"),
		LogLevel:         getEnv("LOG_LEVEL", "info"),
		APIHost:          getEnv("API_HOST", "0.0.0.0"),
		APIPort:          getEnv("API_PORT", "8080"),
		ReadTimeout:      parseDuration("API_READ_TIMEOUT", 15*time.Second),
		WriteTimeout:     parseDuration("API_WRITE_TIMEOUT", 30*time.Second),
		IdleTimeout:      parseDuration("API_IDLE_TIMEOUT", 60*time.Second),
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		WhatsAppProvider: getEnv("WHATSAPP_PROVIDER", "mock"),
		EmailProvider:    getEnv("EMAIL_PROVIDER", "mock"),
		StorageProvider:  getEnv("STORAGE_PROVIDER", "mock"),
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
