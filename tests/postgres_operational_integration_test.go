//go:build integration

package tests

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

func tenantCtx(t *testing.T, org testOrg) context.Context {
	t.Helper()
	ctx, err := tenant.WithInfo(context.Background(), tenant.Info{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		t.Fatalf("tenant.WithInfo(%s): %v", org.SchemaName, err)
	}
	return ctx
}

func opsInsertCustomer(t *testing.T, ctx context.Context, starter tenant.TxStarter, fullName, phoneE164, email string, consent bool) string {
	t.Helper()
	id := testUUIDv7(t)
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO customers (id, full_name, phone_e164, email, whatsapp_consent, notes)
VALUES ($1, $2, $3, $4, $5, $6)`,
			id, fullName, phoneE164, email, consent, "ops integration customer")
	}); err != nil {
		t.Fatalf("insert customer %s: %v", phoneE164, err)
	}
	return id
}

func opsInsertCategory(t *testing.T, ctx context.Context, starter tenant.TxStarter, name, code string) string {
	t.Helper()
	id := testUUIDv7(t)
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO service_categories (id, name, code, custom_fields_schema, is_active)
VALUES ($1, $2, $3, '{"fields":[{"key":"imei","type":"text"}]}'::jsonb, TRUE)`,
			id, name, code)
	}); err != nil {
		t.Fatalf("insert service_category %s: %v", code, err)
	}
	return id
}

func opsInsertWorkOrder(t *testing.T, ctx context.Context, starter tenant.TxStarter, customerID, categoryID, prefix string) (string, string) {
	t.Helper()
	woID := testUUIDv7(t)
	actorID := testUUIDv7(t)
	var refID string

	fixedClock := func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) }
	gen := tenant.NewReferenceSequenceGeneratorWithClock(fixedClock)
	format := tenant.ReferenceFormat{Prefix: prefix, Padding: 6, IncludeYear: true}

	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		var err error
		refID, err = gen.NextReferenceID(ctx, tx, "WORK_ORDER", format)
		if err != nil {
			return err
		}
		return tx.Exec(ctx, `
INSERT INTO work_orders (
    id, reference_id, customer_id, category_id, status, payment_status,
    whatsapp_mode, item_name, brand, model, serial_number, reported_issue,
    currency_code, version, created_by
) VALUES (
    $1, $2, $3, $4, 'RECEIVED', 'UNPAID',
    'AUTO', 'iPhone 15 Pro', 'Apple', 'A3101', 'SN-OPS-001', 'Cracked OLED display',
    'AED', 1, $5
)`, woID, refID, customerID, categoryID, actorID)
	}); err != nil {
		t.Fatalf("insert work_order: %v", err)
	}
	return woID, refID
}

// -----------------------------------------------------------------------------
// Scenario 1: Customer creation, retrieval & E.164 search
// -----------------------------------------------------------------------------
func TestPGOps01_CustomerCreateRetrieveAndE164Search(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "CUS", nil)
	ctx := tenantCtx(t, org)

	phone := "+971501234567"
	custID := opsInsertCustomer(t, ctx, starter, "Amina Al Mansoori", phone, "amina@example.com", true)

	var gotID, gotName, gotPhone, gotEmail string
	var gotConsent bool
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT id, full_name, phone_e164, COALESCE(email, ''), whatsapp_consent
FROM customers
WHERE phone_e164 = $1`, phone).Scan(&gotID, &gotName, &gotPhone, &gotEmail, &gotConsent)
	}); err != nil {
		t.Fatalf("search customer by E.164 phone: %v", err)
	}

	if gotID != custID || gotName != "Amina Al Mansoori" || gotPhone != phone || gotEmail != "amina@example.com" || !gotConsent {
		t.Fatalf("unexpected customer row: id=%s name=%q phone=%q email=%q consent=%v", gotID, gotName, gotPhone, gotEmail, gotConsent)
	}
}

// -----------------------------------------------------------------------------
// Scenario 2: Tenant-scoped customer uniqueness / isolation (same phone in Org A & Org B)
// -----------------------------------------------------------------------------
func TestPGOps02_TenantScopedCustomerPhoneIsolation(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	orgA, _ := provisionTestOrg(t, db, starter, "CUA", nil)
	orgB, _ := provisionTestOrg(t, db, starter, "CUB", nil)

	ctxA := tenantCtx(t, orgA)
	ctxB := tenantCtx(t, orgB)

	sharedPhone := "+971559876543"
	idA := opsInsertCustomer(t, ctxA, starter, "Tenant A Customer", sharedPhone, "a@example.com", true)
	idB := opsInsertCustomer(t, ctxB, starter, "Tenant B Customer", sharedPhone, "b@example.com", false)

	var nameA, nameB string
	if err := tenant.WithTenantTx(ctxA, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `SELECT full_name FROM customers WHERE phone_e164 = $1`, sharedPhone).Scan(&nameA)
	}); err != nil {
		t.Fatalf("query Org A customer: %v", err)
	}
	if err := tenant.WithTenantTx(ctxB, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `SELECT full_name FROM customers WHERE phone_e164 = $1`, sharedPhone).Scan(&nameB)
	}); err != nil {
		t.Fatalf("query Org B customer: %v", err)
	}

	if idA == idB || nameA != "Tenant A Customer" || nameB != "Tenant B Customer" {
		t.Fatalf("expected independent customer records across tenants, got A=(%s,%q) B=(%s,%q)", idA, nameA, idB, nameB)
	}
}

// -----------------------------------------------------------------------------
// Scenario 3: Service category creation & retrieval
// -----------------------------------------------------------------------------
func TestPGOps03_ServiceCategoryCreateAndRetrieve(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "CAT", nil)
	ctx := tenantCtx(t, org)

	catID := opsInsertCategory(t, ctx, starter, "Gaming Consoles", "CONSOLES")

	var gotID, gotName, gotCode, gotSchema string
	var isActive bool
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT id, name, code, custom_fields_schema::text, is_active
FROM service_categories
WHERE code = $1`, "CONSOLES").Scan(&gotID, &gotName, &gotCode, &gotSchema, &isActive)
	}); err != nil {
		t.Fatalf("retrieve service_category: %v", err)
	}
	if gotID != catID || gotName != "Gaming Consoles" || gotCode != "CONSOLES" || !isActive || !strings.Contains(gotSchema, "imei") {
		t.Fatalf("unexpected category: id=%s name=%q code=%q active=%v schema=%s", gotID, gotName, gotCode, isActive, gotSchema)
	}

	// Duplicate code must fail UNIQUE constraint.
	err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO service_categories (id, name, code, is_active)
