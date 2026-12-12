package domain

import (
	"errors"
	"time"
)

var (
	// ErrMediaAssetNotFound indicates the requested attachment does not exist or was deleted.
	ErrMediaAssetNotFound = errors.New("media asset not found")
	// ErrMediaAssetForbidden indicates the caller is not authorized to modify or delete the attachment.
	ErrMediaAssetForbidden = errors.New("not authorized to manage this media asset")
	// ErrMediaStorageUnavailable indicates the configured media storage provider is unreachable or unconfigured.
	ErrMediaStorageUnavailable = errors.New("media storage provider unavailable")
	// ErrInvalidMediaAsset indicates invalid attachment request metadata or policy violation.
	ErrInvalidMediaAsset = errors.New("invalid media asset")
)

// MediaAsset represents a durable tenant-scoped attachment metadata record in <tenant>.media_assets.
// Temporary signed delivery URLs are never persisted here and are generated on demand.
type MediaAsset struct {
	ID              string
	OrganizationID  string
	WorkOrderID     string
	Purpose         string
	Provider        string
	ProviderAssetID string
	PublicID        string
	ResourceType    string
	MIMEType        string
	BytesSize       int64
	IsPublic        bool
	UploadedBy      string
	CreatedAt       time.Time
	DeletedAt       *time.Time
}
