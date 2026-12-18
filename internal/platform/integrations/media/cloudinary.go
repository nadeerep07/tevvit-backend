package media

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// ProviderCloudinary is the canonical provider identifier for Cloudinary storage.
	ProviderCloudinary = "cloudinary"
	// DefaultCloudinaryUploadBaseURL is the official Cloudinary Upload/Admin API base URL.
	DefaultCloudinaryUploadBaseURL = "https://api.cloudinary.com"
	// DefaultCloudinaryDeliveryBaseURL is the official Cloudinary CDN delivery base URL.
	DefaultCloudinaryDeliveryBaseURL = "https://res.cloudinary.com"
	// DefaultCloudinaryHTTPTimeout is the default outbound HTTP timeout for Cloudinary API calls.
	DefaultCloudinaryHTTPTimeout = 15 * time.Second
	maxCloudinaryResponseBytes   = 1 << 20 // 1 MiB
)

// CloudinaryConfig holds server-side Cloudinary credentials and endpoint settings.
// APISecret must NEVER be exposed to web/mobile clients, serialized into grants, or logged.
type CloudinaryConfig struct {
	CloudName           string
	APIKey              string
	APISecret           string
	UploadBaseURL       string
	DeliveryBaseURL     string
	HTTPTimeout         time.Duration
	Policy              UploadPolicy
	DefaultSignedURLTTL time.Duration
	// SignatureAlgorithm selects "sha1" (Cloudinary default) or "sha256" for upload/destroy signing.
	SignatureAlgorithm string
	// UploadPreset optionally names a Cloudinary *signed* upload preset applied to private
	// (work-order) uploads. It is included in the signed parameters.
	UploadPreset string
}

// LoadCloudinaryConfigFromEnv loads Cloudinary configuration from standard environment variables.
func LoadCloudinaryConfigFromEnv() CloudinaryConfig {
	uploadBase := strings.TrimSpace(os.Getenv("CLOUDINARY_UPLOAD_BASE_URL"))
	if uploadBase == "" {
		uploadBase = DefaultCloudinaryUploadBaseURL
	}
	deliveryBase := strings.TrimSpace(os.Getenv("CLOUDINARY_DELIVERY_BASE_URL"))
	if deliveryBase == "" {
		deliveryBase = DefaultCloudinaryDeliveryBaseURL
	}
	sigAlgo := strings.ToLower(strings.TrimSpace(os.Getenv("CLOUDINARY_SIGNATURE_ALGORITHM")))
	if sigAlgo != "sha256" {
		sigAlgo = "sha1"
	}
	return CloudinaryConfig{
		CloudName:           strings.TrimSpace(os.Getenv("CLOUDINARY_CLOUD_NAME")),
		APIKey:              strings.TrimSpace(os.Getenv("CLOUDINARY_API_KEY")),
		APISecret:           strings.TrimSpace(os.Getenv("CLOUDINARY_API_SECRET")),
		UploadBaseURL:       strings.TrimRight(uploadBase, "/"),
		DeliveryBaseURL:     strings.TrimRight(deliveryBase, "/"),
		HTTPTimeout:         DefaultCloudinaryHTTPTimeout,
		Policy:              DefaultUploadPolicy(),
		DefaultSignedURLTTL: DefaultSignedURLTTL,
		SignatureAlgorithm:  sigAlgo,
		UploadPreset:        strings.TrimSpace(os.Getenv("CLOUDINARY_UPLOAD_PRESET")),
	}
}

// IsConfigured reports whether all required Cloudinary credentials are present.
func (c CloudinaryConfig) IsConfigured() bool {
	return strings.TrimSpace(c.CloudName) != "" &&
		strings.TrimSpace(c.APIKey) != "" &&
		strings.TrimSpace(c.APISecret) != ""
}