VALUES ($1, 'Duplicate Consoles', 'CONSOLES', TRUE)`, testUUIDv7(t))
	})
	if err == nil {
		t.Fatal("expected UNIQUE constraint error for duplicate service_categories.code")
	}
}

// -----------------------------------------------------------------------------
// Scenario 4: Work order creation with atomic NextReferenceID
// -----------------------------------------------------------------------------
func TestPGOps04_WorkOrderCreationWithAtomicReferenceID(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "WOC", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Omar Hassan", "+971502223344", "omar@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Smartwatches", "WATCHES")

	wo1, ref1 := opsInsertWorkOrder(t, ctx, starter, custID, catID, "WOC")
	wo2, ref2 := opsInsertWorkOrder(t, ctx, starter, custID, catID, "WOC")

	if ref1 != "WOC-2026-000001" || ref2 != "WOC-2026-000002" {
		t.Fatalf("expected contiguous atomic references WOC-2026-000001 & WOC-2026-000002, got %q & %q", ref1, ref2)
	}

	var gotRef, gotStatus string
	var gotVersion int
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT reference_id, status, version
FROM work_orders
WHERE id = $1`, wo1).Scan(&gotRef, &gotStatus, &gotVersion)
	}); err != nil {
		t.Fatalf("query work_order %s: %v", wo1, err)
	}
	if gotRef != ref1 || gotStatus != "RECEIVED" || gotVersion != 1 || wo1 == wo2 {
		t.Fatalf("unexpected work_order state: ref=%q status=%q version=%d", gotRef, gotStatus, gotVersion)
	}
}

// -----------------------------------------------------------------------------
// Scenario 5: Work order state transitions & optimistic concurrency
// -----------------------------------------------------------------------------
func TestPGOps05_WorkOrderStateTransitionsAndOptimisticConcurrency(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "OPT", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Zaid Tariq", "+971503334455", "zaid@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Audio Gear", "AUDIO")
	woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "OPT")

	// Valid transition: RECEIVED (v1) -> UNDER_INSPECTION (v2)
	var v2 int
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
UPDATE work_orders
SET status = 'UNDER_INSPECTION', version = version + 1, updated_at = NOW()
WHERE id = $1 AND version = $2
RETURNING version`, woID, 1).Scan(&v2)
	}); err != nil {
		t.Fatalf("transition v1 -> v2 failed: %v", err)
	}
	if v2 != 2 {
		t.Fatalf("expected version=2, got %d", v2)
	}

	// Stale version update (attempting with version=1) MUST affect 0 rows (sql.ErrNoRows from RETURNING).
	var staleVersion int
	err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
UPDATE work_orders
SET status = 'CANCELLED', version = version + 1, updated_at = NOW()
WHERE id = $1 AND version = $2
RETURNING version`, woID, 1).Scan(&staleVersion)
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows (0 rows affected) on stale optimistic version, got %v", err)
	}

	// Verify persisted state remained UNDER_INSPECTION at version 2.
	var currentStatus string
	var currentVersion int
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `SELECT status, version FROM work_orders WHERE id = $1`, woID).Scan(&currentStatus, &currentVersion)
	}); err != nil {
		t.Fatalf("query work_order after stale attempt: %v", err)
	}
	if currentStatus != "UNDER_INSPECTION" || currentVersion != 2 {
		t.Fatalf("expected UNDER_INSPECTION v2 after stale attempt, got %s v%d", currentStatus, currentVersion)
	}
}

