package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// SignedUploadGrant holds server-signed upload parameters issued to a client.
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

// AttachmentView combines persisted MediaAsset metadata with freshly generated on-demand URLs.
type AttachmentView struct {
	domain.MediaAsset
	ThumbnailURL string
	DeliveryURL  string
}

// MediaAssetRepository persists durable work-order attachment metadata inside a tenant schema.
type MediaAssetRepository interface {
	Create(ctx context.Context, organizationID string, asset domain.MediaAsset) error
	GetByID(ctx context.Context, organizationID, workOrderID, assetID string) (*domain.MediaAsset, error)
	ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]domain.MediaAsset, error)
	SoftDelete(ctx context.Context, organizationID, workOrderID, assetID string, deletedAt time.Time) error
}

// MediaStoragePort abstracts direct-upload signing, delivery URL generation, and deletion.
type MediaStoragePort interface {
	GenerateSignedUpload(ctx context.Context, organizationID, purpose, assetID, mimeType string, bytesSize int64) (SignedUploadGrant, error)
	ValidateConfirmMetadata(organizationID, purpose, publicID, mimeType string, bytesSize int64) (normalizedPurpose, normalizedMIME string, err error)
	// VerifyUpload proves the client really uploaded publicID using the provider's response signature.
	VerifyUpload(ctx context.Context, publicID string, version int64, signature string) error
	BuildURLs(ctx context.Context, asset domain.MediaAsset) (thumbnailURL, deliveryURL string, err error)
	DeleteAsset(ctx context.Context, asset domain.MediaAsset) error
}

// PresignAttachmentInput captures client upload intent for POST /work-orders/{id}/attachments/presign.
type PresignAttachmentInput struct {
	Purpose   string
	MIMEType  string
	BytesSize int64
	FileName  string
}

// ConfirmAttachmentInput captures provider upload metadata for POST /work-orders/{id}/attachments/confirm.
type ConfirmAttachmentInput struct {
	Purpose         string
	Provider        string
	ProviderAssetID string
	PublicID        string
	ResourceType    string
	MIMEType        string
	BytesSize       int64
	UploadedBy      string
	// Version and Signature are copied from the provider's upload response and verified server-side.
	Version   int64
	Signature string
}

// PresignWorkOrderAttachment validates work-order ownership and upload policy, returning a short-lived signed upload grant.
func (s *Service) PresignWorkOrderAttachment(ctx context.Context, organizationID, workOrderID string, in PresignAttachmentInput) (SignedUploadGrant, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return SignedUploadGrant{}, domain.ErrWorkOrderNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return SignedUploadGrant{}, err
	}
	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return SignedUploadGrant{}, err
	}
	if wo == nil {
		return SignedUploadGrant{}, domain.ErrWorkOrderNotFound
	}
	if s.mediaStorage == nil {
		return SignedUploadGrant{}, domain.ErrMediaStorageUnavailable
	}

	purpose := strings.ToUpper(strings.TrimSpace(in.Purpose))
	if purpose == "" {
		purpose = "WORK_ORDER_INTAKE"
	}
	assetID, err := newUUIDv4()
	if err != nil {
		return SignedUploadGrant{}, err
	}
	grant, err := s.mediaStorage.GenerateSignedUpload(ctx, orgID, purpose, assetID, in.MIMEType, in.BytesSize)
	if err != nil {
		return SignedUploadGrant{}, err
	}
	return grant, nil
}

