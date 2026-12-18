//go:build integration

package tests

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/outbox"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// TestPGWhatsAppWebhook drives signed Meta callbacks through the real router and PostgreSQL.
func TestPGWhatsAppWebhook(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	org, _ := provisionTestOrg(t, db, starter, "WHK", nil)
	ctx := tenantCtx(t, org)
	if _, err := db.ExecContext(ctx, `UPDATE platform.organizations SET status = 'ACTIVE', provisioning_status = 'READY' WHERE id = $1`, org.ID); err != nil {
		t.Fatalf("activate org: %v", err)
	}

	const secret, phoneID = "webhook-app-secret", "555000111"
	rt, err := postgres.BuildAPIRuntime(db, postgres.RuntimeConfig{
		JWTSecret:      "pg-webhook-integration-secret-key-32-bytes-min",
		WhatsAppConfig: whatsapp.Config{AppSecret: secret, WebhookVerifyToken: "v", PhoneNumberID: phoneID},
	}, discardLogger())
	if err != nil {
		t.Fatalf("BuildAPIRuntime: %v", err)
	}
	send := func(value string) int {
		t.Helper()
		body := []byte(fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},%s}}]}]}`, phoneID, value))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/whatsapp", bytes.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", whatsapp.ComputeSignature256(body, secret))
		rec := httptest.NewRecorder()
		rt.Router.ServeHTTP(rec, req)
		return rec.Code
	}
	scan := func(query string, arg any, dest ...any) {
		t.Helper()
		if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
			return tx.QueryRow(ctx, query, arg).Scan(dest...)
		}); err != nil {
			t.Fatalf("query: %v", err)
		}
	}

	t.Run("delivery statuses are monotonic, and failure is retryable", func(t *testing.T) {
		orgID := org.ID
		newJob := func(msgID string) string {
			job, _, err := rt.Outbox.Enqueue(ctx, outbox.OutboxJob{
				OrganizationID: orgID, EventType: integrations.EventQuotationReady,
				Channel: integrations.ChannelWhatsAppCloudAPI, RecipientE164: "+971501112233", IdempotencyKey: msgID,
			})
			if err != nil {
				t.Fatalf("enqueue: %v", err)
			}
			if err := rt.Outbox.MarkSent(ctx, orgID, job.ID, msgID); err != nil {
				t.Fatalf("mark sent: %v", err)
			}
			return job.ID
		}
		status := func(msgID, st string) {
			t.Helper()
			if code := send(fmt.Sprintf(`"statuses":[{"id":%q,"status":%q,"timestamp":"%d","errors":[{"code":131026,"title":"Undeliverable"}]}]`, msgID, st, time.Now().Unix())); code != 200 {
				t.Fatalf("%s status code = %d", st, code)
			}
		}
		const q = `SELECT COALESCE(delivery_status, ''), status, COALESCE(last_error, '') FROM notification_outbox WHERE id = $1`
		var delivery, jobStatus, lastErr string

		readJob := newJob("wamid.read-" + orgID)
		for _, st := range []string{"read", "delivered", "sent", "read"} {
			status("wamid.read-"+orgID, st)
		}
		scan(q, readJob, &delivery, &jobStatus, &lastErr)
		if delivery != "READ" || jobStatus != "SENT" {
			t.Fatalf("delivery=%s status=%s, want READ/SENT", delivery, jobStatus)
		}

		failedID := "wamid.failed-" + orgID
		failedJob := newJob(failedID)
		status(failedID, "failed")
		scan(q, failedJob, &delivery, &jobStatus, &lastErr)
		if delivery != "FAILED" || jobStatus != "DEAD_LETTER" || lastErr == "" {
			t.Fatalf("delivery=%s status=%s err=%q", delivery, jobStatus, lastErr)
		}
		if _, err := rt.Outbox.RetryByID(ctx, orgID, failedJob, time.Now()); err != nil {
			t.Fatalf("retry: %v", err)
		}
		if err := rt.Outbox.MarkSent(ctx, orgID, failedJob, failedID+"-2"); err != nil {
			t.Fatalf("resend: %v", err)
		}
		status(failedID+"-2", "delivered")
		scan(q, failedJob, &delivery, &jobStatus, &lastErr)
		if delivery != "DELIVERED" || jobStatus != "SENT" {
			t.Fatalf("after retry delivery=%s status=%s", delivery, jobStatus)
		}
	})

	t.Run("button tap decides only for the right customer and version", func(t *testing.T) {
		custID := opsInsertCustomer(t, ctx, starter, "Faisal Noor", "+971505556677", "f@example.com", true)
		catID := opsInsertCategory(t, ctx, starter, "Cameras", "CAMERAS")
		woID, _ := opsInsertWorkOrder(t, ctx, starter, custID, catID, "WHK")
		quoteID := testUUIDv7(t)
		if err := tenant.WithTenantTx(ctx, starter, func(ctx context.Context, tx tenant.Tx) error {
			if err := tx.Exec(ctx, `UPDATE work_orders SET status = 'AWAITING_CUSTOMER_APPROVAL' WHERE id = $1`, woID); err != nil {
				return err
			}
			return tx.Exec(ctx, `
				INSERT INTO quotations (id, work_order_id, version, status, total_minor, currency_code, diagnosis, created_by)
				VALUES ($1, $2, 2, 'SENT', 45000, 'AED', 'Display', $3)`, quoteID, woID, testUUIDv7(t))
		}); err != nil {
			t.Fatalf("seed quotation: %v", err)
		}

		tap := func(msgID, from, action, orgID string, version int) {
			t.Helper()
			payload := fmt.Sprintf("%s:%s:%s:v%d", action, orgID, quoteID, version)
			if code := send(fmt.Sprintf(`"messages":[{"id":%q,"from":%q,"type":"button","button":{"payload":%q,"text":"x"}}]`, msgID, from, payload)); code != 200 {
				t.Fatalf("tap %s code = %d", msgID, code)
			}
		}
		assert := func(wantQ, wantWO, wantSource string) {
			t.Helper()
			var q, wo, source string
			scan(`SELECT q.status, w.status, COALESCE(q.decision_source, '') FROM quotations q JOIN work_orders w ON w.id = q.work_order_id WHERE q.id = $1`, quoteID, &q, &wo, &source)
			if q != wantQ || wo != wantWO || source != wantSource {
				t.Fatalf("got %s/%s/%s, want %s/%s/%s", q, wo, source, wantQ, wantWO, wantSource)
			}
		}

		tap("m1", "971500000000", "quote_approve", org.ID, 2)
		tap("m2", "971505556677", "quote_approve", org.ID, 1)
		tap("m3", "971505556677", "quote_approve", testUUIDv7(t), 2)
		tap("m4", "971505556677", "quote_approve", "not-a-uuid", 2)
		assert("SENT", "AWAITING_CUSTOMER_APPROVAL", "")

		tap("m5", "971505556677", "quote_approve", org.ID, 2)
		assert("APPROVED", "APPROVED_WAITING_FOR_SERVICE", "WHATSAPP_BUTTON")
		tap("m5", "971505556677", "quote_approve", org.ID, 2)
		tap("m6", "971505556677", "quote_decline", org.ID, 2)
		assert("APPROVED", "APPROVED_WAITING_FOR_SERVICE", "WHATSAPP_BUTTON")
	})
}