// -----------------------------------------------------------------------------
// Scenario 6: Inspection persistence linked to work order
// -----------------------------------------------------------------------------
func TestPGOps06_InspectionPersistenceLinkedToWorkOrder(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "INS", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Nadia Karim", "+971504445566", "nadia@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Tablets", "TABLETS")
	woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "INS")

	inspID := testUUIDv7(t)
	techID := testUUIDv7(t)
	eta := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Microsecond)

	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO inspections (
    id, work_order_id, physical_condition, findings, diagnostic_notes, reason,
    repair_feasible, assigned_technician_id, estimated_completion_at, recorded_by
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			inspID, woID, "Minor frame scuffs, glass shattered",
			"OLED panel damaged; logic board passes diagnostics",
			"Requires genuine display assembly and waterproof seal",
			"Repairable after display replacement", true, techID, eta, techID)
	}); err != nil {
		t.Fatalf("insert inspection: %v", err)
	}

	var gotWOID, gotCondition, gotFindings, gotNotes, gotReason, gotTechID string
	var gotFeasible bool
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT work_order_id, physical_condition, findings, COALESCE(diagnostic_notes, ''), COALESCE(reason, ''), repair_feasible, assigned_technician_id
FROM inspections
WHERE id = $1`, inspID).Scan(&gotWOID, &gotCondition, &gotFindings, &gotNotes, &gotReason, &gotFeasible, &gotTechID)
	}); err != nil {
		t.Fatalf("query inspection: %v", err)
	}

	if gotWOID != woID || !gotFeasible || gotTechID != techID || !strings.Contains(gotFindings, "OLED") || gotNotes == "" || gotReason == "" || gotCondition == "" {
		t.Fatalf("unexpected inspection record: wo=%s feasible=%v tech=%s findings=%q", gotWOID, gotFeasible, gotTechID, gotFindings)
	}
}

// -----------------------------------------------------------------------------
// Scenario 7: Quotation versioning (v1 -> v2 SUPERSEDED), approval of v2, stale v1 rejection
// -----------------------------------------------------------------------------
func TestPGOps07_QuotationVersioningApprovalAndStaleRejection(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "QUO", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Faisal Noor", "+971505556677", "faisal@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Cameras", "CAMERAS")
	woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "QUO")

	actorID := testUUIDv7(t)
	deciderID := testUUIDv7(t)
	q1ID := testUUIDv7(t)
	q2ID := testUUIDv7(t)

	// Issue v1 quotation.
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO quotations (
    id, work_order_id, version, status, total_minor,
    service_charge_minor, parts_charge_minor, discount_minor, tax_minor,
    currency_code, diagnosis, notes, created_by
) VALUES ($1, $2, 1, 'SENT', 45000, 15000, 30000, 0, 0, 'AED', 'Display replacement', 'Initial estimate', $3)`,
			q1ID, woID, actorID)
	}); err != nil {
		t.Fatalf("insert quotation v1: %v", err)
	}

	// Issue revised v2 quotation and supersede v1 atomically.
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
UPDATE quotations
SET status = 'SUPERSEDED'
WHERE id = $1 AND status = 'SENT'`, q1ID); err != nil {
			return err
		}
		return tx.Exec(ctx, `
INSERT INTO quotations (
    id, work_order_id, version, status, total_minor,
    service_charge_minor, parts_charge_minor, discount_minor, tax_minor,
    currency_code, diagnosis, notes, created_by
) VALUES ($1, $2, 2, 'SENT', 42000, 15000, 30000, 5000, 2000, 'AED', 'Display + loyalty discount', 'Revised quote', $3)`,
			q2ID, woID, actorID)
	}); err != nil {
		t.Fatalf("supersede v1 and insert v2: %v", err)
	}

	// Stale v1 approval MUST match 0 rows because v1 is already SUPERSEDED, not SENT.
	var staleID string
	err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
UPDATE quotations
SET status = 'APPROVED', decision_source = 'STAFF', decided_by = $2, decided_at = NOW()
WHERE id = $1 AND status = 'SENT'
RETURNING id`, q1ID, deciderID).Scan(&staleID)
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows when attempting to approve superseded v1 quotation, got %v", err)
	}

	// Approve active v2 quotation.
	var approvedTotal int64
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
UPDATE quotations
SET status = 'APPROVED', decision_source = 'WHATSAPP_QUICK_REPLY', decided_by = $2, decided_at = NOW()
WHERE id = $1 AND status = 'SENT'
RETURNING total_minor`, q2ID, deciderID).Scan(&approvedTotal)
	}); err != nil {
		t.Fatalf("approve v2 quotation: %v", err)
	}
	if approvedTotal != 42000 {
		t.Fatalf("expected approved v2 total_minor=42000, got %d", approvedTotal)
	}

	// Verify final states of v1 and v2.
	var s1, s2 string
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT status FROM quotations WHERE id = $1`, q1ID).Scan(&s1); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT status FROM quotations WHERE id = $1`, q2ID).Scan(&s2)
	}); err != nil {
		t.Fatalf("verify quotation statuses: %v", err)
	}
	if s1 != "SUPERSEDED" || s2 != "APPROVED" {
		t.Fatalf("expected v1=SUPERSEDED, v2=APPROVED; got v1=%s, v2=%s", s1, s2)
	}
}

// -----------------------------------------------------------------------------
// Scenario 8: Payment recording (amount_minor integer) & duplicate idempotency_key prevention
// -----------------------------------------------------------------------------
func TestPGOps08_PaymentRecordingAndIdempotencyKeyConstraint(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "PAY", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Layla Saeed", "+971506667788", "layla@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Drones", "DRONES")
	woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "PAY")

	payID := testUUIDv7(t)
	actorID := testUUIDv7(t)
	idemKey := "pay-idem-" + testHexSuffix(t, 8)

	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO payments (id, work_order_id, amount_minor, currency_code, method, reference, idempotency_key, recorded_by)
VALUES ($1, $2, 42000, 'AED', 'CARD', 'POS-99102', $3, $4)`,
			payID, woID, idemKey, actorID)
	}); err != nil {
		t.Fatalf("insert payment: %v", err)
	}

	// Duplicate idempotency_key MUST fail UNIQUE constraint.
	dupErr := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO payments (id, work_order_id, amount_minor, currency_code, method, reference, idempotency_key, recorded_by)
VALUES ($1, $2, 42000, 'AED', 'CARD', 'POS-99102-DUP', $3, $4)`,
			testUUIDv7(t), woID, idemKey, actorID)
	})
	if dupErr == nil {
		t.Fatal("expected UNIQUE constraint error for duplicate payments.idempotency_key")
	}

	var count int
	var sumMinor int64
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT COUNT(*), COALESCE(SUM(amount_minor), 0)
FROM payments
WHERE work_order_id = $1`, woID).Scan(&count, &sumMinor)
	}); err != nil {
		t.Fatalf("sum payments: %v", err)
	}
	if count != 1 || sumMinor != 42000 {
		t.Fatalf("expected 1 payment totaling 42000 minor units, got count=%d sum=%d", count, sumMinor)
	}
}

