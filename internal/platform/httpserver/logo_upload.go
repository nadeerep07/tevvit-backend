package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
)

// maxLogoBytes keeps shop logos small; they are shown in the navigation sidebar.
const maxLogoBytes int64 = 2 * 1024 * 1024

// logoDeliveryTransform bounds the delivered logo size and lets Cloudinary pick the best format.
const logoDeliveryTransform = "c_limit,w_512,h_512,f_auto,q_auto"

// logoUploadHandler issues signed direct-upload grants for the organization logo and turns a
// verified upload into the public logo URL. It does not save the URL: the branding form does
// that through PATCH /api/v1/organization, keeping its optimistic version check.
type logoUploadHandler struct {
	storage media.MediaStorage
}

type logoPresignRequest struct {
	MIMEType  string `json:"mime_type"`
	BytesSize int64  `json:"bytes_size"`
}

type logoConfirmRequest struct {
	PublicID  string `json:"public_id"`
	Version   int64  `json:"version"`
	Signature string `json:"signature"`
}

// Presign handles POST /api/v1/organization/logo/presign.
func (h logoUploadHandler) Presign(w http.ResponseWriter, r *http.Request) {
	orgID, ok := activeOrganizationID(w, r)
	if !ok {
		return
	}
	var req logoPresignRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil {
		writeLogoError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	policy := media.UploadPolicy{AllowedMIMETypes: media.DefaultUploadPolicy().AllowedMIMETypes, MaxBytes: maxLogoBytes}
	if err := policy.Validate(req.MIMEType, req.BytesSize); err != nil {
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Logo must be a JPEG, PNG or WebP image up to 2 MB.")
		return
	}
	grant, err := h.storage.GenerateSignedUpload(r.Context(), media.SignedUploadRequest{
		OrganizationID: orgID,
		Purpose:        media.PurposeOrganizationLogo,
		MIMEType:       req.MIMEType,
		SizeBytes:      req.BytesSize,
		ExpiresIn:      media.DefaultUploadGrantTTL,
	})
	if err != nil {
		writeLogoMediaError(w, r, err)
		return
	}
	writeLogoJSON(w, http.StatusCreated, grant)
}

// Confirm handles POST /api/v1/organization/logo/confirm.
func (h logoUploadHandler) Confirm(w http.ResponseWriter, r *http.Request) {
	orgID, ok := activeOrganizationID(w, r)
	if !ok {
		return
	}
	var req logoConfirmRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil {
		writeLogoError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	folder, err := media.BuildAssetFolder(orgID, media.PurposeOrganizationLogo)
	if err != nil {
		writeLogoMediaError(w, r, err)
		return
	}
	publicID := strings.TrimSpace(req.PublicID)
	if !strings.HasPrefix(publicID, folder+"/") || len(publicID) <= len(folder)+1 || strings.Contains(publicID, "..") {
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "public_id does not belong to this organization's logo folder.")
		return
	}
	if err := h.storage.VerifyUploadResponse(r.Context(), publicID, req.Version, req.Signature); err != nil {
		writeLogoMediaError(w, r, err)
		return
	}
	logoURL, err := h.storage.BuildDeliveryURL(r.Context(), media.AssetMetadata{
		PublicID: publicID,
		Purpose:  media.PurposeOrganizationLogo,
		IsPublic: true,
	}, media.DeliveryURLOptions{Transformation: logoDeliveryTransform})
	if err != nil {
		writeLogoMediaError(w, r, err)
		return
	}
	writeLogoJSON(w, http.StatusOK, map[string]string{"logo_url": logoURL})
}

func activeOrganizationID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok {
		writeLogoError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return "", false
	}
	orgID := strings.TrimSpace(id.ActiveOrganizationID)
	if orgID == "" {
		writeLogoError(w, r, http.StatusForbidden, "MISSING_ORGANIZATION", "No active organization context.")
		return "", false
	}
	return orgID, true
}

func writeLogoMediaError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, media.ErrStorageUnavailable):
		writeLogoError(w, r, http.StatusServiceUnavailable, "MEDIA_STORAGE_UNAVAILABLE", "Media storage provider is temporarily unavailable.")
	case errors.Is(err, media.ErrUploadNotVerified):
		writeLogoError(w, r, http.StatusBadRequest, "UPLOAD_NOT_VERIFIED", "The upload could not be verified. Please upload the logo again.")
	default:
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid logo upload request.")
	}
}

func writeLogoJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeLogoError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeLogoJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":       code,
			"message":    message,
			"request_id": r.Header.Get("X-Request-ID"),
		},
	})
}