// ConfirmWorkOrderAttachment verifies uploaded asset metadata, persists durable identifiers (never temp URLs),
// and returns the AttachmentView with freshly generated short-lived delivery/thumbnail URLs.
func (s *Service) ConfirmWorkOrderAttachment(ctx context.Context, organizationID, workOrderID string, in ConfirmAttachmentInput) (AttachmentView, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return AttachmentView{}, domain.ErrWorkOrderNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return AttachmentView{}, err
	}
	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return AttachmentView{}, err
	}
	if wo == nil {
		return AttachmentView{}, domain.ErrWorkOrderNotFound
	}
	if s.mediaStorage == nil {
		return AttachmentView{}, domain.ErrMediaStorageUnavailable
	}

	purpose := strings.ToUpper(strings.TrimSpace(in.Purpose))
	if purpose == "" {
		purpose = "WORK_ORDER_INTAKE"
	}
	providerAssetID := strings.TrimSpace(in.ProviderAssetID)
	if providerAssetID == "" {
		return AttachmentView{}, fmt.Errorf("%w: provider_asset_id is required", domain.ErrInvalidMediaAsset)
	}
	publicID := strings.TrimSpace(in.PublicID)
	if publicID == "" {
		return AttachmentView{}, fmt.Errorf("%w: public_id is required", domain.ErrInvalidMediaAsset)
	}

	normPurpose, normMIME, err := s.mediaStorage.ValidateConfirmMetadata(orgID, purpose, publicID, in.MIMEType, in.BytesSize)
	if err != nil {
		return AttachmentView{}, err
	}
	if err := s.mediaStorage.VerifyUpload(ctx, publicID, in.Version, in.Signature); err != nil {
		return AttachmentView{}, err
	}

	resourceType := strings.ToUpper(strings.TrimSpace(in.ResourceType))
	if resourceType == "" {
		resourceType = "IMAGE"
	}
	switch resourceType {
	case "IMAGE", "VIDEO", "RAW":
	default:
		return AttachmentView{}, fmt.Errorf("%w: resource_type must be IMAGE, VIDEO, or RAW", domain.ErrInvalidMediaAsset)
	}

	provider := normalizeMediaProvider(in.Provider)
	assetID, err := newUUIDv4()
	if err != nil {
		return AttachmentView{}, err
	}
	now := s.now().UTC()
	asset := domain.MediaAsset{
		ID:              assetID,
		OrganizationID:  orgID,
		WorkOrderID:     woID,
		Purpose:         normPurpose,
		Provider:        provider,
		ProviderAssetID: providerAssetID,
		PublicID:        publicID,
		ResourceType:    resourceType,
		MIMEType:        normMIME,
		BytesSize:       in.BytesSize,
		IsPublic:        false, // Work-order attachments are strictly private/authenticated.
		UploadedBy:      strings.TrimSpace(in.UploadedBy),
		CreatedAt:       now,
	}

	if err := s.mediaAssets.Create(ctx, orgID, asset); err != nil {
		return AttachmentView{}, err
	}

	thumbURL, deliveryURL, urlErr := s.mediaStorage.BuildURLs(ctx, asset)
	if urlErr != nil && !errors.Is(urlErr, domain.ErrMediaStorageUnavailable) {
		return AttachmentView{}, urlErr
	}
	return AttachmentView{
		MediaAsset:   asset,
		ThumbnailURL: thumbURL,
		DeliveryURL:  deliveryURL,
	}, nil
}

// ListWorkOrderAttachments returns active attachments for workOrderID with freshly generated short-lived signed URLs.
func (s *Service) ListWorkOrderAttachments(ctx context.Context, organizationID, workOrderID string) ([]AttachmentView, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return nil, domain.ErrWorkOrderNotFound
	}
	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return nil, err
	}
	if wo == nil {
		return nil, domain.ErrWorkOrderNotFound
	}
	return s.listAttachmentViews(ctx, orgID, woID)
}

func (s *Service) listAttachmentViews(ctx context.Context, organizationID, workOrderID string) ([]AttachmentView, error) {
	if s.mediaAssets == nil {
		return []AttachmentView{}, nil
	}
	assets, err := s.mediaAssets.ListByWorkOrder(ctx, organizationID, workOrderID)
	if err != nil {
		return nil, err
	}
	out := make([]AttachmentView, 0, len(assets))
	for _, a := range assets {
		var thumbURL, deliveryURL string
		if s.mediaStorage != nil {
			thumbURL, deliveryURL, _ = s.mediaStorage.BuildURLs(ctx, a)
		}
		out = append(out, AttachmentView{
			MediaAsset:   a,
			ThumbnailURL: thumbURL,
			DeliveryURL:  deliveryURL,
		})
	}
	return out, nil
}