// -----------------------------------------------------------------------------
// Scenario 9: Handover & final closure persistence
// -----------------------------------------------------------------------------
func TestPGOps09_HandoverAndFinalClosurePersistence(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "HND", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Tariq Rashid", "+971507778899", "tariq@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Monitors", "MONITORS")
	woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "HND")

	handoverID := testUUIDv7(t)
	staffID := testUUIDv7(t)

	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
INSERT INTO handovers (id, work_order_id, handover_type, recipient_name, customer_acknowledged, notes, handed_over_by)
VALUES ($1, $2, 'DELIVERED', 'Tariq Rashid', TRUE, 'Verified power-on and touch screen', $3)`,
			handoverID, woID, staffID); err != nil {
			return err
		}
		return tx.Exec(ctx, `
UPDATE work_orders
SET status = 'CLOSED', payment_status = 'PAID', version = version + 1, updated_at = NOW()
WHERE id = $1`, woID)
	}); err != nil {
		t.Fatalf("persist handover and closure: %v", err)
	}

	var hType, recipient, woStatus, payStatus string
	var ack bool
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT h.handover_type, h.recipient_name, h.customer_acknowledged, w.status, w.payment_status
FROM handovers h
JOIN work_orders w ON w.id = h.work_order_id
WHERE h.id = $1`, handoverID).Scan(&hType, &recipient, &ack, &woStatus, &payStatus)
	}); err != nil {
		t.Fatalf("query handover + closed work order: %v", err)
	}
	if hType != "DELIVERED" || recipient != "Tariq Rashid" || !ack || woStatus != "CLOSED" || payStatus != "PAID" {
		t.Fatalf("unexpected handover/closure state: type=%s recipient=%q ack=%v status=%s pay=%s", hType, recipient, ack, woStatus, payStatus)
	}
}

// -----------------------------------------------------------------------------
// Scenario 10: Media asset metadata persistence (provider_asset_id, zero temporary URLs)
// -----------------------------------------------------------------------------
func TestPGOps10_MediaAssetMetadataPersistenceNoTempURLs(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "MED", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Huda Saleh", "+971508889900", "huda@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Printers", "PRINTERS")
	woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "MED")

	assetID := testUUIDv7(t)
	uploaderID := testUUIDv7(t)

	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO media_assets (
    id, work_order_id, entity_type, provider, provider_asset_id,
    public_id, resource_type, mime_type, bytes_size, is_public, uploaded_by
) VALUES (
    $1, $2, 'WORK_ORDER_INTAKE', 'CLOUDINARY', 'cld_asset_9876543210',
    'tevvit/org/wo/intake_front_01', 'IMAGE', 'image/webp', 248320, FALSE, $3
)`, assetID, woID, uploaderID)
	}); err != nil {
		t.Fatalf("insert media_asset: %v", err)
	}

	var provider, providerAssetID, publicID, mime string
	var bytesSize int64
	var isPublic bool
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT provider, provider_asset_id, public_id, mime_type, bytes_size, is_public
FROM media_assets
WHERE id = $1`, assetID).Scan(&provider, &providerAssetID, &publicID, &mime, &bytesSize, &isPublic)
	}); err != nil {
		t.Fatalf("query media_asset: %v", err)
	}
	if provider != "CLOUDINARY" || providerAssetID != "cld_asset_9876543210" || strings.Contains(publicID, "http") || mime != "image/webp" || bytesSize != 248320 || isPublic {
		t.Fatalf("unexpected media_asset metadata: provider=%s asset=%s public_id=%s mime=%s bytes=%d public=%v",
			provider, providerAssetID, publicID, mime, bytesSize, isPublic)
	}

	// Verify schema-level invariant: media_assets must NEVER have any *url* column.
	var urlColCount int
	if err := db.QueryRowContext(context.Background(), `
SELECT COUNT(*)
FROM information_schema.columns
WHERE table_schema = $1 AND table_name = 'media_assets' AND column_name ILIKE '%url%'`,
		org.SchemaName).Scan(&urlColCount); err != nil {
		t.Fatalf("inspect media_assets columns: %v", err)
	}
	if urlColCount != 0 {
		t.Fatalf("expected 0 URL columns on media_assets, found %d", urlColCount)
	}
}

// -----------------------------------------------------------------------------
// Scenario 11: Tracking token SHA-256 hash persistence & revocation
// -----------------------------------------------------------------------------
func TestPGOps11_TrackingTokenHashPersistenceAndRevocation(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "TRK", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Rami Khoury", "+971509990011", "rami@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Routers", "ROUTERS")
	woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "TRK")

	rawToken := "trk_live_" + testHexSuffix(t, 16)
	sum := sha256.Sum256([]byte(rawToken))
	tokenHash := hex.EncodeToString(sum[:])

	tokenID := testUUIDv7(t)
	actorID := testUUIDv7(t)
	expiresAt := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Microsecond)

	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO tracking_tokens (id, work_order_id, token_hash, expires_at, created_by)
VALUES ($1, $2, $3, $4, $5)`, tokenID, woID, tokenHash, expiresAt, actorID)
	}); err != nil {
		t.Fatalf("insert tracking_token: %v", err)
	}

	// Active lookup by SHA-256 hash succeeds.
	var foundWO string
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT work_order_id
FROM tracking_tokens
WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW())`,
			tokenHash).Scan(&foundWO)
	}); err != nil {
		t.Fatalf("lookup active tracking_token: %v", err)
	}
	if foundWO != woID {
		t.Fatalf("expected work_order_id=%s, got %s", woID, foundWO)
	}

	// Revoke token and verify active lookup returns sql.ErrNoRows.
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `UPDATE tracking_tokens SET revoked_at = NOW() WHERE id = $1`, tokenID)
	}); err != nil {
		t.Fatalf("revoke tracking_token: %v", err)
	}

	err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT work_order_id
