package media

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func testCloudinaryConfig() CloudinaryConfig {
	return CloudinaryConfig{
		CloudName:          "tevvit-test-cloud",
		APIKey:             "123456789012345",
		APISecret:          "super-secret-do-not-expose-xyz",
		Policy:             DefaultUploadPolicy(),
		SignatureAlgorithm: "sha1",
	}
}

func TestUploadPolicyValidation(t *testing.T) {
	policy := DefaultUploadPolicy()

	validMIMEs := []string{"image/jpeg", "image/png", "image/webp", "IMAGE/JPEG", " image/png "}
	for _, m := range validMIMEs {
		if err := policy.Validate(m, 1024); err != nil {
			t.Fatalf("expected MIME %q to be allowed, got err: %v", m, err)
		}
	}

	invalidMIMEs := []string{"", "application/pdf", "image/svg+xml", "text/html", "application/octet-stream"}
	for _, m := range invalidMIMEs {
		if err := policy.Validate(m, 1024); !errors.Is(err, ErrUnsupportedMIMEType) {
			t.Fatalf("expected ErrUnsupportedMIMEType for %q, got: %v", m, err)
		}
	}

	if err := policy.Validate("image/jpeg", 0); !errors.Is(err, ErrInvalidAssetRequest) {
		t.Fatalf("expected ErrInvalidAssetRequest for 0 bytes, got: %v", err)
	}
	if err := policy.Validate("image/jpeg", -5); !errors.Is(err, ErrInvalidAssetRequest) {
		t.Fatalf("expected ErrInvalidAssetRequest for negative bytes, got: %v", err)
	}
	if err := policy.Validate("image/jpeg", DefaultMaxUploadBytes); err != nil {
		t.Fatalf("expected exact 10MB limit to succeed, got: %v", err)
	}
	if err := policy.Validate("image/jpeg", DefaultMaxUploadBytes+1); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge for 10MB+1, got: %v", err)
	}
}

func TestNonPIIPathGeneration(t *testing.T) {
	rawOrgID := "org-acme-repair-+971501234567"
	publicID, err := BuildAssetPublicID(rawOrgID, PurposeWorkOrderIntake, "asset_01")
	if err != nil {
		t.Fatalf("BuildAssetPublicID failed: %v", err)
	}

	if strings.Contains(publicID, "acme") || strings.Contains(publicID, "971501234567") || strings.Contains(publicID, rawOrgID) {
		t.Fatalf("public_id leaked raw org/PII info: %q", publicID)
	}
	parts := strings.Split(publicID, "/")
	if len(parts) != 4 || parts[0] != "tevvit" || parts[2] != "work_order_intake" || parts[3] != "asset_01" {
		t.Fatalf("unexpected public_id structure: %q", publicID)
	}
	if len(parts[1]) != 24 {
		t.Fatalf("expected 24-char hex org hash, got %q (len=%d)", parts[1], len(parts[1]))
	}

	// Reject path traversal or invalid characters in asset ID.
	for _, badID := range []string{"../etc/passwd", "a/b", "asset with space", `a\b`} {
		if _, err := BuildAssetPublicID(rawOrgID, PurposeWorkOrderDamage, badID); !errors.Is(err, ErrInvalidAssetRequest) {
			t.Fatalf("expected ErrInvalidAssetRequest for unsafe assetID %q, got: %v", badID, err)
		}
	}

	// Auto-generate asset ID when omitted.
	autoID, err := BuildAssetPublicID(rawOrgID, PurposeWorkOrderProgress, "")
	if err != nil {
		t.Fatalf("expected auto asset ID generation, got err: %v", err)
	}
	if len(strings.Split(autoID, "/")) != 4 {
		t.Fatalf("unexpected auto public_id: %q", autoID)
	}
}

