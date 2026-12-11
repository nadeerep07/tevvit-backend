package httpserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
)

// TestAcceptance14StepRepairShopE2E executes the full repeatable 14-step fictional repair shop
// acceptance scenario end-to-end via HTTP, verifying multi-tenant isolation, atomic reference IDs,
// inspection & versioned quotation superseding, Customer Tracking Portal approval, idempotent
// partial/final payments, handover & closure, and cross-tenant rejection.
func TestAcceptance14StepRepairShopE2E(t *testing.T) {
	hasher := security.NewArgon2Hasher(security.Argon2Params{
		Memory:      8 * 1024,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	})
	signer, err := security.NewJWTSigner("acceptance-14step-secret-key-at-least-32-bytes", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}

	users := authapp.NewInMemoryUserRepository()
	pwHash, err := hasher.Hash("TevvitPass!2026")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}

	// Seed Platform Admin user.
	users.AddUser(authdomain.User{
		ID:              "platform-admin-1",
		Email:           "superadmin@tevvit.com",
		PasswordHash:    pwHash,
		FullName:        "Tevvit Super Admin",
		IsActive:        true,
		IsPlatformAdmin: true,
	})

	authSvc := authapp.NewService(users, authapp.NewInMemorySessionRepository(), hasher, signer, 7*24*time.Hour)
	subSvc := subapp.NewService(subapp.NewInMemorySubscriptionRepository())
	orgSvc := orgapp.NewService(
		orgapp.NewInMemoryOrganizationRepository(),
		orgapp.WithSubscriptionService(subSvc),
		orgapp.WithMembershipDirectory(testMembershipDir{users: users}),
	)

	router := NewRouterWithDeps(Dependencies{
		AuthService:   authSvc,
		TokenVerifier: signer,
		RefreshTTL:    7 * 24 * time.Hour,
		OrgService:    orgSvc,
		SubService:    subSvc,
	})

	doJSON := func(method, path, bearer, idemKey, body string) *httptest.ResponseRecorder {
		var buf *bytes.Buffer
		if body != "" {
			buf = bytes.NewBufferString(body)
		} else {
			buf = bytes.NewBuffer(nil)
		}
		req := httptest.NewRequest(method, path, buf)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if idemKey != "" {
			req.Header.Set("Idempotency-Key", idemKey)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	login := func(email, audience string) string {
		t.Helper()
		payload := map[string]string{
			"email":    email,
			"password": "TevvitPass!2026",
			"audience": audience,
		}
		b, _ := json.Marshal(payload)
		rec := doJSON(http.MethodPost, "/api/v1/auth/login", "", "", string(b))
		if rec.Code != http.StatusOK {
			t.Fatalf("login(%s, %s) status = %d, want 200; body=%s", email, audience, rec.Code, rec.Body.String())
		}
		var resp struct {
			AccessToken string `json:"access_token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.AccessToken == "" {
			t.Fatalf("login(%s) invalid response: %s", email, rec.Body.String())
		}
		return resp.AccessToken
	}

	// =========================================================================
	// STEP 1: Platform Admin creates Org A ("Al Majid Electronics", AME) & Org B ("Desert Tech Repairs", DTR)
	// =========================================================================
	platformToken := login("superadmin@tevvit.com", "platform_admin")

	onboardOrgA := doJSON(http.MethodPost, "/api/v1/platform/organizations", platformToken, "onboard-org-a", `{
		"business_name": "Al Majid Electronics",
		"slug": "al-majid-electronics",
		"country_code": "AE",
		"currency": "AED",
		"timezone": "Asia/Dubai",
		"locale": "en-AE",
		"reference_prefix": "AME",
		"owner_email": "owner@almajid.ae",
		"owner_full_name": "Rashid Al Majid",
		"primary_color": "#0F766E",
		"secondary_color": "#14B8A6"
	}`)
	if onboardOrgA.Code != http.StatusCreated {
		t.Fatalf("Step 1 (Org A onboard) status = %d, want 201; body=%s", onboardOrgA.Code, onboardOrgA.Body.String())
	}
	var orgAResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(onboardOrgA.Body.Bytes(), &orgAResp)

	onboardOrgB := doJSON(http.MethodPost, "/api/v1/platform/organizations", platformToken, "onboard-org-b", `{
		"business_name": "Desert Tech Repairs",
		"slug": "desert-tech-repairs",
		"country_code": "AE",
		"currency": "AED",
		"timezone": "Asia/Dubai",
		"locale": "en-AE",
		"reference_prefix": "DTR",
		"owner_email": "owner@deserttech.ae",
		"owner_full_name": "Khalid Al Nuaimi",
		"primary_color": "#1D4ED8",
		"secondary_color": "#60A5FA"
	}`)
	if onboardOrgB.Code != http.StatusCreated {
		t.Fatalf("Step 1 (Org B onboard) status = %d, want 201; body=%s", onboardOrgB.Code, onboardOrgB.Body.String())
	}
	var orgBResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(onboardOrgB.Body.Bytes(), &orgBResp)

	// Attach owner credentials & memberships for Org A and Org B.
	users.AddUser(authdomain.User{
		ID:           "owner-org-a",
		Email:        "owner@almajid.ae",
		PasswordHash: pwHash,
		FullName:     "Rashid Al Majid",
		IsActive:     true,
	})
	users.AddMembership(authdomain.Membership{
		ID:             "mem-org-a",
		UserID:         "owner-org-a",
		OrganizationID: orgAResp.ID,
		RoleKey:        authdomain.RoleOwner,
		Status:         authdomain.MembershipActive,
	})
	users.AddUser(authdomain.User{
		ID:           "owner-org-b",
		Email:        "owner@deserttech.ae",
		PasswordHash: pwHash,
		FullName:     "Khalid Al Nuaimi",
		IsActive:     true,
	})
	users.AddMembership(authdomain.Membership{
		ID:             "mem-org-b",
		UserID:         "owner-org-b",
		OrganizationID: orgBResp.ID,
		RoleKey:        authdomain.RoleOwner,
		Status:         authdomain.MembershipActive,
	})

	// =========================================================================
	// STEP 2: Org A Owner (and Org B Owner) log in
	// =========================================================================
	orgAToken := login("owner@almajid.ae", "shop")
	orgBToken := login("owner@deserttech.ae", "shop")

	// =========================================================================
	// STEP 3: Org A Owner registers Customer
	// =========================================================================
	custRec := doJSON(http.MethodPost, "/api/v1/customers", orgAToken, "cust-create-1", `{
		"full_name": "Fatima Al Mansoori",
		"phone": "+971501234567",
		"email": "fatima.private@example.ae",
		"whatsapp_consent": true,
		"preferred_language": "en",
		"notes": "INTERNAL_SECRET_VIP_NOTE"
	}`)
	if custRec.Code != http.StatusCreated {
		t.Fatalf("Step 3 (create customer) status = %d, want 201; body=%s", custRec.Code, custRec.Body.String())
	}
	var custResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(custRec.Body.Bytes(), &custResp)

	// =========================================================================
	// STEP 4: Org A Owner creates Service Category
	// =========================================================================
	catRec := doJSON(http.MethodPost, "/api/v1/organization/service-categories", orgAToken, "cat-create-1", `{
		"name": "Home Appliances",
		"code": "APPLIANCE",
		"description": "Kitchen and home electronics repair"
	}`)
	if catRec.Code != http.StatusCreated {
		t.Fatalf("Step 4 (create category) status = %d, want 201; body=%s", catRec.Code, catRec.Body.String())
	}
	var catResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(catRec.Body.Bytes(), &catResp)

	// =========================================================================
	// STEP 5: Org A Owner creates Work Order -> verifies atomic AME-000001
	// =========================================================================
	woRec := doJSON(http.MethodPost, "/api/v1/work-orders", orgAToken, "wo-create-1", `{
		"customer_id": "`+custResp.ID+`",
		"category_id": "`+catResp.ID+`",
		"item_name": "Breville Barista Express",
		"brand": "Breville",
		"model": "BES870XL",
		"serial_number": "SN-998877",
		"reported_issue": "No steam pressure and leaking gasket",
		"notes": "INTERNAL_INTAKE_STAFF_NOTE"
	}`)
	if woRec.Code != http.StatusCreated {
		t.Fatalf("Step 5 (create work order) status = %d, want 201; body=%s", woRec.Code, woRec.Body.String())
	}
	var woResp struct {
		ID          string `json:"id"`
		ReferenceID string `json:"reference_id"`
		Status      string `json:"status"`
		Version     int    `json:"version"`
	}
	_ = json.Unmarshal(woRec.Body.Bytes(), &woResp)
	if woResp.ReferenceID != "AME-000001" {
		t.Fatalf("Step 5 reference_id = %q, want AME-000001", woResp.ReferenceID)
	}
	if woResp.Status != "RECEIVED" {
		t.Fatalf("Step 5 status = %q, want RECEIVED", woResp.Status)
	}

	// =========================================================================
	// STEP 6: Org A records Inspection -> advances to UNDER_INSPECTION
	// =========================================================================
	insRec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/inspections", orgAToken, "ins-1", `{
		"repair_feasible": true,
		"physical_condition": "Good exterior, scale buildup around group head",
		"findings": "Solenoid valve stuck and group gasket worn out",
		"diagnostic_notes": "INTERNAL_TECH_NOTE: Replace 3-way solenoid + silicone gasket",
		"assigned_technician_id": "owner-org-a"
	}`)
	if insRec.Code != http.StatusCreated {
		t.Fatalf("Step 6 (create inspection) status = %d, want 201; body=%s", insRec.Code, insRec.Body.String())
	}

	// =========================================================================
	// STEP 7: Org A creates Quotation v1
	// =========================================================================
	q1Rec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/quotations", orgAToken, "quote-v1", `{
		"service_charge_minor": 15000,
		"parts_charge_minor": 20000,
		"discount_minor": 0,
		"tax_minor": 0,
		"currency_code": "AED",
		"diagnosis": "Replace solenoid valve and gasket"
	}`)
	if q1Rec.Code != http.StatusCreated {
		t.Fatalf("Step 7 (create quotation v1) status = %d, want 201; body=%s", q1Rec.Code, q1Rec.Body.String())
	}
	var q1Resp struct {
		ID         string `json:"id"`
		Version    int    `json:"version"`
		Status     string `json:"status"`
		TotalMinor int64  `json:"total_minor"`
	}
	_ = json.Unmarshal(q1Rec.Body.Bytes(), &q1Resp)
	if q1Resp.Version != 1 || q1Resp.Status != "SENT" || q1Resp.TotalMinor != 35000 {
		t.Fatalf("Step 7 unexpected q1: %+v", q1Resp)
	}

	// =========================================================================
	// STEP 8: Org A creates Quotation v2 -> verifies v1 SUPERSEDED and v1 approval returns 409!
	// =========================================================================
	q2Rec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/quotations", orgAToken, "quote-v2", `{
		"service_charge_minor": 15000,
		"parts_charge_minor": 27000,
		"discount_minor": 0,
		"tax_minor": 0,
		"currency_code": "AED",
		"diagnosis": "Replace solenoid valve, OEM pump seal, and group gasket"
	}`)
	if q2Rec.Code != http.StatusCreated {
		t.Fatalf("Step 8 (create quotation v2) status = %d, want 201; body=%s", q2Rec.Code, q2Rec.Body.String())
	}
	var q2Resp struct {
		ID         string `json:"id"`
		Version    int    `json:"version"`
		Status     string `json:"status"`
		TotalMinor int64  `json:"total_minor"`
	}
	_ = json.Unmarshal(q2Rec.Body.Bytes(), &q2Resp)
	if q2Resp.Version != 2 || q2Resp.Status != "SENT" || q2Resp.TotalMinor != 42000 {
		t.Fatalf("Step 8 unexpected q2: %+v", q2Resp)
	}

	// Stale v1 approval MUST be rejected with 409 Conflict!
	staleApproveRec := doJSON(http.MethodPost, "/api/v1/quotations/"+q1Resp.ID+"/responses", orgAToken, "resp-v1-stale", `{
		"decision": "APPROVE",
		"source": "MANUAL_STAFF"
	}`)
	if staleApproveRec.Code != http.StatusConflict {
		t.Fatalf("Step 8 (stale v1 approval) status = %d, want 409; body=%s", staleApproveRec.Code, staleApproveRec.Body.String())
	}

	// =========================================================================
	// STEP 9: Approve Quotation v2 via Customer Tracking Portal (T-308)
	// =========================================================================
	linkRec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/tracking-link", orgAToken, "", "")
	if linkRec.Code != http.StatusCreated {
		t.Fatalf("Step 9 (create tracking link) status = %d, want 201; body=%s", linkRec.Code, linkRec.Body.String())
	}
	var linkResp struct {
		TrackURL         string `json:"track_url"`
		WhatsAppShareURL string `json:"whatsapp_share_url"`
		ShareChannel     string `json:"share_channel"`
		ShareStatus      string `json:"share_status"`
	}
	_ = json.Unmarshal(linkRec.Body.Bytes(), &linkResp)
	if !strings.HasPrefix(linkResp.TrackURL, "https://track.tevvit.com/t/") {
		t.Fatalf("Step 9 unexpected track_url: %q", linkResp.TrackURL)
	}
	if !strings.HasPrefix(linkResp.WhatsAppShareURL, "https://wa.me/971501234567?text=") {
		t.Fatalf("Step 9 unexpected whatsapp_share_url: %q", linkResp.WhatsAppShareURL)
	}
	if linkResp.ShareStatus != "MANUAL_PREPARED" {
		t.Fatalf("Step 9 share_status = %q, want MANUAL_PREPARED", linkResp.ShareStatus)
	}

	rawToken := strings.TrimPrefix(linkResp.TrackURL, "https://track.tevvit.com/t/")

	// Unknown token MUST return uniform 404.
	badTokRec := doJSON(http.MethodGet, "/api/v1/public/track/does-not-exist-token", "", "", "")
	if badTokRec.Code != http.StatusNotFound {
		t.Fatalf("Step 9 (unknown token) status = %d, want 404", badTokRec.Code)
	}

	// Public GET returns customer-safe view without leaking PII or internal notes.
	pubGetRec := doJSON(http.MethodGet, "/api/v1/public/track/"+rawToken, "", "", "")
	if pubGetRec.Code != http.StatusOK {
		t.Fatalf("Step 9 (public track GET) status = %d, want 200; body=%s", pubGetRec.Code, pubGetRec.Body.String())
	}
	pubBodyStr := pubGetRec.Body.String()
	for _, forbidden := range []string{"+971501234567", "fatima.private@example.ae", "INTERNAL_SECRET_VIP_NOTE", "INTERNAL_INTAKE_STAFF_NOTE", "INTERNAL_TECH_NOTE"} {
		if strings.Contains(pubBodyStr, forbidden) {
			t.Fatalf("Step 9 PII/internal note leaked in public tracking response: %q", forbidden)
		}
	}
	var pubView struct {
		ReferenceID     string `json:"reference_id"`
		ActiveQuotation *struct {
			ID            string `json:"id"`
			Version       int    `json:"version"`
			ApprovalNonce string `json:"approval_nonce"`
			CanDecide     bool   `json:"can_decide"`
		} `json:"active_quotation"`
	}
	_ = json.Unmarshal(pubGetRec.Body.Bytes(), &pubView)
	if pubView.ReferenceID != "AME-000001" || pubView.ActiveQuotation == nil || pubView.ActiveQuotation.Version != 2 || pubView.ActiveQuotation.ApprovalNonce == "" {
		t.Fatalf("Step 9 unexpected public tracking view: %s", pubBodyStr)
	}

	// GET on decision endpoint MUST be rejected with 405 Method Not Allowed.
	getDecisionRec := doJSON(http.MethodGet, "/api/v1/public/track/"+rawToken+"/quotations/"+q2Resp.ID+"/decision", "", "", "")
	if getDecisionRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("Step 9 (GET on decision endpoint) status = %d, want 405", getDecisionRec.Code)
	}

	// POST approval with valid token + quotation_version + approval_nonce succeeds.
	approveV2Rec := doJSON(http.MethodPost, "/api/v1/public/track/"+rawToken+"/quotations/"+q2Resp.ID+"/decision", "", "portal-approve-v2", `{
		"decision": "APPROVE",
		"quotation_version": 2,
		"approval_nonce": "`+pubView.ActiveQuotation.ApprovalNonce+`"
	}`)
	if approveV2Rec.Code != http.StatusOK {
		t.Fatalf("Step 9 (portal approve v2) status = %d, want 200; body=%s", approveV2Rec.Code, approveV2Rec.Body.String())
	}

	// Attempting to decide again with a different idempotency key MUST return 409 Conflict.
	reDecideRec := doJSON(http.MethodPost, "/api/v1/public/track/"+rawToken+"/quotations/"+q2Resp.ID+"/decision", "", "portal-approve-v2-again", `{
		"decision": "REJECT",
		"quotation_version": 2,
		"approval_nonce": "`+pubView.ActiveQuotation.ApprovalNonce+`"
	}`)
	if reDecideRec.Code != http.StatusConflict {
		t.Fatalf("Step 9 (re-deciding approved v2) status = %d, want 409; body=%s", reDecideRec.Code, reDecideRec.Body.String())
	}

	// =========================================================================
	// STEP 10: Progress Work Order -> SERVICE_IN_PROGRESS
	// =========================================================================
	getCurrentVersion := func() int {
		t.Helper()
		rec := doJSON(http.MethodGet, "/api/v1/work-orders/"+woResp.ID, orgAToken, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET work order status = %d, want 200", rec.Code)
		}
		var d struct {
			Version int `json:"version"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &d)
		return d.Version
	}

	v := getCurrentVersion()
	inProgRec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", orgAToken, "tr-start-service", `{
		"action": "START_SERVICE",
		"expected_version": `+jsonInt(v)+`
	}`)
	if inProgRec.Code != http.StatusOK {
		t.Fatalf("Step 10 (START_SERVICE) status = %d, want 200; body=%s", inProgRec.Code, inProgRec.Body.String())
	}

	// =========================================================================
	// STEP 11: Progress Work Order -> READY_FOR_COLLECTION
	// =========================================================================
	v = getCurrentVersion()
	readyRec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", orgAToken, "tr-ready", `{
		"action": "MARK_READY_FOR_COLLECTION",
		"expected_version": `+jsonInt(v)+`
	}`)
	if readyRec.Code != http.StatusOK {
		t.Fatalf("Step 11 (MARK_READY_FOR_COLLECTION) status = %d, want 200; body=%s", readyRec.Code, readyRec.Body.String())
	}

	// =========================================================================
	// STEP 12: Record partial Payment + replay duplicate Idempotency-Key + final Payment
	// =========================================================================
	pay1Rec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/payments", orgAToken, "pay-partial-1", `{
		"amount": {"amount_minor": 20000, "currency": "AED"},
		"method": "CASH",
		"reference": "RCPT-001"
	}`)
	if pay1Rec.Code != http.StatusCreated {
		t.Fatalf("Step 12 (partial payment) status = %d, want 201; body=%s", pay1Rec.Code, pay1Rec.Body.String())
	}
	var pay1Resp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(pay1Rec.Body.Bytes(), &pay1Resp)

	// Replay exact same Idempotency-Key -> MUST return same ID and NOT double-count!
	pay1ReplayRec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/payments", orgAToken, "pay-partial-1", `{
		"amount": {"amount_minor": 20000, "currency": "AED"},
		"method": "CASH",
		"reference": "RCPT-001"
	}`)
	if pay1ReplayRec.Code != http.StatusCreated {
		t.Fatalf("Step 12 (partial payment replay) status = %d, want 201; body=%s", pay1ReplayRec.Code, pay1ReplayRec.Body.String())
	}
	var pay1ReplayResp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(pay1ReplayRec.Body.Bytes(), &pay1ReplayResp)
	if pay1ReplayResp.ID != pay1Resp.ID {
		t.Fatalf("Step 12 idempotent replay returned different payment ID: %q vs %q", pay1ReplayResp.ID, pay1Resp.ID)
	}

	// Verify PARTIALLY_PAID and paid_amount == 20000 (not 40000!)
	midDetailRec := doJSON(http.MethodGet, "/api/v1/work-orders/"+woResp.ID, orgAToken, "", "")
	var midDetail struct {
		PaymentStatus string `json:"payment_status"`
		PaidAmount    struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"paid_amount"`
	}
	_ = json.Unmarshal(midDetailRec.Body.Bytes(), &midDetail)
	if midDetail.PaymentStatus != "PARTIALLY_PAID" || midDetail.PaidAmount.AmountMinor != 20000 {
		t.Fatalf("Step 12 after replay got payment_status=%q paid=%d, want PARTIALLY_PAID 20000", midDetail.PaymentStatus, midDetail.PaidAmount.AmountMinor)
	}

	// Record final payment (220.00 AED) -> PAID
	pay2Rec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/payments", orgAToken, "pay-final-2", `{
		"amount": {"amount_minor": 22000, "currency": "AED"},
		"method": "CARD",
		"reference": "POS-8891"
	}`)
	if pay2Rec.Code != http.StatusCreated {
		t.Fatalf("Step 12 (final payment) status = %d, want 201; body=%s", pay2Rec.Code, pay2Rec.Body.String())
	}

	// =========================================================================
	// STEP 13: Record Handover (DELIVERED) & Close Work Order (CLOSED)
	// =========================================================================
	hoRec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/handover", orgAToken, "handover-1", `{
		"handover_type": "DELIVERED",
		"recipient_name": "Fatima Al Mansoori",
		"customer_acknowledged": true,
		"notes": "Tested steam wand with customer at counter"
	}`)
	if hoRec.Code != http.StatusCreated {
		t.Fatalf("Step 13 (handover) status = %d, want 201; body=%s", hoRec.Code, hoRec.Body.String())
	}

	v = getCurrentVersion()
	closeRec := doJSON(http.MethodPost, "/api/v1/work-orders/"+woResp.ID+"/transitions", orgAToken, "tr-close", `{
		"action": "CLOSE",
		"expected_version": `+jsonInt(v)+`
	}`)
	if closeRec.Code != http.StatusOK {
		t.Fatalf("Step 13 (CLOSE) status = %d, want 200; body=%s", closeRec.Code, closeRec.Body.String())
	}

	// =========================================================================
	// STEP 14: Org A Owner retrieves full detail & financial summary;
	//          Org B cross-tenant access to Org A resources MUST fail (404/403);
	//          Revoking tracking link immediately invalidates public URL (404).
	// =========================================================================
	finalRec := doJSON(http.MethodGet, "/api/v1/work-orders/"+woResp.ID, orgAToken, "", "")
	if finalRec.Code != http.StatusOK {
		t.Fatalf("Step 14 (final detail) status = %d, want 200; body=%s", finalRec.Code, finalRec.Body.String())
	}
	var finalDetail struct {
		ReferenceID   string `json:"reference_id"`
		Status        string `json:"status"`
		PaymentStatus string `json:"payment_status"`
		AgreedAmount  struct {
			AmountMinor int64  `json:"amount_minor"`
			Currency    string `json:"currency"`
		} `json:"agreed_amount"`
		PaidAmount struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"paid_amount"`
		BalanceDue struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"balance_due"`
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
		Timeline []map[string]any `json:"timeline"`
	}
	if err := json.Unmarshal(finalRec.Body.Bytes(), &finalDetail); err != nil {
		t.Fatalf("Step 14 invalid JSON: %v", err)
	}
	if finalDetail.Status != "CLOSED" || finalDetail.PaymentStatus != "PAID" {
		t.Fatalf("Step 14 status=%q payment_status=%q, want CLOSED PAID", finalDetail.Status, finalDetail.PaymentStatus)
	}
	if finalDetail.AgreedAmount.AmountMinor != 42000 || finalDetail.PaidAmount.AmountMinor != 42000 || finalDetail.BalanceDue.AmountMinor != 0 {
		t.Fatalf("Step 14 financial mismatch: agreed=%d paid=%d balance=%d",
			finalDetail.AgreedAmount.AmountMinor, finalDetail.PaidAmount.AmountMinor, finalDetail.BalanceDue.AmountMinor)
	}
	if len(finalDetail.Inspections) != 1 || len(finalDetail.Quotations) != 2 || len(finalDetail.Payments) != 2 || finalDetail.Handover == nil {
		t.Fatalf("Step 14 completeness mismatch: ins=%d quotes=%d pays=%d handover=%v",
			len(finalDetail.Inspections), len(finalDetail.Quotations), len(finalDetail.Payments), finalDetail.Handover)
	}
	if finalDetail.Quotations[0].Status != "SUPERSEDED" || finalDetail.Quotations[1].Status != "APPROVED" {
		t.Fatalf("Step 14 quotation versions mismatch: %+v", finalDetail.Quotations)
	}
	if len(finalDetail.Timeline) < 8 {
		t.Fatalf("Step 14 expected full audit timeline (>=8 entries), got %d", len(finalDetail.Timeline))
	}

	// Cross-tenant isolation verification: Org B MUST NOT access any Org A resource!
	crossChecks := []struct {
		name   string
		method string
		path   string
		idem   string
		body   string
	}{
		{"Org B GET Org A customer", http.MethodGet, "/api/v1/customers/" + custResp.ID, "", ""},
		{"Org B GET Org A work order", http.MethodGet, "/api/v1/work-orders/" + woResp.ID, "", ""},
		{"Org B POST Org A quotation response", http.MethodPost, "/api/v1/quotations/" + q2Resp.ID + "/responses", "xt-q", `{"decision":"APPROVE","source":"MANUAL_STAFF"}`},
		{"Org B POST Org A payment", http.MethodPost, "/api/v1/work-orders/" + woResp.ID + "/payments", "xt-pay", `{"amount":{"amount_minor":100,"currency":"AED"},"method":"CASH"}`},
		{"Org B POST Org A handover", http.MethodPost, "/api/v1/work-orders/" + woResp.ID + "/handover", "xt-ho", `{"handover_type":"DELIVERED","recipient_name":"Intruder"}`},
		{"Org B POST Org A tracking link", http.MethodPost, "/api/v1/work-orders/" + woResp.ID + "/tracking-link", "", ""},
	}
	for _, xc := range crossChecks {
		rec := doJSON(xc.method, xc.path, orgBToken, xc.idem, xc.body)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
			t.Fatalf("Step 14 cross-tenant check %q returned %d, want 404 or 403; body=%s", xc.name, rec.Code, rec.Body.String())
		}
	}

	// Revoke tracking link and verify immediate invalidation (404).
	revokeRec := doJSON(http.MethodDelete, "/api/v1/work-orders/"+woResp.ID+"/tracking-link", orgAToken, "", "")
	if revokeRec.Code != http.StatusNoContent {
		t.Fatalf("Step 14 revoke tracking link status = %d, want 204", revokeRec.Code)
	}
	afterRevokeRec := doJSON(http.MethodGet, "/api/v1/public/track/"+rawToken, "", "", "")
	if afterRevokeRec.Code != http.StatusNotFound {
		t.Fatalf("Step 14 public track after revoke status = %d, want 404", afterRevokeRec.Code)
	}
}

func jsonInt(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}
