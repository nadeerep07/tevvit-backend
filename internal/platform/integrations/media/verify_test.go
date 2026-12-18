package media

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"testing"
)

// cloudinaryResponseSignature reproduces, independently of SignCloudinaryParams, the signature
// Cloudinary puts in an upload response: sha1("public_id=<id>&version=<v>" + api_secret).
func cloudinaryResponseSignature(publicID, version, secret string) string {
	sum := sha1.Sum([]byte("public_id=" + publicID + "&version=" + version + secret))
	return hex.EncodeToString(sum[:])
}

func TestCloudinaryVerifyUploadResponse(t *testing.T) {
	cfg := testCloudinaryConfig()
	storage := NewCloudinaryStorage(cfg, nil)
	ctx := context.Background()
	publicID := "tevvit/abc123/work_order_intake/asset-1"
	good := cloudinaryResponseSignature(publicID, "1734512345", cfg.APISecret)

	if err := storage.VerifyUploadResponse(ctx, publicID, 1734512345, good); err != nil {
		t.Fatalf("valid response signature rejected: %v", err)
	}
	cases := map[string]struct {
		publicID  string
		version   int64
		signature string
	}{
		"other public_id": {"tevvit/abc123/work_order_intake/asset-2", 1734512345, good},
		"other version":   {publicID, 1734512346, good},
		"forged":          {publicID, 1734512345, cloudinaryResponseSignature(publicID, "1734512345", "wrong-secret")},
		"missing":         {publicID, 0, ""},
	}
	for name, c := range cases {
		if err := storage.VerifyUploadResponse(ctx, c.publicID, c.version, c.signature); !errors.Is(err, ErrUploadNotVerified) {
			t.Errorf("%s: expected ErrUploadNotVerified, got %v", name, err)
		}
	}
	if err := NewCloudinaryStorage(CloudinaryConfig{}, nil).VerifyUploadResponse(ctx, publicID, 1, good); !errors.Is(err, ErrStorageUnavailable) {
		t.Errorf("unconfigured storage: expected ErrStorageUnavailable, got %v", err)
	}
}

func TestCloudinaryUploadPresetSignedForPrivateUploadsOnly(t *testing.T) {
	cfg := testCloudinaryConfig()
	cfg.UploadPreset = "tevvit_repair_images"
	storage := NewCloudinaryStorage(cfg, nil)
	ctx := context.Background()
	org := "11111111-1111-4111-8111-111111111111"

	grant, err := storage.GenerateSignedUpload(ctx, SignedUploadRequest{
		OrganizationID: org, Purpose: PurposeWorkOrderIntake, MIMEType: "image/jpeg", SizeBytes: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if grant.Parameters["upload_preset"] != "tevvit_repair_images" || grant.Parameters["type"] != "authenticated" {
		t.Fatalf("work-order grant parameters = %v, want preset and type=authenticated", grant.Parameters)
	}
	if want := SignCloudinaryParams(grant.Parameters, cfg.APISecret, "sha1"); grant.Signature != want {
		t.Fatalf("signature does not cover the returned parameters")
	}
	if _, ok := grant.Parameters["folder"]; ok {
		t.Fatalf("folder must not be a signed upload parameter")
	}

	logo, err := storage.GenerateSignedUpload(ctx, SignedUploadRequest{
		OrganizationID: org, Purpose: PurposeOrganizationLogo, MIMEType: "image/png", SizeBytes: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := logo.Parameters["upload_preset"]; ok || logo.Parameters["type"] != "upload" {
		t.Fatalf("logo grant parameters = %v, want no preset and type=upload", logo.Parameters)
	}
}
