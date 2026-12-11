//go:build integration

package tests

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// TestPGHTTP01_FullRepairShopWorkflowAndProcessRestart executes the complete repair shop
// workflow through real HTTP requests against the production PostgreSQL runtime wiring
// (postgres.BuildAPIRuntime), simulates a full API process restart (closing server1 & db1
// and constructing a fresh db2 & rt2 with zero shared memory), and verifies that auth sessions,
// work order state, inspections, versioned quotations, payments, handovers, and cross-tenant
// isolation all survive the restart durably in PostgreSQL.
func TestPGHTTP01_FullRepairShopWorkflowAndProcessRestart(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv(testDatabaseURLEnv))
	if dsn == "" {
		t.Fatalf("%s is not set; start local PostgreSQL and export %s before running -tags=integration tests",
			testDatabaseURLEnv, testDatabaseURLEnv)
	}

	ctx := context.Background()

	// Open an admin connection strictly for platform baseline bootstrap and deterministic cleanup.
	adminDB, err := tenant.OpenPostgresPool(ctx, dsn)
	if err != nil {
		t.Fatalf("open admin postgres pool: %v", err)
	}
	t.Cleanup(func() {
		_ = adminDB.Close()
	})
	adminStarter, err := tenant.NewSQLTxStarter(adminDB)
	if err != nil {
		t.Fatalf("create admin tx starter: %v", err)
	}
	ensureRolesAndPlatformBaseline(t, adminDB, adminStarter)

	runSuffix := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("pghttp-admin-%s@tevvit.test", runSuffix)
	ownerAEmail := fmt.Sprintf("owner-a-%s@almajid.test", runSuffix)
	ownerBEmail := fmt.Sprintf("owner-b-%s@deserttech.test", runSuffix)
	orgASlug := fmt.Sprintf("al-majid-pg-%s", runSuffix)
	orgBSlug := fmt.Sprintf("desert-tech-pg-%s", runSuffix)

	var (
		createdOrgIDs     []string
		createdSchemas    []string
		createdUserEmails = []string{adminEmail, ownerAEmail, ownerBEmail}
	)

	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		for _, schema := range createdSchemas {
			if err := tenant.ValidateSchemaName(schema); err == nil {
				_, _ = adminDB.ExecContext(cleanCtx, fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schema))
			}
		}
		for _, orgID := range createdOrgIDs {
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.sessions WHERE active_organization_id = $1`, orgID)
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.organization_memberships WHERE organization_id = $1`, orgID)
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.subscription_agreements WHERE organization_id = $1`, orgID)
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.tenant_provisioning_runs WHERE organization_id = $1`, orgID)
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.organizations WHERE id = $1`, orgID)
		}
		for _, email := range createdUserEmails {
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.sessions WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, email)
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.organization_memberships WHERE user_id IN (SELECT id FROM platform.users WHERE email = $1)`, email)
			_, _ = adminDB.ExecContext(cleanCtx, `DELETE FROM platform.users WHERE email = $1`, email)
		}
	})

	fastArgon := security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	}
	hasher := security.NewArgon2Hasher(fastArgon)
	const testPassword = "TevvitPGPass!2026"
	pwHash, err := hasher.Hash(testPassword)
	if err != nil {
		t.Fatalf("hash test password: %v", err)
	}

	rtCfg := postgres.RuntimeConfig{
		JWTSecret:           "pg-http-acceptance-secret-key-at-least-32-bytes",
		AccessTokenTTL:      15 * time.Minute,
		RefreshTokenTTL:     7 * 24 * time.Hour,
		CookieSecure:        false,
		PlatformAdminEmails: []string{adminEmail},
		Argon2Params:        &fastArgon,
	}

	// =========================================================================
	// PROCESS INSTANCE 1: Open db1, build rt1 via postgres.BuildAPIRuntime, start server1
	// =========================================================================
	db1, err := tenant.OpenPostgresPool(ctx, dsn)
	if err != nil {
		t.Fatalf("open db1: %v", err)
	}
	db1Closed := false
	t.Cleanup(func() {
		if !db1Closed {
			_ = db1.Close()
		}
	})

	rt1, err := postgres.BuildAPIRuntime(db1, rtCfg, discardLogger())
	if err != nil {
		t.Fatalf("BuildAPIRuntime(db1): %v", err)
	}

	adminUserID := testUUIDv7(t)
	if err := rt1.Users.CreateUser(ctx, authdomain.User{
		ID:              adminUserID,
		Email:           adminEmail,
		PasswordHash:    pwHash,
		FullName:        "Tevvit PG Super Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
	}); err != nil {
		t.Fatalf("seed platform admin user: %v", err)
	}

	server1 := httptest.NewServer(rt1.Router)
	server1Closed := false
	t.Cleanup(func() {
		if !server1Closed {
			server1.Close()
		}
	})

	httpClient := &http.Client{Timeout: 15 * time.Second}

	doHTTP := func(baseURL, method, path, bearer, idemKey, body string) (int, []byte) {
		t.Helper()
		var bodyReader io.Reader
		if body != "" {
			bodyReader = bytes.NewBufferString(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, bodyReader)
		if err != nil {
			t.Fatalf("build request %s %s: %v", method, path, err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if idemKey != "" {
			req.Header.Set("Idempotency-Key", idemKey)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("execute request %s %s: %v", method, path, err)
		}
		defer func() {
			_ = resp.Body.Close()
		}()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read response %s %s: %v", method, path, err)
		}
		return resp.StatusCode, raw
	}

	type loginResult struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}

	login := func(baseURL, email, audience string) loginResult {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{
			"email":       email,
			"password":    testPassword,
			"audience":    audience,
			"client_type": "mobile",
		})
		code, raw := doHTTP(baseURL, http.MethodPost, "/api/v1/auth/login", "", "", string(payload))
		if code != http.StatusOK {
			t.Fatalf("login(%s, %s) status = %d, want 200; body=%s", email, audience, code, string(raw))
		}
		var out loginResult
		if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" || out.RefreshToken == "" {
			t.Fatalf("login(%s) invalid response: %s", email, string(raw))
		}
		return out
	}

	// Verify /readyz against live PostgreSQL on server1.
	if code, raw := doHTTP(server1.URL, http.MethodGet, "/readyz", "", "", ""); code != http.StatusOK {
		t.Fatalf("GET /readyz on server1 status = %d, want 200; body=%s", code, string(raw))
	}

	// 1. Platform Admin login.
	platformAuth := login(server1.URL, adminEmail, "platform_admin")

	// 2. Onboard Org A & Org B -> provisions real tenant_<hex> schemas in PostgreSQL!
	onboardOrg := func(name, slug, prefix, ownerEmail, ownerName, idemKey string) (string, string) {
		t.Helper()
		body := fmt.Sprintf(`{
			"business_name": %q,
			"slug": %q,
			"country_code": "AE",
			"currency": "AED",
			"timezone": "Asia/Dubai",
			"locale": "en",
			"reference_prefix": %q,
			"owner_email": %q,
			"owner_full_name": %q,
			"primary_color": "#0F766E",
			"secondary_color": "#14B8A6"
		}`, name, slug, prefix, ownerEmail, ownerName)
		code, raw := doHTTP(server1.URL, http.MethodPost, "/api/v1/platform/organizations", platformAuth.AccessToken, idemKey, body)
		if code != http.StatusCreated {
			t.Fatalf("onboard %s status = %d, want 201; body=%s", slug, code, string(raw))
		}
		var resp struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil || resp.ID == "" {
			t.Fatalf("onboard %s invalid response: %s", slug, string(raw))
		}
		createdOrgIDs = append(createdOrgIDs, resp.ID)

		var schemaName string
		if err := adminDB.QueryRowContext(ctx, `SELECT schema_name FROM platform.organizations WHERE id = $1`, resp.ID).Scan(&schemaName); err != nil {
			t.Fatalf("lookup provisioned schema_name for %s: %v", resp.ID, err)
		}
		createdSchemas = append(createdSchemas, schemaName)
		return resp.ID, schemaName
	}

	orgAID, schemaA := onboardOrg("Al Majid Electronics PG", orgASlug, "AME", ownerAEmail, "Rashid Al Majid", "pg-onboard-a-"+runSuffix)
	orgBID, schemaB := onboardOrg("Desert Tech Repairs PG", orgBSlug, "DTR", ownerBEmail, "Khalid Al Nuaimi", "pg-onboard-b-"+runSuffix)
	if schemaA == schemaB || tenant.ValidateSchemaName(schemaA) != nil || tenant.ValidateSchemaName(schemaB) != nil {
		t.Fatalf("invalid provisioned schemas: schemaA=%q schemaB=%q", schemaA, schemaB)
	}

	// Set Argon2id passwords for the provisioned Org A & Org B owners so they can log in via HTTP.
	if err := rt1.Users.CreateUser(ctx, authdomain.User{
		Email:        ownerAEmail,
		PasswordHash: pwHash,
		FullName:     "Rashid Al Majid",
		IsActive:     true,
	}); err != nil {
		t.Fatalf("set owner A password: %v", err)
	}
	if err := rt1.Users.CreateUser(ctx, authdomain.User{
		Email:        ownerBEmail,
		PasswordHash: pwHash,
		FullName:     "Khalid Al Nuaimi",
		IsActive:     true,
	}); err != nil {
		t.Fatalf("set owner B password: %v", err)
	}

	// 3. Org A Owner login -> capture access_token & refresh_token.
	ownerAAuth := login(server1.URL, ownerAEmail, "shop")

	// 4. Register Customer, create Service Category, create Work Order.
	code, raw := doHTTP(server1.URL, http.MethodPost, "/api/v1/customers", ownerAAuth.AccessToken, "pg-cust-"+runSuffix, `{
		"full_name": "Fatima Al Mansoori",
		"phone": "+971501234567",
		"email": "fatima.private@example.ae",
		"whatsapp_consent": true,
		"preferred_language": "en",
		"notes": "INTERNAL_SECRET_VIP_NOTE"
	}`)
	if code != http.StatusCreated {
		t.Fatalf("create customer status = %d, want 201; body=%s", code, string(raw))
	}
	var custResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &custResp)

	// Verify default seeded categories exist (provisioned automatically by tenant.Provisioner).
	code, raw = doHTTP(server1.URL, http.MethodGet, "/api/v1/organization/service-categories", ownerAAuth.AccessToken, "", "")
	if code != http.StatusOK {
		t.Fatalf("list seeded service categories status = %d, want 200; body=%s", code, string(raw))
	}
	var seededCats struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Code string `json:"code"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &seededCats); err != nil || len(seededCats.Items) == 0 {
		t.Fatalf("expected default seeded service categories, got: %s", string(raw))
	}
	foundSeededAppliances := false
	for _, sc := range seededCats.Items {
		if sc.Code == "APPLIANCES" && sc.Name == "Home Appliances" {
			foundSeededAppliances = true
			break
		}
	}
	if !foundSeededAppliances {
		t.Fatalf("expected seeded Home Appliances (APPLIANCES) category, got: %+v", seededCats.Items)
	}

	// Explicitly verify duplicate creation of a seeded category returns 409 CATEGORY_CODE_EXISTS with non-empty request_id.
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/organization/service-categories", ownerAAuth.AccessToken, "pg-cat-dup-"+runSuffix, `{
		"name": "Home Appliances",
		"code": "APPLIANCES",
		"description": "Duplicate of default seeded category"
	}`)
	if code != http.StatusConflict {
		t.Fatalf("duplicate service category status = %d, want 409; body=%s", code, string(raw))
	}
	var dupErr struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &dupErr); err != nil || dupErr.Error.Code != "CATEGORY_CODE_EXISTS" || dupErr.Error.RequestID == "" {
		t.Fatalf("expected CATEGORY_CODE_EXISTS with non-empty request_id, got: %s", string(raw))
	}

	// Create a genuinely new, uniquely named service category for this test run (201 Created).
	customCatBody := fmt.Sprintf(`{
		"name": "Espresso Machines %s",
		"code": "ESPRESSO_%s",
		"description": "Commercial and home espresso machine repair"
	}`, runSuffix, strings.ToUpper(runSuffix))
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/organization/service-categories", ownerAAuth.AccessToken, "pg-cat-"+runSuffix, customCatBody)
	if code != http.StatusCreated {
		t.Fatalf("create service category status = %d, want 201; body=%s", code, string(raw))
	}
	var catResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &catResp)

	woBody := fmt.Sprintf(`{
		"customer_id": %q,
		"category_id": %q,
		"item_name": "Breville Barista Express",
		"brand": "Breville",
		"model": "BES870XL",
		"serial_number": "SN-998877",
		"reported_issue": "No steam pressure and leaking gasket",
		"notes": "INTERNAL_INTAKE_STAFF_NOTE"
	}`, custResp.ID, catResp.ID)
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders", ownerAAuth.AccessToken, "pg-wo-"+runSuffix, woBody)
	if code != http.StatusCreated {
		t.Fatalf("create work order status = %d, want 201; body=%s", code, string(raw))
	}
	var woResp struct {
		ID          string `json:"id"`
		ReferenceID string `json:"reference_id"`
		Status      string `json:"status"`
		Version     int    `json:"version"`
	}
	_ = json.Unmarshal(raw, &woResp)
	if woResp.ReferenceID != "AME-000001" || woResp.Status != "RECEIVED" {
		t.Fatalf("unexpected created work order: %+v", woResp)
	}

	// 5. Record Inspection.
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/inspections", ownerAAuth.AccessToken, "pg-ins-"+runSuffix, `{
		"repair_feasible": true,
		"physical_condition": "Good exterior, scale buildup around group head",
		"findings": "Solenoid valve stuck and group gasket worn out",
		"diagnostic_notes": "INTERNAL_TECH_NOTE: Replace 3-way solenoid + silicone gasket"
	}`)
	if code != http.StatusCreated {
		t.Fatalf("create inspection status = %d, want 201; body=%s", code, string(raw))
	}

	// 6. Create Quotation v1, create Quotation v2 (superseding v1), verify stale v1 approval returns 409.
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/quotations", ownerAAuth.AccessToken, "pg-q1-"+runSuffix, `{
		"service_charge_minor": 15000,
		"parts_charge_minor": 20000,
		"discount_minor": 0,
		"tax_minor": 0,
		"currency_code": "AED",
		"diagnosis": "Replace solenoid valve and gasket"
	}`)
	if code != http.StatusCreated {
		t.Fatalf("create quotation v1 status = %d, want 201; body=%s", code, string(raw))
	}
	var q1Resp struct {
		ID         string `json:"id"`
		Version    int    `json:"version"`
		TotalMinor int64  `json:"total_minor"`
	}
	_ = json.Unmarshal(raw, &q1Resp)
	if q1Resp.Version != 1 || q1Resp.TotalMinor != 35000 {
		t.Fatalf("unexpected q1: %+v", q1Resp)
	}

	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/quotations", ownerAAuth.AccessToken, "pg-q2-"+runSuffix, `{
		"service_charge_minor": 15000,
		"parts_charge_minor": 27000,
		"discount_minor": 0,
		"tax_minor": 0,
		"currency_code": "AED",
		"diagnosis": "Replace solenoid valve, OEM pump seal, and group gasket"
	}`)
	if code != http.StatusCreated {
		t.Fatalf("create quotation v2 status = %d, want 201; body=%s", code, string(raw))
	}
	var q2Resp struct {
		ID         string `json:"id"`
		Version    int    `json:"version"`
		TotalMinor int64  `json:"total_minor"`
	}
	_ = json.Unmarshal(raw, &q2Resp)
	if q2Resp.Version != 2 || q2Resp.TotalMinor != 42000 {
		t.Fatalf("unexpected q2: %+v", q2Resp)
	}

	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/quotations/"+q1Resp.ID+"/responses", ownerAAuth.AccessToken, "pg-q1-stale-"+runSuffix, `{
		"decision": "APPROVE",
		"source": "MANUAL_STAFF"
	}`)
	if code != http.StatusConflict {
		t.Fatalf("stale v1 approval status = %d, want 409; body=%s", code, string(raw))
	}

	// 7. Create Tracking Link, read public tracking view (zero PII), approve Quotation v2 via public portal.
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/tracking-link", ownerAAuth.AccessToken, "", "")
	if code != http.StatusCreated {
		t.Fatalf("create tracking link status = %d, want 201; body=%s", code, string(raw))
	}
	var linkResp struct {
		TrackURL string `json:"track_url"`
	}
	_ = json.Unmarshal(raw, &linkResp)
	rawToken := strings.TrimPrefix(linkResp.TrackURL, "https://track.tevvit.com/t/")
	if rawToken == "" || rawToken == linkResp.TrackURL {
		t.Fatalf("unexpected track_url: %q", linkResp.TrackURL)
	}

	code, raw = doHTTP(server1.URL, http.MethodGet, "/api/v1/public/track/"+rawToken, "", "", "")
	if code != http.StatusOK {
		t.Fatalf("public track GET status = %d, want 200; body=%s", code, string(raw))
	}
	pubBody := string(raw)
	for _, forbidden := range []string{"+971501234567", "fatima.private@example.ae", "INTERNAL_SECRET_VIP_NOTE", "INTERNAL_INTAKE_STAFF_NOTE", "INTERNAL_TECH_NOTE"} {
		if strings.Contains(pubBody, forbidden) {
			t.Fatalf("PII or internal note leaked in public tracking view: %q", forbidden)
		}
	}
	var pubView struct {
		ReferenceID     string `json:"reference_id"`
		ActiveQuotation *struct {
			ID            string `json:"id"`
			Version       int    `json:"version"`
			ApprovalNonce string `json:"approval_nonce"`
		} `json:"active_quotation"`
	}
	_ = json.Unmarshal(raw, &pubView)
	if pubView.ReferenceID != "AME-000001" || pubView.ActiveQuotation == nil || pubView.ActiveQuotation.Version != 2 || pubView.ActiveQuotation.ApprovalNonce == "" {
		t.Fatalf("unexpected public tracking view: %s", pubBody)
	}

	approveBody := fmt.Sprintf(`{
		"decision": "APPROVE",
		"quotation_version": 2,
		"approval_nonce": %q
	}`, pubView.ActiveQuotation.ApprovalNonce)
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/public/track/"+rawToken+"/quotations/"+q2Resp.ID+"/decision", "", "pg-portal-approve-"+runSuffix, approveBody)
	if code != http.StatusOK {
		t.Fatalf("portal approve v2 status = %d, want 200; body=%s", code, string(raw))
	}

	// 8. Progress Work Order: START_SERVICE -> MARK_READY_FOR_COLLECTION.
	getVersion := func(baseURL, bearer string) int {
		t.Helper()
		c, b := doHTTP(baseURL, http.MethodGet, "/api/v1/work-orders/"+woResp.ID, bearer, "", "")
		if c != http.StatusOK {
			t.Fatalf("GET work order status = %d, want 200; body=%s", c, string(b))
		}
		var d struct {
			Version int `json:"version"`
		}
		_ = json.Unmarshal(b, &d)
		return d.Version
	}

	v := getVersion(server1.URL, ownerAAuth.AccessToken)
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", ownerAAuth.AccessToken, "pg-start-svc-"+runSuffix, fmt.Sprintf(`{"action":"START_SERVICE","expected_version":%d}`, v))
	if code != http.StatusOK {
		t.Fatalf("START_SERVICE status = %d, want 200; body=%s", code, string(raw))
	}

	v = getVersion(server1.URL, ownerAAuth.AccessToken)
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", ownerAAuth.AccessToken, "pg-ready-"+runSuffix, fmt.Sprintf(`{"action":"MARK_READY_FOR_COLLECTION","expected_version":%d}`, v))
	if code != http.StatusOK {
		t.Fatalf("MARK_READY_FOR_COLLECTION status = %d, want 200; body=%s", code, string(raw))
	}

	// 9. Record Payment with Idempotency-Key + duplicate replay check.
	payIdem := "pg-pay-full-" + runSuffix
	payBody := `{"amount":{"amount_minor":42000,"currency":"AED"},"method":"CARD","reference":"POS-PG-001"}`
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/payments", ownerAAuth.AccessToken, payIdem, payBody)
	if code != http.StatusCreated {
		t.Fatalf("record payment status = %d, want 201; body=%s", code, string(raw))
	}
	var pay1 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &pay1)

	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/payments", ownerAAuth.AccessToken, payIdem, payBody)
	if code != http.StatusCreated {
		t.Fatalf("duplicate payment replay status = %d, want 201; body=%s", code, string(raw))
	}
	var payReplay struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &payReplay)
	if payReplay.ID != pay1.ID {
		t.Fatalf("idempotent payment replay returned different ID: %q vs %q", payReplay.ID, pay1.ID)
	}

	// 10. Record Handover & Close Work Order.
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/handover", ownerAAuth.AccessToken, "pg-handover-"+runSuffix, `{
		"handover_type": "DELIVERED",
		"recipient_name": "Fatima Al Mansoori",
		"customer_acknowledged": true,
		"notes": "Tested steam wand at counter"
	}`)
	if code != http.StatusCreated {
		t.Fatalf("record handover status = %d, want 201; body=%s", code, string(raw))
	}

	v = getVersion(server1.URL, ownerAAuth.AccessToken)
	code, raw = doHTTP(server1.URL, http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", ownerAAuth.AccessToken, "pg-close-"+runSuffix, fmt.Sprintf(`{"action":"CLOSE","expected_version":%d}`, v))
	if code != http.StatusOK {
		t.Fatalf("CLOSE status = %d, want 200; body=%s", code, string(raw))
	}

	// =========================================================================
	// SIMULATE FULL API PROCESS RESTART (zero shared memory!)
	// =========================================================================
	server1.Close()
	server1Closed = true
	if err := db1.Close(); err != nil {
		t.Fatalf("close db1: %v", err)
	}
	db1Closed = true

	db2, err := tenant.OpenPostgresPool(ctx, dsn)
	if err != nil {
		t.Fatalf("open db2 after restart: %v", err)
	}
	t.Cleanup(func() {
		_ = db2.Close()
	})

	rt2, err := postgres.BuildAPIRuntime(db2, rtCfg, discardLogger())
	if err != nil {
		t.Fatalf("BuildAPIRuntime(db2) after restart: %v", err)
	}
	server2 := httptest.NewServer(rt2.Router)
	t.Cleanup(func() {
		server2.Close()
	})

	// =========================================================================
	// POST-RESTART HTTP VERIFICATION ON server2
	// =========================================================================

	// A. Rotate Owner A's pre-restart refresh token on server2 -> 200 OK.
	refreshPayload, _ := json.Marshal(map[string]string{
		"refresh_token": ownerAAuth.RefreshToken,
	})
	code, raw = doHTTP(server2.URL, http.MethodPost, "/api/v1/auth/refresh", "", "", string(refreshPayload))
	if code != http.StatusOK {
		t.Fatalf("post-restart refresh status = %d, want 200; body=%s", code, string(raw))
	}
	var refreshed loginResult
	if err := json.Unmarshal(raw, &refreshed); err != nil || refreshed.AccessToken == "" {
		t.Fatalf("post-restart refresh invalid response: %s", string(raw))
	}

	// B. Call GET /api/v1/me on server2 with refreshed token.
	code, raw = doHTTP(server2.URL, http.MethodGet, "/api/v1/me", refreshed.AccessToken, "", "")
	if code != http.StatusOK {
		t.Fatalf("post-restart GET /api/v1/me status = %d, want 200; body=%s", code, string(raw))
	}
	if !strings.Contains(string(raw), orgAID) {
		t.Fatalf("post-restart /api/v1/me missing orgA ID %s: %s", orgAID, string(raw))
	}

	// C. Call GET /api/v1/work-orders/{id} on server2 and verify full durable state survived restart!
	code, raw = doHTTP(server2.URL, http.MethodGet, "/api/v1/work-orders/"+woResp.ID, refreshed.AccessToken, "", "")
	if code != http.StatusOK {
		t.Fatalf("post-restart GET work order status = %d, want 200; body=%s", code, string(raw))
	}
	var detail struct {
		ReferenceID   string `json:"reference_id"`
		Status        string `json:"status"`
		PaymentStatus string `json:"payment_status"`
		AgreedAmount  struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"agreed_amount"`
		PaidAmount struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"paid_amount"`
		BalanceDue struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"balance_due"`
		Customer *struct {
			ID       string `json:"id"`
			FullName string `json:"full_name"`
		} `json:"customer"`
		Inspections []map[string]any `json:"inspections"`
		Quotations  []struct {
			Version int    `json:"version"`
			Status  string `json:"status"`
		} `json:"quotations"`
		Payments []map[string]any `json:"payments"`
		Handover *struct {
			HandoverType  string `json:"handover_type"`
			RecipientName string `json:"recipient_name"`
		} `json:"handover"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatalf("post-restart work order invalid JSON: %v", err)
	}
	if detail.ReferenceID != "AME-000001" || detail.Status != "CLOSED" || detail.PaymentStatus != "PAID" {
		t.Fatalf("post-restart work order mismatch: ref=%q status=%q payment_status=%q", detail.ReferenceID, detail.Status, detail.PaymentStatus)
	}
	if detail.AgreedAmount.AmountMinor != 42000 || detail.PaidAmount.AmountMinor != 42000 || detail.BalanceDue.AmountMinor != 0 {
		t.Fatalf("post-restart financials mismatch: agreed=%d paid=%d balance=%d",
			detail.AgreedAmount.AmountMinor, detail.PaidAmount.AmountMinor, detail.BalanceDue.AmountMinor)
	}
	if detail.Customer == nil || detail.Customer.ID != custResp.ID {
		t.Fatalf("post-restart customer missing or mismatched: %+v", detail.Customer)
	}
	if len(detail.Inspections) != 1 || len(detail.Quotations) != 2 || len(detail.Payments) != 1 || detail.Handover == nil {
		t.Fatalf("post-restart completeness mismatch: ins=%d quotes=%d pays=%d handover=%v",
			len(detail.Inspections), len(detail.Quotations), len(detail.Payments), detail.Handover)
	}
	if detail.Quotations[0].Version != 1 || detail.Quotations[0].Status != "SUPERSEDED" ||
		detail.Quotations[1].Version != 2 || detail.Quotations[1].Status != "APPROVED" {
		t.Fatalf("post-restart quotation versions mismatch: %+v", detail.Quotations)
	}

	// D. Public tracking token still resolves cleanly across restart!
	code, raw = doHTTP(server2.URL, http.MethodGet, "/api/v1/public/track/"+rawToken, "", "", "")
	if code != http.StatusOK {
		t.Fatalf("post-restart public track GET status = %d, want 200; body=%s", code, string(raw))
	}

	// E. Log in as Org B Owner on server2 and verify strict cross-tenant isolation!
	ownerBAuth := login(server2.URL, ownerBEmail, "shop")
	_ = orgBID

	crossChecks := []struct {
		name   string
		method string
		path   string
		idem   string
		body   string
	}{
		{"Org B GET Org A customer", http.MethodGet, "/api/v1/customers/" + custResp.ID, "", ""},
		{"Org B GET Org A work order", http.MethodGet, "/api/v1/work-orders/" + woResp.ID, "", ""},
		{"Org B POST Org A payment", http.MethodPost, "/api/v1/work-orders/" + woResp.ID + "/payments", "xt-pg-pay-" + runSuffix, `{"amount":{"amount_minor":100,"currency":"AED"},"method":"CASH"}`},
	}
	for _, xc := range crossChecks {
		c, b := doHTTP(server2.URL, xc.method, xc.path, ownerBAuth.AccessToken, xc.idem, xc.body)
		if c != http.StatusNotFound && c != http.StatusForbidden {
			t.Fatalf("post-restart cross-tenant check %q returned %d, want 404 or 403; body=%s", xc.name, c, string(b))
		}
	}

	// Ensure unused sql import is never flagged (db1/db2 are *sql.DB).
	var _ *sql.DB = db2
}
