package media

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ProviderMock = "mock"

// MockMediaStorage is a deterministic, in-memory MediaStorage implementation for local
// development and unit tests. It enforces the same UploadPolicy, non-PII pathing, and
// authenticated-vs-public URL separation as CloudinaryStorage.
type MockMediaStorage struct {
	Policy      UploadPolicy
	Unavailable bool
	Now         func() time.Time

	mu        sync.Mutex
	Generated []SignedUploadGrant
	Deleted   []string
}

// NewMockMediaStorage creates a MockMediaStorage with Tevvit's default upload policy.
func NewMockMediaStorage() *MockMediaStorage {
	return &MockMediaStorage{
		Policy: DefaultUploadPolicy(),
		Now:    time.Now,
	}
}

func (m *MockMediaStorage) nowUTC() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (m *MockMediaStorage) effectivePolicy() UploadPolicy {
	if len(m.Policy.AllowedMIMETypes) == 0 && m.Policy.MaxBytes <= 0 {
		return DefaultUploadPolicy()
	}
	return m.Policy
}

func (m *MockMediaStorage) GenerateSignedUpload(_ context.Context, req SignedUploadRequest) (SignedUploadGrant, error) {
	if m.Unavailable {
		return SignedUploadGrant{}, ErrStorageUnavailable
	}
	if !req.Purpose.IsValid() {
		return SignedUploadGrant{}, fmt.Errorf("%w: %q", ErrInvalidPurpose, req.Purpose)
	}
	if err := m.effectivePolicy().Validate(req.MIMEType, req.SizeBytes); err != nil {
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

	now := m.nowUTC()
	ttl := req.ExpiresIn
	if ttl <= 0 {
		ttl = DefaultUploadGrantTTL
	}
	ts := now.Unix()
	params := map[string]string{
		"public_id": publicID,
		"timestamp": strconv.FormatInt(ts, 10),
		"type":      deliveryType,
	}

	grant := SignedUploadGrant{
		Provider:     ProviderMock,
		UploadURL:    "https://mock-media.tevvit.local/upload",
		Timestamp:    ts,
		Signature:    "mock_sig_" + strconv.FormatInt(ts, 10),
		PublicID:     publicID,
		Folder:       folder,
		APIKey:       "mock_api_key",
		DeliveryType: deliveryType,
		IsPublic:     isPublic,
		ExpiresAt:    now.Add(ttl),
		Parameters:   params,
	}

	m.mu.Lock()
	m.Generated = append(m.Generated, grant)
	m.mu.Unlock()

	return grant, nil
}

func (m *MockMediaStorage) BuildDeliveryURL(_ context.Context, asset AssetMetadata, opts DeliveryURLOptions) (string, error) {
	if m.Unavailable {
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

	if asset.Purpose.IsPublic() && asset.IsPublic {
		return fmt.Sprintf("https://mock-media.tevvit.local/upload/%s/%s", transform, publicID), nil
	}
	return fmt.Sprintf("https://mock-media.tevvit.local/authenticated/s--mocktokn--/%s/%s", transform, publicID), nil
}

func (m *MockMediaStorage) BuildThumbnailURL(ctx context.Context, asset AssetMetadata, opts DeliveryURLOptions) (string, error) {
	opts.Transformation = DefaultThumbnailTransform
	return m.BuildDeliveryURL(ctx, asset, opts)
}

func (m *MockMediaStorage) DeleteAsset(_ context.Context, asset AssetMetadata) error {
	if m.Unavailable {
		return ErrStorageUnavailable
	}
	publicID := strings.TrimSpace(asset.PublicID)
	if publicID == "" {
		return fmt.Errorf("%w: public_id is required", ErrInvalidAssetRequest)
	}

	m.mu.Lock()
	m.Deleted = append(m.Deleted, publicID)
	m.mu.Unlock()
	return nil
}

// VerifyUploadResponse accepts any upload in mock mode: no real provider signs responses.
func (m *MockMediaStorage) VerifyUploadResponse(_ context.Context, publicID string, _ int64, _ string) error {
	if m.Unavailable {
		return ErrStorageUnavailable
	}
	if strings.TrimSpace(publicID) == "" {
		return fmt.Errorf("%w: public_id is required", ErrInvalidAssetRequest)
	}
	return nil
}