func TestCloudinarySignatureDeterminismAndSecretNonExposure(t *testing.T) {
	fixedTime := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	cfg := testCloudinaryConfig()

	// Config.String() must NEVER expose APISecret.
	if strings.Contains(cfg.String(), cfg.APISecret) {
		t.Fatalf("CloudinaryConfig.String() leaked APISecret: %s", cfg.String())
	}

	storage := NewCloudinaryStorage(cfg, nil)
	storage.Now = func() time.Time { return fixedTime }

	req := SignedUploadRequest{
		OrganizationID: "org-123",
		Purpose:        PurposeWorkOrderIntake,
		AssetID:        "wo_img_001",
		MIMEType:       "image/jpeg",
		SizeBytes:      204800,
	}

	grant1, err := storage.GenerateSignedUpload(context.Background(), req)
	if err != nil {
		t.Fatalf("GenerateSignedUpload failed: %v", err)
	}
	grant2, err := storage.GenerateSignedUpload(context.Background(), req)
	if err != nil {
		t.Fatalf("second GenerateSignedUpload failed: %v", err)
	}

	if grant1.Signature == "" || grant1.Signature != grant2.Signature {
		t.Fatalf("expected deterministic non-empty signature, got %q vs %q", grant1.Signature, grant2.Signature)
	}
	if grant1.DeliveryType != "authenticated" || grant1.IsPublic {
		t.Fatalf("work order intake must be authenticated/private, got type=%q isPublic=%v", grant1.DeliveryType, grant1.IsPublic)
	}
	if grant1.UploadURL != "https://api.cloudinary.com/v1_1/tevvit-test-cloud/image/upload" {
		t.Fatalf("unexpected upload URL: %q", grant1.UploadURL)
	}

	// Changing a signed param must change signature.
	reqDifferent := req
	reqDifferent.AssetID = "wo_img_002"
	grant3, err := storage.GenerateSignedUpload(context.Background(), reqDifferent)
	if err != nil {
		t.Fatalf("third GenerateSignedUpload failed: %v", err)
	}
	if grant3.Signature == grant1.Signature {
		t.Fatal("expected different signature when public_id changes")
	}

	// JSON serialization of SignedUploadGrant must NEVER contain APISecret.
	encoded, err := json.Marshal(grant1)
	if err != nil {
		t.Fatalf("marshal grant: %v", err)
	}
	if strings.Contains(string(encoded), cfg.APISecret) {
		t.Fatalf("SignedUploadGrant JSON leaked APISecret: %s", string(encoded))
	}

	// Verify SHA-256 signature algorithm option is deterministic and 64 hex chars.
	cfgSHA256 := cfg
	cfgSHA256.SignatureAlgorithm = "sha256"
	sig256 := SignCloudinaryParams(map[string]string{"public_id": "a", "timestamp": "123"}, cfg.APISecret, "sha256")
	if len(sig256) != 64 {
		t.Fatalf("expected 64-char sha256 signature, got len=%d (%q)", len(sig256), sig256)
	}
}

func TestAuthenticatedVsPublicDeliveryURLSeparation(t *testing.T) {
	storage := NewCloudinaryStorage(testCloudinaryConfig(), nil)
	ctx := context.Background()

	privatePurposes := []AssetPurpose{
		PurposeWorkOrderIntake,
		PurposeWorkOrderDamage,
		PurposeWorkOrderInspection,
		PurposeWorkOrderProgress,
		PurposeWorkOrderCompletion,
	}
	for _, purpose := range privatePurposes {
		// Even if caller mistakenly passes IsPublic=true, work-order assets MUST stay authenticated.
		asset := AssetMetadata{
			Provider: ProviderCloudinary,
			PublicID: "tevvit/abc123/" + purpose.PathSegment() + "/img1",
			Purpose:  purpose,
			MIMEType: "image/jpeg",
			IsPublic: true,
		}
		deliveryURL, err := storage.BuildDeliveryURL(ctx, asset, DeliveryURLOptions{})
		if err != nil {
			t.Fatalf("BuildDeliveryURL(%s) failed: %v", purpose, err)
		}
		if !strings.Contains(deliveryURL, "/image/authenticated/s--") {
			t.Fatalf("expected authenticated signed URL for %s, got %q", purpose, deliveryURL)
		}
		if strings.Contains(deliveryURL, "/image/upload/") {
			t.Fatalf("private purpose %s must never use public /image/upload/ URL: %q", purpose, deliveryURL)
		}

		thumbURL, err := storage.BuildThumbnailURL(ctx, asset, DeliveryURLOptions{})
		if err != nil {
			t.Fatalf("BuildThumbnailURL(%s) failed: %v", purpose, err)
		}
		if !strings.Contains(thumbURL, "/image/authenticated/s--") || !strings.Contains(thumbURL, DefaultThumbnailTransform) {
			t.Fatalf("expected authenticated thumbnail URL for %s, got %q", purpose, thumbURL)
		}
	}

	publicPurposes := []AssetPurpose{
		PurposeOrganizationLogo,
		PurposeServiceCategoryImage,
	}
	for _, purpose := range publicPurposes {
		asset := AssetMetadata{
			Provider: ProviderCloudinary,
			PublicID: "tevvit/abc123/" + purpose.PathSegment() + "/logo1",
			Purpose:  purpose,
			MIMEType: "image/png",
			IsPublic: true,
		}
		deliveryURL, err := storage.BuildDeliveryURL(ctx, asset, DeliveryURLOptions{})
		if err != nil {
			t.Fatalf("BuildDeliveryURL(%s) failed: %v", purpose, err)
		}
		expected := "https://res.cloudinary.com/tevvit-test-cloud/image/upload/f_auto,q_auto/" + asset.PublicID
		if deliveryURL != expected {
			t.Fatalf("expected public URL %q, got %q", expected, deliveryURL)
		}

		thumbURL, err := storage.BuildThumbnailURL(ctx, asset, DeliveryURLOptions{})
		if err != nil {
			t.Fatalf("BuildThumbnailURL(%s) failed: %v", purpose, err)
		}
		if !strings.Contains(thumbURL, "/image/upload/"+DefaultThumbnailTransform+"/") {
			t.Fatalf("expected public thumbnail URL for %s, got %q", purpose, thumbURL)
		}
	}
}

