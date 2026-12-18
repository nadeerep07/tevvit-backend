//go:build integration

package tests

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
)

const testCloudinarySecret = "integration-test-cloudinary-secret"

// fakeCloudinaryUpload returns the version and signature Cloudinary would put in its upload response.
func fakeCloudinaryUpload(publicID string) (int64, string) {
	version := time.Now().Unix()
	sum := sha1.Sum([]byte("public_id=" + publicID + "&version=" + strconv.FormatInt(version, 10) + testCloudinarySecret))
	return version, hex.EncodeToString(sum[:])
}

// TestPGMediaSignedUploadVerification runs the real Cloudinary adapter (no network calls are made
// by presign/confirm) and checks that confirm accepts only uploads whose response signature
// matches, that repair photos are authenticated, and that the logo upload yields a public URL.
func TestPGMediaSignedUploadVerification(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("mu-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("mu-owner-%s@shop.test", run)
	const adminPass = "AdminPass!2026MU01"
	const tempPass = "TempPass!2026MU01"
	const permPass = "PermPass!2026MU01"

	env, _ := setupPhaseCTestEnv(t, "none", "cloudinary", media.CloudinaryConfig{
		CloudName:    "tevvit-it",
		APIKey:       "111122223333444",
		APISecret:    testCloudinarySecret,
		UploadPreset: "tevvit_repair_images",
	})
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)

	code, adminLogin := env.login(adminEmail, adminPass, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("admin login = %d", code)
	}
	orgID := env.onboardOrg(adminLogin.AccessToken, "mu-org-"+run, "Upload Repair Shop", ownerEmail, tempPass, 0)
	code, owner := env.login(ownerEmail, tempPass, "shop", orgID)
	if code != http.StatusOK {
		t.Fatalf("owner login = %d", code)
	}
	cpJSON, _ := json.Marshal(map[string]string{"current_password": tempPass, "new_password": permPass})
	if c, _ := env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", owner.AccessToken, string(cpJSON)); c != http.StatusOK {
		t.Fatalf("change-password = %d", c)
	}

	// Work order to attach photos to.
	code, custRaw := env.doHTTP(http.MethodPost, "/api/v1/customers", owner.AccessToken,
		fmt.Sprintf(`{"full_name":"Upload Customer","phone":%q}`, fmt.Sprintf("+97150%07d", time.Now().UnixNano()%10000000)))
	if code != http.StatusCreated {
		t.Fatalf("create customer = %d (%s)", code, custRaw)
	}
	var cust struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(custRaw, &cust)
	_, catRaw := env.doHTTP(http.MethodGet, "/api/v1/organization/service-categories", owner.AccessToken, "")
	var cats struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(catRaw, &cats)
	if len(cats.Items) == 0 {
		t.Fatalf("no service categories: %s", catRaw)
	}
	woJSON, _ := json.Marshal(map[string]any{"customer_id": cust.ID, "category_id": cats.Items[0].ID, "item_name": "iPhone 15", "reported_issue": "Cracked screen"})
	code, woRaw := env.doHTTP(http.MethodPost, "/api/v1/work-orders", owner.AccessToken, string(woJSON))
	if code != http.StatusCreated {
		t.Fatalf("create work order = %d (%s)", code, woRaw)
	}
	var wo struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(woRaw, &wo)

	// Presign a repair photo: authenticated delivery with the signed preset.
	code, grantRaw := env.doHTTP(http.MethodPost, "/api/v1/work-orders/"+wo.ID+"/attachments/presign", owner.AccessToken,
		`{"purpose":"WORK_ORDER_INTAKE","mime_type":"image/jpeg","bytes_size":204800,"file_name":"intake.jpg"}`)
	if code != http.StatusCreated {
		t.Fatalf("presign = %d (%s)", code, grantRaw)
	}
	var grant struct {
		Provider   string            `json:"provider"`
		UploadURL  string            `json:"upload_url"`
		PublicID   string            `json:"public_id"`
		APIKey     string            `json:"api_key"`
		Parameters map[string]string `json:"parameters"`
	}
	_ = json.Unmarshal(grantRaw, &grant)
	if grant.Provider != "cloudinary" || grant.UploadURL != "https://api.cloudinary.com/v1_1/tevvit-it/image/upload" {
		t.Fatalf("unexpected grant target: %s", grantRaw)
	}
	if grant.Parameters["type"] != "authenticated" || grant.Parameters["upload_preset"] != "tevvit_repair_images" {
		t.Fatalf("repair photo grant must be type=authenticated with preset, got %v", grant.Parameters)
	}
	if strings.Contains(string(grantRaw), testCloudinarySecret) {
		t.Fatalf("grant leaked the API secret")
	}

	confirm := func(publicID string, version int64, signature string) (int, []byte) {
		body, _ := json.Marshal(map[string]any{
			"purpose": "WORK_ORDER_INTAKE", "provider": "CLOUDINARY", "provider_asset_id": "cld-asset-" + run,
			"public_id": publicID, "resource_type": "IMAGE", "mime_type": "image/jpeg", "bytes_size": 204800,
			"version": version, "signature": signature,
		})
		return env.doHTTP(http.MethodPost, "/api/v1/work-orders/"+wo.ID+"/attachments/confirm", owner.AccessToken, string(body))
	}

	version, signature := fakeCloudinaryUpload(grant.PublicID)
	if code, raw := confirm(grant.PublicID, version, "0000"+signature[4:]); code != http.StatusBadRequest {
		t.Fatalf("forged signature: confirm = %d (%s), want 400", code, raw)
	}
	if code, raw := confirm(grant.PublicID, 0, ""); code != http.StatusBadRequest {
		t.Fatalf("missing signature: confirm = %d (%s), want 400", code, raw)
	}
	otherOrgID := strings.Replace(grant.PublicID, "/work_order_intake/", "/organization_logo/", 1)
	v2, s2 := fakeCloudinaryUpload(otherOrgID)
	if code, raw := confirm(otherOrgID, v2, s2); code != http.StatusBadRequest {
		t.Fatalf("public_id outside the purpose folder: confirm = %d (%s), want 400", code, raw)
	}
	code, attRaw := confirm(grant.PublicID, version, signature)
	if code != http.StatusCreated {
		t.Fatalf("valid confirm = %d (%s)", code, attRaw)
	}
	var att struct {
		DeliveryURL  string `json:"delivery_url"`
		ThumbnailURL string `json:"thumbnail_url"`
	}
	_ = json.Unmarshal(attRaw, &att)
	prefix := "https://res.cloudinary.com/tevvit-it/image/authenticated/s--"
	if !strings.HasPrefix(att.DeliveryURL, prefix) || !strings.HasPrefix(att.ThumbnailURL, prefix) {
		t.Fatalf("repair photo URLs must be signed authenticated URLs, got %q / %q", att.DeliveryURL, att.ThumbnailURL)
	}

	// Logo: presign, size limit, confirm, then save through the branding form.
	if code, raw := env.doHTTP(http.MethodPost, "/api/v1/organization/logo/presign", owner.AccessToken,
		`{"mime_type":"image/png","bytes_size":3145728}`); code != http.StatusBadRequest {
		t.Fatalf("3 MB logo presign = %d (%s), want 400", code, raw)
	}
	if code, raw := env.doHTTP(http.MethodPost, "/api/v1/organization/logo/presign", owner.AccessToken,
		`{"mime_type":"image/svg+xml","bytes_size":2048}`); code != http.StatusBadRequest {
		t.Fatalf("SVG logo presign = %d (%s), want 400", code, raw)
	}
	code, logoGrantRaw := env.doHTTP(http.MethodPost, "/api/v1/organization/logo/presign", owner.AccessToken,
		`{"mime_type":"image/png","bytes_size":40960}`)
	if code != http.StatusCreated {
		t.Fatalf("logo presign = %d (%s)", code, logoGrantRaw)
	}
	var logoGrant struct {
		PublicID   string            `json:"public_id"`
		Parameters map[string]string `json:"parameters"`
	}
	_ = json.Unmarshal(logoGrantRaw, &logoGrant)
	if logoGrant.Parameters["type"] != "upload" || logoGrant.Parameters["upload_preset"] != "" {
		t.Fatalf("logo grant must be public without the repair preset, got %v", logoGrant.Parameters)
	}

	lv, ls := fakeCloudinaryUpload(grant.PublicID) // a repair photo is not a logo
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/organization/logo/confirm", owner.AccessToken,
		fmt.Sprintf(`{"public_id":%q,"version":%d,"signature":%q}`, grant.PublicID, lv, ls))
	if code != http.StatusBadRequest {
		t.Fatalf("confirming a repair photo as logo = %d, want 400", code)
	}
	lv, ls = fakeCloudinaryUpload(logoGrant.PublicID)
	code, _ = env.doHTTP(http.MethodPost, "/api/v1/organization/logo/confirm", owner.AccessToken,
		fmt.Sprintf(`{"public_id":%q,"version":%d,"signature":"bad"}`, logoGrant.PublicID, lv))
	if code != http.StatusBadRequest {
		t.Fatalf("forged logo confirm = %d, want 400", code)
	}
	code, logoRaw := env.doHTTP(http.MethodPost, "/api/v1/organization/logo/confirm", owner.AccessToken,
		fmt.Sprintf(`{"public_id":%q,"version":%d,"signature":%q}`, logoGrant.PublicID, lv, ls))
	if code != http.StatusOK {
		t.Fatalf("logo confirm = %d (%s)", code, logoRaw)
	}
	var logo struct {
		LogoURL string `json:"logo_url"`
	}
	_ = json.Unmarshal(logoRaw, &logo)
	wantLogo := "https://res.cloudinary.com/tevvit-it/image/upload/c_limit,w_512,h_512,f_auto,q_auto/" + logoGrant.PublicID
	if logo.LogoURL != wantLogo {
		t.Fatalf("logo_url = %q, want %q", logo.LogoURL, wantLogo)
	}
	patch, _ := json.Marshal(map[string]string{"logo_url": logo.LogoURL})
	if code, raw := env.doHTTP(http.MethodPatch, "/api/v1/organization", owner.AccessToken, string(patch)); code != http.StatusOK {
		t.Fatalf("save logo_url = %d (%s)", code, raw)
	}
	if code, raw := env.doHTTP(http.MethodGet, "/api/v1/organization", owner.AccessToken, ""); code != http.StatusOK || !strings.Contains(string(raw), logoGrant.PublicID) {
		t.Fatalf("organization should show the uploaded logo: %d (%s)", code, raw)
	}
}