FROM tracking_tokens
WHERE token_hash = $1 AND revoked_at IS NULL`, tokenHash).Scan(&foundWO)
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows after tracking_token revocation, got %v", err)
	}
}

// -----------------------------------------------------------------------------
// Scenario 12: Notification outbox durable persistence & idempotency
// -----------------------------------------------------------------------------
func TestPGOps12_NotificationOutboxPersistenceAndIdempotency(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "NTF", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Samir Patel", "+971521112233", "samir@example.com", true)
	catID := opsInsertCategory(t, ctx, starter, "Speakers", "SPEAKERS")
	woID, refID := opsInsertWorkOrder(t, ctx, starter, custID, catID, "NTF")

	outboxID := testUUIDv7(t)
	idemKey := fmt.Sprintf("wa:quotation_sent:%s:v1", woID)
	payload := fmt.Sprintf(`{"reference_id":%q,"amount_text":"AED 420.00"}`, refID)

	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO notification_outbox (
    id, event_type, channel, work_order_id, recipient_e164, payload_json, status, idempotency_key
) VALUES ($1, 'QUOTATION_SENT', 'WHATSAPP', $2, '+971521112233', $3::jsonb, 'PENDING', $4)`,
			outboxID, woID, payload, idemKey)
	}); err != nil {
		t.Fatalf("insert notification_outbox: %v", err)
	}

	// Duplicate idempotency_key MUST fail UNIQUE constraint.
	dupErr := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
INSERT INTO notification_outbox (
    id, event_type, channel, work_order_id, recipient_e164, payload_json, status, idempotency_key
) VALUES ($1, 'QUOTATION_SENT', 'WHATSAPP', $2, '+971521112233', $3::jsonb, 'PENDING', $4)`,
			testUUIDv7(t), woID, payload, idemKey)
	})
	if dupErr == nil {
		t.Fatal("expected UNIQUE constraint error for duplicate notification_outbox.idempotency_key")
	}

	var gotStatus, gotPayload string
	var attempts int
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
SELECT status, payload_json::text, attempt_count
FROM notification_outbox
WHERE idempotency_key = $1`, idemKey).Scan(&gotStatus, &gotPayload, &attempts)
	}); err != nil {
		t.Fatalf("query notification_outbox: %v", err)
	}
	if gotStatus != "PENDING" || attempts != 0 || !strings.Contains(gotPayload, "AED 420.00") {
		t.Fatalf("unexpected notification_outbox row: status=%s attempts=%d payload=%s", gotStatus, attempts, gotPayload)
	}
}

// -----------------------------------------------------------------------------
// Scenario 13: Subscription entitlement check against platform.subscription_agreements
// -----------------------------------------------------------------------------
func TestPGOps13_SubscriptionEntitlementCheck(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "SUB", nil)
	bg := context.Background()

	// Registered after provisionTestOrg so LIFO cleanup deletes subscription_agreements before organizations.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = db.ExecContext(ctx, `DELETE FROM platform.subscription_agreements WHERE organization_id = $1`, org.ID)
	})

	subV1 := testUUIDv7(t)
	if _, err := db.ExecContext(bg, `
INSERT INTO platform.subscription_agreements (
    id, organization_id, version, status, recurring_price_minor, setup_fee_minor,
    currency_code, billing_interval, max_staff_users, max_branches,
    max_storage_mb, max_whatsapp_messages_monthly, current_period_end
) VALUES (
    $1, $2, 1, 'ACTIVE', 49900, 10000,
    'AED', 'MONTHLY', 12, 2,
    4096, 500, NOW() + INTERVAL '30 days'
)`, subV1, org.ID); err != nil {
		t.Fatalf("insert subscription_agreement v1: %v", err)
	}

	var status, currency string
	var maxStaff, maxWA int
	var priceMinor int64
	if err := db.QueryRowContext(bg, `
SELECT status, currency_code, max_staff_users, max_whatsapp_messages_monthly, recurring_price_minor
FROM platform.subscription_agreements
WHERE organization_id = $1
ORDER BY version DESC
LIMIT 1`, org.ID).Scan(&status, &currency, &maxStaff, &maxWA, &priceMinor); err != nil {
		t.Fatalf("query active subscription_agreement: %v", err)
	}
	if status != "ACTIVE" || currency != "AED" || maxStaff != 12 || maxWA != 500 || priceMinor != 49900 {
		t.Fatalf("unexpected entitlement: status=%s currency=%s staff=%d wa=%d price=%d", status, currency, maxStaff, maxWA, priceMinor)
	}

	// Duplicate (organization_id, version) must fail UNIQUE constraint.
	if _, err := db.ExecContext(bg, `
INSERT INTO platform.subscription_agreements (
    id, organization_id, version, status, recurring_price_minor, currency_code, billing_interval
) VALUES ($1, $2, 1, 'ACTIVE', 49900, 'AED', 'MONTHLY')`, testUUIDv7(t), org.ID); err == nil {
		t.Fatal("expected UNIQUE constraint error for duplicate (organization_id, version)")
	}

	// Version 2 transitions to SUSPENDED; latest entitlement check reflects SUSPENDED.
	if _, err := db.ExecContext(bg, `
INSERT INTO platform.subscription_agreements (
    id, organization_id, version, status, recurring_price_minor, currency_code, billing_interval
) VALUES ($1, $2, 2, 'SUSPENDED', 49900, 'AED', 'MONTHLY')`, testUUIDv7(t), org.ID); err != nil {
		t.Fatalf("insert subscription_agreement v2: %v", err)
	}

	if err := db.QueryRowContext(bg, `
SELECT status
FROM platform.subscription_agreements
WHERE organization_id = $1
ORDER BY version DESC
LIMIT 1`, org.ID).Scan(&status); err != nil {
		t.Fatalf("query latest subscription_agreement: %v", err)
	}
	if status != "SUSPENDED" {
		t.Fatalf("expected latest subscription status SUSPENDED, got %s", status)
	}
}