// DeleteWorkOrderAttachment soft-deletes an attachment in DB and deletes it from MediaStorage.
// Only OWNER, MANAGER, or the original uploader may delete an attachment.
func (s *Service) DeleteWorkOrderAttachment(ctx context.Context, organizationID, workOrderID, assetID, actorUserID, actorRole string) error {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	aID := strings.TrimSpace(assetID)
	if orgID == "" || woID == "" || aID == "" {
		return domain.ErrMediaAssetNotFound
	}
	if err := s.checkWriteAllowed(ctx, orgID); err != nil {
		return err
	}
	wo, err := s.workOrders.GetByID(ctx, orgID, woID)
	if err != nil {
		return err
	}
	if wo == nil {
		return domain.ErrWorkOrderNotFound
	}

	asset, err := s.mediaAssets.GetByID(ctx, orgID, woID, aID)
	if err != nil {
		return err
	}
	if asset == nil || asset.DeletedAt != nil {
		return domain.ErrMediaAssetNotFound
	}

	roleNorm := strings.ToUpper(strings.TrimSpace(actorRole))
	if roleNorm != "OWNER" && roleNorm != "MANAGER" && asset.UploadedBy != strings.TrimSpace(actorUserID) {
		return domain.ErrMediaAssetForbidden
	}

	if err := s.mediaAssets.SoftDelete(ctx, orgID, woID, aID, s.now().UTC()); err != nil {
		return err
	}
	if s.mediaStorage != nil {
		if err := s.mediaStorage.DeleteAsset(ctx, *asset); err != nil && !errors.Is(err, domain.ErrMediaStorageUnavailable) {
			return err
		}
	}
	return nil
}

func normalizeMediaProvider(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "S3":
		return "S3"
	default:
		return "CLOUDINARY"
	}
}

// InMemoryMediaAssetRepository is a thread-safe in-memory MediaAssetRepository for local dev & tests.
type InMemoryMediaAssetRepository struct {
	mu     sync.RWMutex
	assets map[string]domain.MediaAsset
	order  []string
}

// NewInMemoryMediaAssetRepository constructs an empty InMemoryMediaAssetRepository.
func NewInMemoryMediaAssetRepository() *InMemoryMediaAssetRepository {
	return &InMemoryMediaAssetRepository{
		assets: make(map[string]domain.MediaAsset),
	}
}

func (r *InMemoryMediaAssetRepository) Create(_ context.Context, organizationID string, asset domain.MediaAsset) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	asset.OrganizationID = organizationID
	r.assets[organizationID+"|"+asset.ID] = asset
	r.order = append(r.order, organizationID+"|"+asset.ID)
	return nil
}

func (r *InMemoryMediaAssetRepository) GetByID(_ context.Context, organizationID, workOrderID, assetID string) (*domain.MediaAsset, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.assets[organizationID+"|"+assetID]
	if !ok || a.WorkOrderID != workOrderID || a.DeletedAt != nil {
		return nil, nil
	}
	cp := a
	return &cp, nil
}

func (r *InMemoryMediaAssetRepository) ListByWorkOrder(_ context.Context, organizationID, workOrderID string) ([]domain.MediaAsset, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.MediaAsset, 0)
	for _, key := range r.order {
		a, ok := r.assets[key]
		if !ok || a.OrganizationID != organizationID || a.WorkOrderID != workOrderID || a.DeletedAt != nil {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

func (r *InMemoryMediaAssetRepository) SoftDelete(_ context.Context, organizationID, workOrderID, assetID string, deletedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := organizationID + "|" + assetID
	a, ok := r.assets[key]
	if !ok || a.WorkOrderID != workOrderID || a.DeletedAt != nil {
		return domain.ErrMediaAssetNotFound
	}
	ts := deletedAt.UTC()
	a.DeletedAt = &ts
	r.assets[key] = a
	return nil
}