// String redacts APISecret so CloudinaryConfig is safe if accidentally formatted in logs.
func (c CloudinaryConfig) String() string {
	return fmt.Sprintf(
		"media.CloudinaryConfig{CloudName:%q APIKeySet:%t APISecretSet:%t UploadBaseURL:%q DeliveryBaseURL:%q SignatureAlgorithm:%q UploadPreset:%q}",
		c.CloudName,
		strings.TrimSpace(c.APIKey) != "",
		strings.TrimSpace(c.APISecret) != "",
		c.UploadBaseURL,
		c.DeliveryBaseURL,
		c.SignatureAlgorithm,
		c.UploadPreset,
	)
}

// CloudinaryStorage implements MediaStorage using the official Cloudinary signed upload
// and authenticated/public CDN delivery APIs.
type CloudinaryStorage struct {
	cfg        CloudinaryConfig
	httpClient *http.Client
	Now        func() time.Time
}

// NewCloudinaryStorage constructs a CloudinaryStorage adapter.
// If credentials are missing, construction succeeds and operations gracefully return
// ErrStorageUnavailable so core work-order registration is never blocked.
func NewCloudinaryStorage(cfg CloudinaryConfig, httpClient *http.Client) *CloudinaryStorage {
	if strings.TrimSpace(cfg.UploadBaseURL) == "" {
		cfg.UploadBaseURL = DefaultCloudinaryUploadBaseURL
	}
	cfg.UploadBaseURL = strings.TrimRight(cfg.UploadBaseURL, "/")
	if strings.TrimSpace(cfg.DeliveryBaseURL) == "" {
		cfg.DeliveryBaseURL = DefaultCloudinaryDeliveryBaseURL
	}
	cfg.DeliveryBaseURL = strings.TrimRight(cfg.DeliveryBaseURL, "/")
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = DefaultCloudinaryHTTPTimeout
	}
	if len(cfg.Policy.AllowedMIMETypes) == 0 && cfg.Policy.MaxBytes <= 0 {
		cfg.Policy = DefaultUploadPolicy()
	}
	if cfg.DefaultSignedURLTTL <= 0 {
		cfg.DefaultSignedURLTTL = DefaultSignedURLTTL
	}
	sigAlgo := strings.ToLower(strings.TrimSpace(cfg.SignatureAlgorithm))
	if sigAlgo != "sha256" {
		sigAlgo = "sha1"
	}
	cfg.SignatureAlgorithm = sigAlgo

	if httpClient == nil {
		httpClient = &http.Client{Timeout: cfg.HTTPTimeout}
	}

	return &CloudinaryStorage{
		cfg:        cfg,
		httpClient: httpClient,
		Now:        time.Now,
	}
}

func (s *CloudinaryStorage) nowUTC() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// GenerateSignedUpload validates the upload policy and returns a server-signed upload grant
// that allows a client to upload directly to Cloudinary without ever seeing APISecret.
func (s *CloudinaryStorage) GenerateSignedUpload(_ context.Context, req SignedUploadRequest) (SignedUploadGrant, error) {
	if !s.cfg.IsConfigured() {
		return SignedUploadGrant{}, ErrStorageUnavailable
	}
	if !req.Purpose.IsValid() {
		return SignedUploadGrant{}, fmt.Errorf("%w: %q", ErrInvalidPurpose, req.Purpose)
	}
	if err := s.cfg.Policy.Validate(req.MIMEType, req.SizeBytes); err != nil {
		return SignedUploadGrant{}, err
	}

	folder, err := BuildAssetFolder(req.OrganizationID, req.Purpose)
	if err != nil {
		return SignedUploadGrant{}, err
	}
	publicID, err := BuildAssetPublicID(req.OrganizationID, req.Purpose, req.AssetID)
	if err != nil {
		return SignedUploadGrant{}, err
	}

	isPublic := req.Purpose.IsPublic()
	deliveryType := "authenticated"
	if isPublic {
		deliveryType = "upload"
	}

	now := s.nowUTC()
	ttl := req.ExpiresIn
	if ttl <= 0 {
		ttl = DefaultUploadGrantTTL
	}
	ts := now.Unix()

	signedParams := map[string]string{
		"public_id": publicID,
		"timestamp": strconv.FormatInt(ts, 10),
		"type":      deliveryType,
	}
	if preset := strings.TrimSpace(s.cfg.UploadPreset); preset != "" && !isPublic {
		signedParams["upload_preset"] = preset
	}
	signature := SignCloudinaryParams(signedParams, s.cfg.APISecret, s.cfg.SignatureAlgorithm)

	return SignedUploadGrant{
		Provider:     ProviderCloudinary,
		UploadURL:    fmt.Sprintf("%s/v1_1/%s/image/upload", s.cfg.UploadBaseURL, url.PathEscape(s.cfg.CloudName)),
		Timestamp:    ts,
		Signature:    signature,
		PublicID:     publicID,
		Folder:       folder,
		APIKey:       s.cfg.APIKey,
		DeliveryType: deliveryType,
		IsPublic:     isPublic,
		ExpiresAt:    now.Add(ttl),
		Parameters:   signedParams,
	}, nil
}