// -----------------------------------------------------------------------------
// Scenario 14: Transaction rollback leaves zero partial rows across work_orders, quotations, payments
// -----------------------------------------------------------------------------
func TestPGOps14_TransactionRollbackZeroPartialRows(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "TRB", nil)
	ctx := tenantCtx(t, org)

	custID := opsInsertCustomer(t, ctx, starter, "Rollback User", "+971541110000", "rb@example.com", false)
	catID := opsInsertCategory(t, ctx, starter, "Rollback Cat", "RB_CAT")

	woID := testUUIDv7(t)
	qID := testUUIDv7(t)
	pID := testUUIDv7(t)
	actorID := testUUIDv7(t)
	sentinel := errors.New("intentional multi-table rollback")

	err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
INSERT INTO work_orders (
    id, reference_id, customer_id, category_id, item_name, reported_issue, created_by
) VALUES ($1, 'TRB-2026-999999', $2, $3, 'Laptop', 'No power', $4)`,
			woID, custID, catID, actorID); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO quotations (
    id, work_order_id, version, status, total_minor, currency_code, diagnosis, created_by
) VALUES ($1, $2, 1, 'APPROVED', 25000, 'AED', 'Power IC short', $3)`,
			qID, woID, actorID); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO payments (
    id, work_order_id, amount_minor, currency_code, method, idempotency_key, recorded_by
) VALUES ($1, $2, 25000, 'AED', 'CASH', $3, $4)`,
			pID, woID, "rb-idem-"+testHexSuffix(t, 6), actorID); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel rollback error, got %v", err)
	}

	var woCount, qCount, pCount int
	if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM work_orders WHERE id = $1`, woID).Scan(&woCount); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM quotations WHERE id = $1`, qID).Scan(&qCount); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE id = $1`, pID).Scan(&pCount)
	}); err != nil {
		t.Fatalf("verify rollback counts: %v", err)
	}
	if woCount != 0 || qCount != 0 || pCount != 0 {
		t.Fatalf("expected 0 partial rows after rollback, got work_orders=%d quotations=%d payments=%d", woCount, qCount, pCount)
	}
}