func TestCloudinaryUnavailableFallback(t *testing.T) {
	storage := NewCloudinaryStorage(CloudinaryConfig{}, nil)
	ctx := context.Background()

	if _, err := storage.GenerateSignedUpload(ctx, SignedUploadRequest{
		OrganizationID: "org-1",
		Purpose:        PurposeWorkOrderIntake,
		MIMEType:       "image/jpeg",
		SizeBytes:      1024,
	}); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("expected ErrStorageUnavailable from GenerateSignedUpload, got: %v", err)
	}

	asset := AssetMetadata{PublicID: "tevvit/abc/work_order_intake/1", Purpose: PurposeWorkOrderIntake}
	if _, err := storage.BuildDeliveryURL(ctx, asset, DeliveryURLOptions{}); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("expected ErrStorageUnavailable from BuildDeliveryURL, got: %v", err)
	}
	if _, err := storage.BuildThumbnailURL(ctx, asset, DeliveryURLOptions{}); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("expected ErrStorageUnavailable from BuildThumbnailURL, got: %v", err)
	}
	if err := storage.DeleteAsset(ctx, asset); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("expected ErrStorageUnavailable from DeleteAsset, got: %v", err)
	}
}

func TestCloudinaryDeleteAsset(t *testing.T) {
	var receivedType, receivedPublicID, receivedSig, receivedAPIKey, receivedPath string
	callCount := 0

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			callCount++
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			receivedPath = r.URL.Path
			rawBody, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("ReadAll body failed: %v", err)
			}
			vals, err := url.ParseQuery(string(rawBody))
			if err != nil {
				t.Errorf("ParseQuery failed: %v", err)
			}
			receivedType = vals.Get("type")
			receivedPublicID = vals.Get("public_id")
			receivedSig = vals.Get("signature")
			receivedAPIKey = vals.Get("api_key")

			respJSON := `{"result":"ok"}`
			if callCount == 2 {
				respJSON = `{"result":"not found"}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(respJSON)),
			}, nil
		}),
	}

	cfg := testCloudinaryConfig()
	storage := NewCloudinaryStorage(cfg, client)
	storage.Now = func() time.Time { return time.Unix(1700000000, 0).UTC() }

	asset := AssetMetadata{
		Provider: ProviderCloudinary,
		PublicID: "tevvit/abc/work_order_damage/img9",
		Purpose:  PurposeWorkOrderDamage,
		IsPublic: false,
	}
	if err := storage.DeleteAsset(context.Background(), asset); err != nil {
		t.Fatalf("DeleteAsset(ok) failed: %v", err)
	}
	if receivedPath != "/v1_1/tevvit-test-cloud/image/destroy" {
		t.Fatalf("unexpected destroy path: %q", receivedPath)
	}
	if receivedType != "authenticated" {
		t.Fatalf("expected type=authenticated, got %q", receivedType)
	}
	if receivedPublicID != asset.PublicID {
		t.Fatalf("expected public_id=%q, got %q", asset.PublicID, receivedPublicID)
	}
	if receivedAPIKey != cfg.APIKey || receivedSig == "" {
		t.Fatalf("expected api_key and signature to be sent")
	}

	// Second delete returning "not found" must also succeed idempotently.
	if err := storage.DeleteAsset(context.Background(), asset); err != nil {
		t.Fatalf("DeleteAsset(not found) should be idempotent, got: %v", err)
	}
}

func TestMockMediaStorage(t *testing.T) {
	mock := NewMockMediaStorage()
	ctx := context.Background()

	grant, err := mock.GenerateSignedUpload(ctx, SignedUploadRequest{
		OrganizationID: "org-1",
		Purpose:        PurposeOrganizationLogo,
		AssetID:        "logo_1",
		MIMEType:       "image/webp",
		SizeBytes:      4096,
	})
	if err != nil {
		t.Fatalf("MockMediaStorage.GenerateSignedUpload failed: %v", err)
	}
	if !grant.IsPublic || grant.DeliveryType != "upload" {
		t.Fatalf("expected public upload grant for logo, got %+v", grant)
	}

	asset := AssetMetadata{
		Provider: ProviderMock,
		PublicID: grant.PublicID,
		Purpose:  PurposeOrganizationLogo,
		IsPublic: true,
	}
	u, err := mock.BuildThumbnailURL(ctx, asset, DeliveryURLOptions{})
	if err != nil {
		t.Fatalf("MockMediaStorage.BuildThumbnailURL failed: %v", err)
	}
	if !strings.Contains(u, DefaultThumbnailTransform) {
		t.Fatalf("expected thumbnail transform in %q", u)
	}

	if err := mock.DeleteAsset(ctx, asset); err != nil {
		t.Fatalf("MockMediaStorage.DeleteAsset failed: %v", err)
	}
	if len(mock.Deleted) != 1 || mock.Deleted[0] != grant.PublicID {
		t.Fatalf("expected deleted record, got %v", mock.Deleted)
	}

	mock.Unavailable = true
	if _, err := mock.GenerateSignedUpload(ctx, SignedUploadRequest{
		OrganizationID: "org-1",
		Purpose:        PurposeWorkOrderIntake,
		MIMEType:       "image/jpeg",
		SizeBytes:      1024,
	}); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("expected ErrStorageUnavailable when mock unavailable, got: %v", err)
	}
}