// BuildDeliveryURL constructs an on-demand Cloudinary delivery URL.
// Work-order assets ALWAYS receive authenticated signed URLs (type=authenticated) even if
// AssetMetadata.IsPublic was mistakenly set to true. Only intentionally public purposes
// (ORGANIZATION_LOGO, SERVICE_CATEGORY_IMAGE) receive public CDN URLs.
func (s *CloudinaryStorage) BuildDeliveryURL(_ context.Context, asset AssetMetadata, opts DeliveryURLOptions) (string, error) {
	if !s.cfg.IsConfigured() {
		return "", ErrStorageUnavailable
	}
	publicID := strings.TrimSpace(asset.PublicID)
	if publicID == "" {
		return "", fmt.Errorf("%w: public_id is required", ErrInvalidAssetRequest)
	}
	if !asset.Purpose.IsValid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidPurpose, asset.Purpose)
	}

	transform := strings.Trim(strings.TrimSpace(opts.Transformation), "/")
	if transform == "" {
		transform = DefaultDeliveryTransform
	}

	// Defense-in-depth: work-order images can NEVER be delivered via public URLs.
	isPublic := asset.Purpose.IsPublic() && asset.IsPublic
	if isPublic {
		return fmt.Sprintf("%s/%s/image/upload/%s/%s",
			s.cfg.DeliveryBaseURL,
			url.PathEscape(s.cfg.CloudName),
			transform,
			publicID,
		), nil
	}

	toSign := transform + "/" + publicID
	sig := SignCloudinaryDeliveryPath(toSign, s.cfg.APISecret, s.cfg.SignatureAlgorithm)
	return fmt.Sprintf("%s/%s/image/authenticated/s--%s--/%s/%s",
		s.cfg.DeliveryBaseURL,
		url.PathEscape(s.cfg.CloudName),
		sig,
		transform,
		publicID,
	), nil
}

// BuildThumbnailURL constructs a 320x320 cropped thumbnail delivery URL while preserving
// authenticated vs public separation.
func (s *CloudinaryStorage) BuildThumbnailURL(ctx context.Context, asset AssetMetadata, opts DeliveryURLOptions) (string, error) {
	opts.Transformation = DefaultThumbnailTransform
	return s.BuildDeliveryURL(ctx, asset, opts)
}