// -----------------------------------------------------------------------------
// Scenario 15: Application restart persistence (close pool #1 completely, reopen pool #2)
// -----------------------------------------------------------------------------
func TestPGOps15_ApplicationRestartPersistence(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv(testDatabaseURLEnv))
	if dsn == "" {
		t.Fatalf("%s is not set; export %s before running -tags=integration tests", testDatabaseURLEnv, testDatabaseURLEnv)
	}

	bg := context.Background()

	// Pool #1: simulate initial application boot.
	db1, err := tenant.OpenPostgresPool(bg, dsn)
	if err != nil {
		t.Fatalf("open pool #1: %v", err)
	}
	starter1, err := tenant.NewSQLTxStarter(db1)
	if err != nil {
		_ = db1.Close()
		t.Fatalf("create starter #1: %v", err)
	}
	ensureRolesAndPlatformBaseline(t, db1, starter1)

	schemaName, err := tenant.GenerateSchemaName()
	if err != nil {
		_ = db1.Close()
		t.Fatalf("GenerateSchemaName: %v", err)
	}
	org := testOrg{
		ID:         testUUIDv7(t),
		Slug:       "restart-" + testHexSuffix(t, 6),
		SchemaName: schemaName,
	}
	if _, err := db1.ExecContext(bg, `
INSERT INTO platform.organizations (id, slug, schema_name, business_name, ref_prefix)
VALUES ($1, $2, $3, $4, 'RST')`, org.ID, org.Slug, org.SchemaName, "Restart Shop "+org.Slug); err != nil {
		_ = db1.Close()
		t.Fatalf("insert restart org: %v", err)
	}

	prov, err := tenant.NewProvisioner(starter1, tenant.ProvisionerConfig{Logger: discardLogger()})
	if err != nil {
		_ = db1.Close()
		t.Fatalf("NewProvisioner: %v", err)
	}
	if _, err := prov.Provision(bg, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	}); err != nil {
		_ = db1.Close()
		t.Fatalf("Provision restart org: %v", err)
	}

	ctx := tenantCtx(t, org)
	actorID := testUUIDv7(t)
	custID := opsInsertCustomer(t, ctx, starter1, "Restart Persistent Customer", "+971561234567", "restart@example.com", true)
	catID := opsInsertCategory(t, ctx, starter1, "Restart Laptops", "RST_LAPTOP")
	woID, refID := opsInsertWorkOrder(t, ctx, starter1, custID, catID, "RST")

	inspID := testUUIDv7(t)
	qID := testUUIDv7(t)
	payID := testUUIDv7(t)
	handoverID := testUUIDv7(t)
	assetID := testUUIDv7(t)
	tokenID := testUUIDv7(t)
	outboxID := testUUIDv7(t)
	restartSum := sha256.Sum256([]byte("restart-token-" + woID))
	tokenHash := hex.EncodeToString(restartSum[:])

	if err := tenant.WithTenantTx(ctx, starter1, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
INSERT INTO inspections (id, work_order_id, physical_condition, findings, repair_feasible, recorded_by)
VALUES ($1, $2, 'Good', 'Battery degraded', TRUE, $3)`, inspID, woID, actorID); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO quotations (id, work_order_id, version, status, total_minor, service_charge_minor, parts_charge_minor, currency_code, diagnosis, created_by)
VALUES ($1, $2, 1, 'APPROVED', 35000, 10000, 25000, 'AED', 'Battery replacement', $3)`, qID, woID, actorID); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO payments (id, work_order_id, amount_minor, currency_code, method, idempotency_key, recorded_by)
VALUES ($1, $2, 35000, 'AED', 'CARD', $3, $4)`, payID, woID, "rst-pay-"+testHexSuffix(t, 6), actorID); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO handovers (id, work_order_id, handover_type, recipient_name, customer_acknowledged, handed_over_by)
VALUES ($1, $2, 'DELIVERED', 'Restart Persistent Customer', TRUE, $3)`, handoverID, woID, actorID); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO media_assets (id, work_order_id, entity_type, provider, provider_asset_id, public_id, resource_type, mime_type, bytes_size, uploaded_by)
VALUES ($1, $2, 'HANDOVER', 'S3', 's3_obj_rst_01', 'tenants/rst/handover_01.jpg', 'IMAGE', 'image/jpeg', 123456, $3)`, assetID, woID, actorID); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO tracking_tokens (id, work_order_id, token_hash, created_by)
VALUES ($1, $2, $3, $4)`, tokenID, woID, tokenHash, actorID); err != nil {
			return err
		}
		return tx.Exec(ctx, `
INSERT INTO notification_outbox (id, event_type, channel, work_order_id, recipient_e164, payload_json, status, idempotency_key)
VALUES ($1, 'READY_FOR_COLLECTION', 'WHATSAPP', $2, '+971561234567', '{"status":"READY"}'::jsonb, 'SENT', $3)`,
			outboxID, woID, "rst-wa-"+testHexSuffix(t, 6))
	}); err != nil {
		_ = db1.Close()
		t.Fatalf("seed full operational lifecycle on pool #1: %v", err)
	}

	// Simulate full application shutdown by closing pool #1 completely.
	if err := db1.Close(); err != nil {
		t.Fatalf("close pool #1: %v", err)
	}
	if err := db1.PingContext(bg); err == nil {
		t.Fatal("expected pool #1 PingContext to fail after Close()")
	}

	// Pool #2: simulate fresh application startup with brand-new *sql.DB pool.
	db2, err := tenant.OpenPostgresPool(bg, dsn)
	if err != nil {
		t.Fatalf("open pool #2: %v", err)
	}
	t.Cleanup(func() {
		_ = db2.Close()
	})
	registerOrgCleanup(t, db2, org.ID, org.SchemaName)

	starter2, err := tenant.NewSQLTxStarter(db2)
	if err != nil {
		t.Fatalf("create starter #2: %v", err)
	}

	// Verify all persisted operational & financial records survived the restart.
	var gotRef string
	var gotQuoteMinor, gotPayMinor int64
	var inspCnt, hndCnt, assetCnt, tokCnt, outboxCnt int
	if err := tenant.WithTenantTx(ctx, starter2, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT reference_id FROM work_orders WHERE id = $1`, woID).Scan(&gotRef); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT total_minor FROM quotations WHERE id = $1`, qID).Scan(&gotQuoteMinor); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT amount_minor FROM payments WHERE id = $1`, payID).Scan(&gotPayMinor); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM inspections WHERE id = $1`, inspID).Scan(&inspCnt); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM handovers WHERE id = $1`, handoverID).Scan(&hndCnt); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM media_assets WHERE id = $1`, assetID).Scan(&assetCnt); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM tracking_tokens WHERE id = $1`, tokenID).Scan(&tokCnt); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT COUNT(*) FROM notification_outbox WHERE id = $1`, outboxID).Scan(&outboxCnt)
	}); err != nil {
		t.Fatalf("verify persistence on pool #2: %v", err)
	}

	if gotRef != refID || gotQuoteMinor != 35000 || gotPayMinor != 35000 ||
		inspCnt != 1 || hndCnt != 1 || assetCnt != 1 || tokCnt != 1 || outboxCnt != 1 {
		t.Fatalf("restart persistence mismatch: ref=%q quote=%d pay=%d counts=(insp:%d hnd:%d asset:%d tok:%d outbox:%d)",
			gotRef, gotQuoteMinor, gotPayMinor, inspCnt, hndCnt, assetCnt, tokCnt, outboxCnt)
	}
}

// -----------------------------------------------------------------------------
// Scenario 16: Cross-tenant isolation across EVERY business entity
// -----------------------------------------------------------------------------
func TestPGOps16_CrossTenantIsolationEveryBusinessEntity(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	orgA, _ := provisionTestOrg(t, db, starter, "XTA", nil)
	orgB, _ := provisionTestOrg(t, db, starter, "XTB", nil)

	ctxA := tenantCtx(t, orgA)
	ctxB := tenantCtx(t, orgB)

	actorA := testUUIDv7(t)
	custA := opsInsertCustomer(t, ctxA, starter, "Secret Tenant A Customer", "+971580001111", "secret-a@example.com", true)
	catA := opsInsertCategory(t, ctxA, starter, "Tenant A Exclusive Category", "EXCLUSIVE_A")
	woA, _ := opsInsertWorkOrder(t, ctxA, starter, custA, catA, "XTA")

	inspA := testUUIDv7(t)
	qA := testUUIDv7(t)
	payA := testUUIDv7(t)
	hndA := testUUIDv7(t)
	assetA := testUUIDv7(t)
	tokA := testUUIDv7(t)
	outboxA := testUUIDv7(t)

	if err := tenant.WithTenantTx(ctxA, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
INSERT INTO inspections (id, work_order_id, physical_condition, findings, repair_feasible, recorded_by)
VALUES ($1, $2, 'Intact', 'Tenant A findings', TRUE, $3)`, inspA, woA, actorA); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO quotations (id, work_order_id, version, status, total_minor, currency_code, diagnosis, created_by)
VALUES ($1, $2, 1, 'SENT', 99000, 'AED', 'Tenant A diagnosis', $3)`, qA, woA, actorA); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO payments (id, work_order_id, amount_minor, currency_code, method, idempotency_key, recorded_by)
VALUES ($1, $2, 99000, 'AED', 'BANK_TRANSFER', $3, $4)`, payA, woA, "xta-pay-"+testHexSuffix(t, 6), actorA); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO handovers (id, work_order_id, handover_type, recipient_name, customer_acknowledged, handed_over_by)
VALUES ($1, $2, 'DELIVERED', 'Secret Recipient A', TRUE, $3)`, hndA, woA, actorA); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO media_assets (id, work_order_id, entity_type, provider, provider_asset_id, public_id, resource_type, mime_type, bytes_size, uploaded_by)
VALUES ($1, $2, 'INSPECTION', 'CLOUDINARY', 'cld_xta_001', 'tenants/xta/insp_01', 'IMAGE', 'image/png', 54321, $3)`, assetA, woA, actorA); err != nil {
			return err
		}
		if err := tx.Exec(ctx, `
