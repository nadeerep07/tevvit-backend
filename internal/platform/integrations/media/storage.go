package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// DefaultMaxUploadBytes is the default per-asset size ceiling (10 MiB).
	DefaultMaxUploadBytes int64 = 10 * 1024 * 1024
	// DefaultSignedURLTTL is the default expiry window for authenticated delivery URLs.
	DefaultSignedURLTTL = 15 * time.Minute
	// DefaultUploadGrantTTL is the default expiry window for client signed upload grants.
	DefaultUploadGrantTTL = 10 * time.Minute
	// DefaultThumbnailTransform is the standard square thumbnail transform for grid previews.
	DefaultThumbnailTransform = "c_fill,w_320,h_320,f_auto,q_auto"
	// DefaultDeliveryTransform is the default optimized delivery transform.
	DefaultDeliveryTransform = "f_auto,q_auto"
)

var (
	// ErrStorageUnavailable indicates the configured media storage provider is unavailable
	// or unconfigured. Callers must treat this gracefully so core work-order operations are never blocked.
	ErrStorageUnavailable = errors.New("media storage provider unavailable")
	// ErrInvalidPurpose indicates an unrecognized AssetPurpose value.
	ErrInvalidPurpose = errors.New("invalid media asset purpose")
	// ErrUnsupportedMIMEType indicates a MIME type outside the allowed upload policy.
	ErrUnsupportedMIMEType = errors.New("unsupported media MIME type")
	// ErrFileTooLarge indicates a file size outside the allowed upload policy.
	ErrFileTooLarge = errors.New("media file exceeds maximum allowed size")
	// ErrInvalidAssetRequest indicates missing or malformed request fields.
	ErrInvalidAssetRequest = errors.New("invalid media asset request")
	// ErrUploadNotVerified indicates the provider's upload-response signature did not match,
	// so the client cannot prove the asset was really uploaded through a Tevvit grant.
	ErrUploadNotVerified = errors.New("media upload could not be verified")
)

// AssetPurpose categorizes why a media asset is stored and dictates its visibility boundary.
type AssetPurpose string

const (
	PurposeWorkOrderIntake      AssetPurpose = "WORK_ORDER_INTAKE"
	PurposeWorkOrderDamage      AssetPurpose = "WORK_ORDER_DAMAGE"
	PurposeWorkOrderInspection  AssetPurpose = "WORK_ORDER_INSPECTION"
	PurposeWorkOrderProgress    AssetPurpose = "WORK_ORDER_PROGRESS"
	PurposeWorkOrderCompletion  AssetPurpose = "WORK_ORDER_COMPLETION"
	PurposeOrganizationLogo     AssetPurpose = "ORGANIZATION_LOGO"
	PurposeServiceCategoryImage AssetPurpose = "SERVICE_CATEGORY_IMAGE"
)

// IsValid reports whether p is a recognized Tevvit media asset purpose.
func (p AssetPurpose) IsValid() bool {
	switch p {
	case PurposeWorkOrderIntake,
		PurposeWorkOrderDamage,
		PurposeWorkOrderInspection,
		PurposeWorkOrderProgress,
		PurposeWorkOrderCompletion,
		PurposeOrganizationLogo,
		PurposeServiceCategoryImage:
		return true
	default:
		return false
	}
}

// IsPublic reports whether assets of this purpose are intentionally public.
// Work-order photographs are strictly private/authenticated and always return false.
func (p AssetPurpose) IsPublic() bool {
	switch p {
	case PurposeOrganizationLogo, PurposeServiceCategoryImage:
		return true
	default:
		return false
	}
}

// PathSegment returns the lowercase, URL-safe folder segment for this purpose.
func (p AssetPurpose) PathSegment() string {
	return strings.ToLower(string(p))
}

// UploadPolicy defines file validation constraints enforced before issuing a signed upload grant.
type UploadPolicy struct {
	AllowedMIMETypes []string
	MaxBytes         int64
}

// DefaultUploadPolicy returns Tevvit's standard image upload policy (JPEG, PNG, WebP up to 10 MiB).
func DefaultUploadPolicy() UploadPolicy {
	return UploadPolicy{
		AllowedMIMETypes: []string{
			"image/jpeg",
			"image/png",
			"image/webp",
		},
		MaxBytes: DefaultMaxUploadBytes,
	}
}

// Validate checks that the MIME type and byte size satisfy the upload policy.
func (p UploadPolicy) Validate(mimeType string, sizeBytes int64) error {
	normalizedMIME := strings.ToLower(strings.TrimSpace(mimeType))
	if normalizedMIME == "" {
		return fmt.Errorf("%w: empty MIME type", ErrUnsupportedMIMEType)
	}

	allowed := p.AllowedMIMETypes
	if len(allowed) == 0 {
		allowed = DefaultUploadPolicy().AllowedMIMETypes
	}
	matched := false
	for _, candidate := range allowed {
		if strings.ToLower(strings.TrimSpace(candidate)) == normalizedMIME {
			matched = true
			break
		}
	}
	if !matched {
		return fmt.Errorf("%w: %q", ErrUnsupportedMIMEType, normalizedMIME)
	}

	maxBytes := p.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxUploadBytes
	}
	if sizeBytes <= 0 {
		return fmt.Errorf("%w: size_bytes must be positive", ErrInvalidAssetRequest)
	}
	if sizeBytes > maxBytes {
		return fmt.Errorf("%w: %d bytes exceeds limit of %d bytes", ErrFileTooLarge, sizeBytes, maxBytes)
	}
	return nil
}