// DeleteAsset removes an asset from Cloudinary using the signed Destroy API.
// Deleting an already-absent asset ("not found") is treated as idempotent success.
func (s *CloudinaryStorage) DeleteAsset(ctx context.Context, asset AssetMetadata) error {
	if !s.cfg.IsConfigured() {
		return ErrStorageUnavailable
	}
	publicID := strings.TrimSpace(asset.PublicID)
	if publicID == "" {
		return fmt.Errorf("%w: public_id is required", ErrInvalidAssetRequest)
	}
	if !asset.Purpose.IsValid() {
		return fmt.Errorf("%w: %q", ErrInvalidPurpose, asset.Purpose)
	}

	deliveryType := "authenticated"
	if asset.Purpose.IsPublic() && asset.IsPublic {
		deliveryType = "upload"
	}

	ts := strconv.FormatInt(s.nowUTC().Unix(), 10)
	signedParams := map[string]string{
		"public_id": publicID,
		"timestamp": ts,
		"type":      deliveryType,
	}
	sig := SignCloudinaryParams(signedParams, s.cfg.APISecret, s.cfg.SignatureAlgorithm)

	form := url.Values{}
	form.Set("public_id", publicID)
	form.Set("timestamp", ts)
	form.Set("type", deliveryType)
	form.Set("api_key", s.cfg.APIKey)
	form.Set("signature", sig)

	endpoint := fmt.Sprintf("%s/v1_1/%s/image/destroy", s.cfg.UploadBaseURL, url.PathEscape(s.cfg.CloudName))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build cloudinary destroy request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("cloudinary destroy request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCloudinaryResponseBytes))
	if err != nil {
		return fmt.Errorf("read cloudinary destroy response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("cloudinary destroy failed with http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Result string `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return fmt.Errorf("decode cloudinary destroy response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return errors.New("cloudinary destroy error: " + parsed.Error.Message)
	}
	if parsed.Result != "ok" && parsed.Result != "not found" {
		return fmt.Errorf("unexpected cloudinary destroy result %q", parsed.Result)
	}
	return nil
}

// VerifyUploadResponse checks the "signature" field Cloudinary returns from an upload.
// Cloudinary signs public_id and version with the account's API secret, so a match proves the
// asset exists under this public_id and was uploaded through this account.
func (s *CloudinaryStorage) VerifyUploadResponse(_ context.Context, publicID string, version int64, signature string) error {
	if !s.cfg.IsConfigured() {
		return ErrStorageUnavailable
	}
	publicID = strings.TrimSpace(publicID)
	signature = strings.ToLower(strings.TrimSpace(signature))
	if publicID == "" || version <= 0 || signature == "" {
		return fmt.Errorf("%w: public_id, version and signature are required", ErrUploadNotVerified)
	}
	expected := SignCloudinaryParams(map[string]string{
		"public_id": publicID,
		"version":   strconv.FormatInt(version, 10),
	}, s.cfg.APISecret, s.cfg.SignatureAlgorithm)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) != 1 {
		return ErrUploadNotVerified
	}
	return nil
}

// SignCloudinaryParams computes the official Cloudinary upload/destroy signature by sorting
// signable parameters alphabetically, joining as "k=v&...", appending apiSecret, and hashing.
// Algorithm supports "sha1" (default) or "sha256".
func SignCloudinaryParams(params map[string]string, apiSecret string, algorithm string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if strings.TrimSpace(v) == "" {
			continue
		}
		switch k {
		case "file", "cloud_name", "resource_type", "api_key", "signature":
			continue
		default:
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	payload := strings.Join(parts, "&") + apiSecret

	if strings.EqualFold(strings.TrimSpace(algorithm), "sha256") {
		sum := sha256.Sum256([]byte(payload))
		return hex.EncodeToString(sum[:])
	}
	sum := sha1.Sum([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// SignCloudinaryDeliveryPath computes the URL-safe Base64 token used inside Cloudinary's
// authenticated delivery URL segment `s--<token>--`.
func SignCloudinaryDeliveryPath(toSign string, apiSecret string, algorithm string) string {
	payload := []byte(toSign + apiSecret)
	if strings.EqualFold(strings.TrimSpace(algorithm), "sha256") {
		sum := sha256.Sum256(payload)
		return base64.URLEncoding.EncodeToString(sum[:])[:32]
	}
	sum := sha1.Sum(payload)
	return base64.URLEncoding.EncodeToString(sum[:])[:8]
}