INSERT INTO tracking_tokens (id, work_order_id, token_hash, created_by)
VALUES ($1, $2, $3, $4)`, tokA, woA, "hash-xta-"+testHexSuffix(t, 12), actorA); err != nil {
			return err
		}
		return tx.Exec(ctx, `
INSERT INTO notification_outbox (id, event_type, channel, work_order_id, recipient_e164, payload_json, status, idempotency_key)
VALUES ($1, 'QUOTATION_SENT', 'WHATSAPP', $2, '+971580001111', '{"tenant":"A"}'::jsonb, 'PENDING', $3)`,
			outboxA, woA, "xta-outbox-"+testHexSuffix(t, 6))
	}); err != nil {
		t.Fatalf("seed Tenant A entities: %v", err)
	}

	// Tenant B queries for EVERY Tenant A entity ID MUST return 0 rows!
	checks := []struct {
		entity string
		query  string
		id     string
	}{
		{"customers", `SELECT COUNT(*) FROM customers WHERE id = $1`, custA},
		{"service_categories", `SELECT COUNT(*) FROM service_categories WHERE id = $1`, catA},
		{"work_orders", `SELECT COUNT(*) FROM work_orders WHERE id = $1`, woA},
		{"inspections", `SELECT COUNT(*) FROM inspections WHERE id = $1`, inspA},
		{"quotations", `SELECT COUNT(*) FROM quotations WHERE id = $1`, qA},
		{"payments", `SELECT COUNT(*) FROM payments WHERE id = $1`, payA},
		{"handovers", `SELECT COUNT(*) FROM handovers WHERE id = $1`, hndA},
		{"media_assets", `SELECT COUNT(*) FROM media_assets WHERE id = $1`, assetA},
		{"tracking_tokens", `SELECT COUNT(*) FROM tracking_tokens WHERE id = $1`, tokA},
		{"notification_outbox", `SELECT COUNT(*) FROM notification_outbox WHERE id = $1`, outboxA},
	}

	if err := tenant.WithTenantTx(ctxB, starter, func(ctx context.Context, tx tenant.Tx) error {
		for _, chk := range checks {
			var count int
			if err := tx.QueryRow(ctx, chk.query, chk.id).Scan(&count); err != nil {
				return fmt.Errorf("tenant B query %s: %w", chk.entity, err)
			}
			if count != 0 {
				return fmt.Errorf("CROSS-TENANT LEAK: tenant B saw %d row(s) in %s for tenant A id=%s", count, chk.entity, chk.id)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("cross-tenant isolation check failed: %v", err)
	}
}

// -----------------------------------------------------------------------------
// Scenario 17: Operational schema migration 00003 verification & idempotency
// -----------------------------------------------------------------------------
func TestPGOps17_OperationalSchemaMigrationVerificationAndIdempotency(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	bg := context.Background()

	org, res := provisionTestOrg(t, db, starter, "M03", nil)
	if res.AppliedVersion < 3 {
		t.Fatalf("expected AppliedVersion >= 3 (including 00003_operational_workflow_tables.sql), got %d", res.AppliedVersion)
	}

	for _, tbl := range []string{"inspections", "handovers", "media_assets", "tracking_tokens", "notification_outbox"} {
		var exists bool
		if err := db.QueryRowContext(bg, `
SELECT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = $1 AND table_name = $2
)`, org.SchemaName, tbl).Scan(&exists); err != nil {
			t.Fatalf("check table %s.%s: %v", org.SchemaName, tbl, err)
		}
		if !exists {
			t.Fatalf("expected table %s.%s to exist after migration 00003", org.SchemaName, tbl)
		}
	}

	for _, col := range []string{"service_charge_minor", "parts_charge_minor", "discount_minor", "tax_minor", "notes", "decided_by"} {
		var exists bool
		if err := db.QueryRowContext(bg, `
SELECT EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_schema = $1 AND table_name = 'quotations' AND column_name = $2
)`, org.SchemaName, col).Scan(&exists); err != nil {
			t.Fatalf("check quotations.%s: %v", col, err)
		}
		if !exists {
			t.Fatalf("expected column %s.quotations.%s to exist after migration 00003", org.SchemaName, col)
		}
	}

	// Re-running provisioning must be 100% idempotent with 0 newly applied migrations.
	prov, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}
	rerun, err := prov.Provision(bg, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		t.Fatalf("idempotent re-provision failed: %v", err)
	}
	if rerun.MigrationsRun != 0 || rerun.AppliedVersion != res.AppliedVersion {
		t.Fatalf("expected 0 migrations on re-provision at v%d, got MigrationsRun=%d AppliedVersion=%d",
			res.AppliedVersion, rerun.MigrationsRun, rerun.AppliedVersion)
	}
}