// HashOrganizationID derives a deterministic, non-PII, fixed-length tenant hash for storage paths.
func HashOrganizationID(orgID string) (string, error) {
	trimmed := strings.TrimSpace(orgID)
	if trimmed == "" {
		return "", fmt.Errorf("%w: organization_id is required", ErrInvalidAssetRequest)
	}
	sum := sha256.Sum256([]byte("tevvit-org:" + trimmed))
	return hex.EncodeToString(sum[:12]), nil
}

// NewAssetID generates a cryptographically random, URL-safe, non-PII asset identifier.
func NewAssetID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate asset id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// BuildAssetFolder constructs the tenant-scoped, non-PII folder path: tevvit/<org_hash>/<purpose>.
func BuildAssetFolder(orgID string, purpose AssetPurpose) (string, error) {
	if !purpose.IsValid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidPurpose, purpose)
	}
	orgHash, err := HashOrganizationID(orgID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("tevvit/%s/%s", orgHash, purpose.PathSegment()), nil
}

// BuildAssetPublicID constructs the tenant-scoped, non-PII public ID:
// tevvit/<org_hash>/<purpose>/<asset_id>.
func BuildAssetPublicID(orgID string, purpose AssetPurpose, assetID string) (string, error) {
	folder, err := BuildAssetFolder(orgID, purpose)
	if err != nil {
		return "", err
	}
	cleanAssetID := strings.TrimSpace(assetID)
	if cleanAssetID == "" {
		generated, genErr := NewAssetID()
		if genErr != nil {
			return "", genErr
		}
		cleanAssetID = generated
	}
	if !isSafeAssetID(cleanAssetID) {
		return "", fmt.Errorf("%w: asset_id contains unsafe characters", ErrInvalidAssetRequest)
	}
	return folder + "/" + cleanAssetID, nil
}

func isSafeAssetID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		isLower := r >= 'a' && r <= 'z'
		isUpper := r >= 'A' && r <= 'Z'
		isDigit := r >= '0' && r <= '9'
		if !isLower && !isUpper && !isDigit && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// SignedUploadRequest describes a client's intent to upload a single media asset.
type SignedUploadRequest struct {
	OrganizationID string
	Purpose        AssetPurpose
	AssetID        string
	MIMEType       string
	SizeBytes      int64
	ExpiresIn      time.Duration
}

// SignedUploadGrant contains the time-bound, server-signed parameters a client needs
// to upload directly to the media storage provider. It NEVER contains any API secret.
type SignedUploadGrant struct {
	Provider     string            `json:"provider"`
	UploadURL    string            `json:"upload_url"`
	Timestamp    int64             `json:"timestamp"`
	Signature    string            `json:"signature"`
	PublicID     string            `json:"public_id"`
	Folder       string            `json:"folder"`
	APIKey       string            `json:"api_key"`
	DeliveryType string            `json:"delivery_type"`
	IsPublic     bool              `json:"is_public"`
	ExpiresAt    time.Time         `json:"expires_at"`
	Parameters   map[string]string `json:"parameters,omitempty"`
}

// AssetMetadata stores provider-independent, durable references to an uploaded asset.
// Temporary signed delivery URLs must NEVER be persisted here; always generate them on demand.
type AssetMetadata struct {
	Provider        string       `json:"provider"`
	ProviderAssetID string       `json:"provider_asset_id"`
	PublicID        string       `json:"public_id"`
	Purpose         AssetPurpose `json:"purpose"`
	MIMEType        string       `json:"mime_type"`
	SizeBytes       int64        `json:"size_bytes"`
	IsPublic        bool         `json:"is_public"`
}

// DeliveryURLOptions customizes on-demand delivery URL generation.
type DeliveryURLOptions struct {
	ExpiresIn      time.Duration
	Transformation string
}

// MediaStorage is the provider-independent port for Tevvit media uploads, delivery, and deletion.
type MediaStorage interface {
	GenerateSignedUpload(ctx context.Context, req SignedUploadRequest) (SignedUploadGrant, error)
	BuildDeliveryURL(ctx context.Context, asset AssetMetadata, opts DeliveryURLOptions) (string, error)
	BuildThumbnailURL(ctx context.Context, asset AssetMetadata, opts DeliveryURLOptions) (string, error)
	DeleteAsset(ctx context.Context, asset AssetMetadata) error
	// VerifyUploadResponse checks the signature the provider returned to the client after a
	// direct upload. It proves publicID was really uploaded with this account's credentials.
	VerifyUploadResponse(ctx context.Context, publicID string, version int64, signature string) error
}
