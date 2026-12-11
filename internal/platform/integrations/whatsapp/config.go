package whatsapp

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	// DefaultAPIVersion is the default Meta Graph API version used for WhatsApp Cloud API calls.
	DefaultAPIVersion = "v21.0"
	// DefaultBaseURL is the official Meta Graph API host.
	DefaultBaseURL = "https://graph.facebook.com"
	// DefaultHTTPTimeout is the default outbound HTTP timeout for Meta Graph API requests.
	DefaultHTTPTimeout = 15 * time.Second
)

// Config holds Meta WhatsApp Cloud API credentials and webhook verification settings.
// Credentials must always be supplied via environment variables or a secret manager,
// never hardcoded or committed to source control.
type Config struct {
	AccessToken        string
	PhoneNumberID      string
	APIVersion         string
	BaseURL            string
	AppSecret          string
	WebhookVerifyToken string
	HTTPTimeout        time.Duration
}

// LoadConfigFromEnv loads Meta WhatsApp Cloud API settings from standard environment variables.
func LoadConfigFromEnv() Config {
	apiVersion := strings.TrimSpace(os.Getenv("WHATSAPP_API_VERSION"))
	if apiVersion == "" {
		apiVersion = DefaultAPIVersion
	}
	baseURL := strings.TrimSpace(os.Getenv("WHATSAPP_API_BASE_URL"))
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return Config{
		AccessToken:        strings.TrimSpace(os.Getenv("WHATSAPP_ACCESS_TOKEN")),
		PhoneNumberID:      strings.TrimSpace(os.Getenv("WHATSAPP_PHONE_NUMBER_ID")),
		APIVersion:         apiVersion,
		BaseURL:            strings.TrimRight(baseURL, "/"),
		AppSecret:          strings.TrimSpace(os.Getenv("WHATSAPP_APP_SECRET")),
		WebhookVerifyToken: strings.TrimSpace(os.Getenv("WHATSAPP_WEBHOOK_VERIFY_TOKEN")),
		HTTPTimeout:        DefaultHTTPTimeout,
	}
}

// ValidateOutbound verifies that required outbound Cloud API credentials are present.
func (c Config) ValidateOutbound() error {
	if strings.TrimSpace(c.AccessToken) == "" {
		return errors.New("WHATSAPP_ACCESS_TOKEN is required")
	}
	if strings.TrimSpace(c.PhoneNumberID) == "" {
		return errors.New("WHATSAPP_PHONE_NUMBER_ID is required")
	}
	if strings.TrimSpace(c.APIVersion) == "" {
		return errors.New("WHATSAPP_API_VERSION must not be empty")
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		return errors.New("WHATSAPP_API_BASE_URL must not be empty")
	}
	return nil
}

// ValidateWebhook verifies that webhook verification and HMAC signing secrets are present.
func (c Config) ValidateWebhook() error {
	if strings.TrimSpace(c.WebhookVerifyToken) == "" {
		return errors.New("WHATSAPP_WEBHOOK_VERIFY_TOKEN is required")
	}
	if strings.TrimSpace(c.AppSecret) == "" {
		return errors.New("WHATSAPP_APP_SECRET is required")
	}
	return nil
}

// String redacts secrets so Config is safe if accidentally formatted in logs.
func (c Config) String() string {
	return fmt.Sprintf(
		"whatsapp.Config{PhoneNumberID:%q APIVersion:%q BaseURL:%q AccessTokenSet:%t AppSecretSet:%t VerifyTokenSet:%t}",
		c.PhoneNumberID,
		c.APIVersion,
		c.BaseURL,
		c.AccessToken != "",
		c.AppSecret != "",
		c.WebhookVerifyToken != "",
	)
}
