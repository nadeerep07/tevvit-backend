package transport

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
)

type presignAttachmentRequest struct {
	Purpose   string `json:"purpose"`
	MIMEType  string `json:"mime_type"`
	BytesSize int64  `json:"bytes_size"`
	SizeBytes int64  `json:"size_bytes"` // alias for OpenAPI backward compatibility
	FileName  string `json:"file_name"`
	Filename  string `json:"filename"` // alias for OpenAPI backward compatibility
}

type confirmAttachmentRequest struct {
	Purpose         string `json:"purpose"`
	Provider        string `json:"provider"`
	ProviderAssetID string `json:"provider_asset_id"`
	PublicID        string `json:"public_id"`
	ResourceType    string `json:"resource_type"`
	MIMEType        string `json:"mime_type"`
	BytesSize       int64  `json:"bytes_size"`
	SizeBytes       int64  `json:"size_bytes"`
	Version         int64  `json:"version"`
	Signature       string `json:"signature"`
}

type attachmentDTO struct {
	ID              string  `json:"id"`
	WorkOrderID     string  `json:"work_order_id"`
	Purpose         string  `json:"purpose"`
	Provider        string  `json:"provider"`
	ProviderAssetID string  `json:"provider_asset_id"`
	PublicID        string  `json:"public_id"`
	ResourceType    string  `json:"resource_type"`
	MIMEType        string  `json:"mime_type"`
	BytesSize       int64   `json:"bytes_size"`
	IsPublic        bool    `json:"is_public"`
	ThumbnailURL    *string `json:"thumbnail_url"`
	DeliveryURL     *string `json:"delivery_url"`
	UploadedBy      string  `json:"uploaded_by"`
	CreatedAt       string  `json:"created_at"`
}

func toAttachmentDTO(v application.AttachmentView) attachmentDTO {
	return attachmentDTO{
		ID:              v.ID,
		WorkOrderID:     v.WorkOrderID,
		Purpose:         v.Purpose,
		Provider:        v.Provider,
		ProviderAssetID: v.ProviderAssetID,
		PublicID:        v.PublicID,
		ResourceType:    v.ResourceType,
		MIMEType:        v.MIMEType,
		BytesSize:       v.BytesSize,
		IsPublic:        v.IsPublic,
		ThumbnailURL:    nullableString(v.ThumbnailURL),
		DeliveryURL:     nullableString(v.DeliveryURL),
		UploadedBy:      v.UploadedBy,
		CreatedAt:       v.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// PresignAttachment handles POST /api/v1/work-orders/{id}/attachments/presign.
func (h Handler) PresignAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	woID := strings.TrimSpace(r.PathValue("id"))

	var req presignAttachmentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	bytesSize := req.BytesSize
	if bytesSize == 0 {
		bytesSize = req.SizeBytes
	}
	fileName := strings.TrimSpace(req.FileName)
	if fileName == "" {
		fileName = strings.TrimSpace(req.Filename)
	}

	grant, err := h.Service.PresignWorkOrderAttachment(r.Context(), id.ActiveOrganizationID, woID, application.PresignAttachmentInput{
		Purpose:   req.Purpose,
		MIMEType:  req.MIMEType,
		BytesSize: bytesSize,
		FileName:  fileName,
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, grant)
}

// ConfirmAttachment handles POST /api/v1/work-orders/{id}/attachments/confirm.
func (h Handler) ConfirmAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	woID := strings.TrimSpace(r.PathValue("id"))

	var req confirmAttachmentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	bytesSize := req.BytesSize
	if bytesSize == 0 {
		bytesSize = req.SizeBytes
	}

	view, err := h.Service.ConfirmWorkOrderAttachment(r.Context(), id.ActiveOrganizationID, woID, application.ConfirmAttachmentInput{
		Purpose:         req.Purpose,
		Provider:        req.Provider,
		ProviderAssetID: req.ProviderAssetID,
		PublicID:        req.PublicID,
		ResourceType:    req.ResourceType,
		MIMEType:        req.MIMEType,
		BytesSize:       bytesSize,
		UploadedBy:      id.UserID,
		Version:         req.Version,
		Signature:       req.Signature,
	})
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toAttachmentDTO(view))
}

// ListAttachments handles GET /api/v1/work-orders/{id}/attachments.
func (h Handler) ListAttachments(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	woID := strings.TrimSpace(r.PathValue("id"))

	views, err := h.Service.ListWorkOrderAttachments(r.Context(), id.ActiveOrganizationID, woID)
	if err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	items := make([]attachmentDTO, 0, len(views))
	for _, v := range views {
		items = append(items, toAttachmentDTO(v))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
	})
}

// DeleteAttachment handles DELETE /api/v1/work-orders/{id}/attachments/{asset_id}.
func (h Handler) DeleteAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := requireShopIdentity(w, r)
	if !ok {
		return
	}
	woID := strings.TrimSpace(r.PathValue("id"))
	assetID := strings.TrimSpace(r.PathValue("asset_id"))

	if err := h.Service.DeleteWorkOrderAttachment(r.Context(), id.ActiveOrganizationID, woID, assetID, id.UserID, string(id.Role)); err != nil {
		writeWorkOrderError(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
