//go:build integration

package tests

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	billingapp "github.com/tevvit/tevvit-backend/internal/modules/billing/application"
	billingdomain "github.com/tevvit/tevvit-backend/internal/modules/billing/domain"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

func TestPGT506ManualBillingLedgerLifecycleAndIdempotency(t *testing.T) {
	env := setupPhaseBTestEnv(t, nil, false)
	adminID := env.seedPlatformAdmin("t506-"+env.runSuffix+"@tevvit.test", "AdminPass!T506")
	org := registerTestOrg(t, env.db, "T5B")
	repo, err := postgres.NewBillingRepo(env.db)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := billingapp.NewService(repo)
	if err != nil {
		t.Fatal(err)
	}

	issued, err := svc.IssueInvoice(env.ctx, billingapp.IssueInvoiceInput{OrganizationID: org.ID, Type: billingdomain.InvoiceManual, Currency: "AED", Lines: []billingdomain.InvoiceLine{{Description: "Verified setup work", Quantity: 1, UnitMinor: 1000}}, DueAt: timePtrT506(time.Now().UTC().Add(24 * time.Hour)), IdempotencyKey: "t506-invoice-" + org.ID, ActorID: adminID})
	if err != nil {
		t.Fatalf("issue invoice: %v", err)
	}
	if !strings.HasPrefix(issued.InvoiceNumber, "TVT-INV-") || issued.TotalMinor != 1000 || issued.BalanceDueMinor != 1000 {
		t.Fatalf("unexpected issued invoice: %+v", issued)
	}
	replayed, err := svc.IssueInvoice(env.ctx, billingapp.IssueInvoiceInput{OrganizationID: org.ID, Type: billingdomain.InvoiceManual, Currency: "AED", Lines: []billingdomain.InvoiceLine{{Description: "Verified setup work", Quantity: 1, UnitMinor: 1000}}, DueAt: issued.DueAt, IdempotencyKey: "t506-invoice-" + org.ID, ActorID: adminID})
	if err != nil || replayed.ID != issued.ID {
		t.Fatalf("invoice idempotent replay = %+v, %v", replayed, err)
	}
	_, err = svc.IssueInvoice(env.ctx, billingapp.IssueInvoiceInput{OrganizationID: org.ID, Type: billingdomain.InvoiceManual, Currency: "AED", Lines: []billingdomain.InvoiceLine{{Description: "Changed amount", Quantity: 1, UnitMinor: 2000}}, IdempotencyKey: "t506-invoice-" + org.ID, ActorID: adminID})
	if !errors.Is(err, billingdomain.ErrDuplicateRequest) {
		t.Fatalf("reused invoice key with different payload error = %v", err)
	}

	payment, partial, err := svc.RecordConfirmedPayment(env.ctx, billingdomain.ConfirmedPayment{OrganizationID: org.ID, InvoiceID: issued.ID, InvoiceCurrency: "AED", AllocatedInvoiceMinor: 250, OriginalPaymentCurrency: "AED", OriginalPaymentMinor: 250, SettlementCurrency: "AED", SettlementMinor: 250, PaymentMethodName: "Bank transfer", TransactionReference: "T506-REF-1-" + org.ID, VerifiedBy: adminID, IdempotencyKey: "t506-payment-1-" + org.ID})
	if err != nil {
		t.Fatalf("record first partial payment: %v", err)
	}
	if payment.ReceiptNumber == "" || partial.Status != billingdomain.InvoicePartiallyPaid || partial.BalanceDueMinor != 750 {
		t.Fatalf("partial allocation not applied atomically: payment=%+v invoice=%+v", payment, partial)
	}
	if _, replay, err := svc.RecordConfirmedPayment(env.ctx, billingdomain.ConfirmedPayment{OrganizationID: org.ID, InvoiceID: issued.ID, InvoiceCurrency: "AED", AllocatedInvoiceMinor: 250, OriginalPaymentCurrency: "AED", OriginalPaymentMinor: 250, SettlementCurrency: "AED", SettlementMinor: 250, PaymentMethodName: "Bank transfer", TransactionReference: "T506-REF-1-" + org.ID, VerifiedBy: adminID, IdempotencyKey: "t506-payment-1-" + org.ID}); err != nil || replay.BalanceDueMinor != 750 {
		t.Fatalf("payment idempotent replay invoice=%+v error=%v", replay, err)
	}

	before, err := svc.GetInvoice(env.ctx, org.ID, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.ReportPayment(env.ctx, billingdomain.PaymentSubmission{OrganizationID: org.ID, InvoiceID: issued.ID, ReportedAmountMinor: 500, ReportedCurrency: "AED", PaymentMethodName: "Bank transfer", TransactionReference: "T506-REPORTED-" + org.ID, SubmittedBy: adminID, IdempotencyKey: "t506-report-" + org.ID})
	if err != nil {
		t.Fatalf("report payment: %v", err)
	}
	afterReport, err := svc.GetInvoice(env.ctx, org.ID, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.BalanceDueMinor != afterReport.BalanceDueMinor || afterReport.Status != billingdomain.InvoicePartiallyPaid {
		t.Fatalf("payment report changed invoice: before=%+v after=%+v", before, afterReport)
	}

	_, paid, err := svc.RecordConfirmedPayment(env.ctx, billingdomain.ConfirmedPayment{OrganizationID: org.ID, InvoiceID: issued.ID, InvoiceCurrency: "AED", AllocatedInvoiceMinor: 750, OriginalPaymentCurrency: "AED", OriginalPaymentMinor: 750, SettlementCurrency: "AED", SettlementMinor: 750, PaymentMethodName: "Bank transfer", TransactionReference: "T506-REF-2-" + org.ID, VerifiedBy: adminID, IdempotencyKey: "t506-payment-2-" + org.ID})
	if err != nil || paid.Status != billingdomain.InvoicePaid || paid.BalanceDueMinor != 0 {
		t.Fatalf("settle remaining balance invoice=%+v err=%v", paid, err)
	}

	rows, err := svc.Summary(env.ctx, time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, row := range rows {
		if row.Currency == "AED" && row.InvoicedMinor >= 1000 && row.CollectedMinor >= 1000 {
			found = true
		}
	}
	if !found {
		t.Fatalf("currency-separated summary omitted issued/confirmed values: %+v", rows)
	}

	creditedInvoice, err := svc.IssueInvoice(env.ctx, billingapp.IssueInvoiceInput{OrganizationID: org.ID, Type: billingdomain.InvoiceManual, Currency: "AED", Lines: []billingdomain.InvoiceLine{{Description: "Test credit", Quantity: 1, UnitMinor: 500}}, IdempotencyKey: "t506-credit-invoice-" + org.ID, ActorID: adminID})
	if err != nil {
		t.Fatal(err)
	}
	_, credited, err := svc.CreditInvoice(env.ctx, billingdomain.CreditNote{OrganizationID: org.ID, InvoiceID: creditedInvoice.ID, Currency: "AED", AmountMinor: 500, Reason: "Integration test credit", CreatedBy: adminID, IdempotencyKey: "t506-credit-" + org.ID})
	if err != nil {
		t.Fatalf("create credit note: %v", err)
	}
	if credited.Status != billingdomain.InvoiceCredited || credited.PaidMinor != 0 {
		t.Fatalf("credited invoice misreported as payment: %+v", credited)
	}
	fxInvoice, err := svc.IssueInvoice(env.ctx, billingapp.IssueInvoiceInput{OrganizationID: org.ID, Type: billingdomain.InvoiceManual, Currency: "AED", Lines: []billingdomain.InvoiceLine{{Description: "Cross-currency test", Quantity: 1, UnitMinor: 1000}}, IdempotencyKey: "t506-fx-invoice-" + org.ID, ActorID: adminID})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.RecordConfirmedPayment(env.ctx, billingdomain.ConfirmedPayment{OrganizationID: org.ID, InvoiceID: fxInvoice.ID, InvoiceCurrency: "AED", AllocatedInvoiceMinor: 1000, OriginalPaymentCurrency: "INR", OriginalPaymentMinor: 200000, SettlementCurrency: "INR", SettlementMinor: 200000, ExchangeRateDisplay: "200.0", PaymentMethodName: "Bank transfer", TransactionReference: "T506-FX-" + org.ID, VerifiedBy: adminID, IdempotencyKey: "t506-fx-payment-" + org.ID})
	if err != nil {
		t.Fatalf("record explicit FX payment: %v", err)
	}
	fxRows, err := svc.Summary(env.ctx, time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var separateCurrency bool
	for _, row := range fxRows {
		if row.Currency == "INR" && row.CollectedMinor >= 200000 && row.InvoicedMinor == 0 {
			separateCurrency = true
		}
	}
	if !separateCurrency {
		t.Fatalf("settlement currency was not reported separately from invoice currency: %+v", fxRows)
	}
	concurrentInvoice, err := svc.IssueInvoice(env.ctx, billingapp.IssueInvoiceInput{OrganizationID: org.ID, Type: billingdomain.InvoiceManual, Currency: "AED", Lines: []billingdomain.InvoiceLine{{Description: "Concurrency key test", Quantity: 1, UnitMinor: 1000}}, IdempotencyKey: "t506-concurrent-invoice-" + org.ID, ActorID: adminID})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	type result struct {
		payment billingdomain.ConfirmedPayment
		invoice billingdomain.Invoice
		err     error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for n := 0; n < 2; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			p, i, e := svc.RecordConfirmedPayment(env.ctx, billingdomain.ConfirmedPayment{OrganizationID: org.ID, InvoiceID: concurrentInvoice.ID, InvoiceCurrency: "AED", AllocatedInvoiceMinor: 500, OriginalPaymentCurrency: "AED", OriginalPaymentMinor: 500, SettlementCurrency: "AED", SettlementMinor: 500, PaymentMethodName: "Transfer", TransactionReference: "T506-IDEMPOTENT-CONCURRENT-" + org.ID, VerifiedBy: adminID, IdempotencyKey: "t506-idempotent-concurrent-" + org.ID})
			results <- result{p, i, e}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var paymentID string
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent idempotent payment: %v", result.err)
		}
		if paymentID == "" {
			paymentID = result.payment.ID
		} else if paymentID != result.payment.ID {
			t.Fatalf("same idempotency key created payments %s and %s", paymentID, result.payment.ID)
		}
	}
	concurrentFinal, err := svc.GetInvoice(env.ctx, org.ID, concurrentInvoice.ID)
	if err != nil || concurrentFinal.PaidMinor != 500 || concurrentFinal.BalanceDueMinor != 500 {
		t.Fatalf("concurrent idempotent balance=%+v err=%v", concurrentFinal, err)
	}
	oversubInvoice, err := svc.IssueInvoice(env.ctx, billingapp.IssueInvoiceInput{OrganizationID: org.ID, Type: billingdomain.InvoiceManual, Currency: "AED", Lines: []billingdomain.InvoiceLine{{Description: "Allocation lock test", Quantity: 1, UnitMinor: 1000}}, IdempotencyKey: "t506-oversub-invoice-" + org.ID, ActorID: adminID})
	if err != nil {
		t.Fatal(err)
	}
	start2 := make(chan struct{})
	errs := make(chan error, 2)
	var wg2 sync.WaitGroup
	for n := 0; n < 2; n++ {
		n := n
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			<-start2
			_, _, e := svc.RecordConfirmedPayment(env.ctx, billingdomain.ConfirmedPayment{OrganizationID: org.ID, InvoiceID: oversubInvoice.ID, InvoiceCurrency: "AED", AllocatedInvoiceMinor: 700, OriginalPaymentCurrency: "AED", OriginalPaymentMinor: 700, SettlementCurrency: "AED", SettlementMinor: 700, PaymentMethodName: "Transfer", TransactionReference: fmt.Sprintf("T506-OVERSUB-%d-%s", n, org.ID), VerifiedBy: adminID, IdempotencyKey: fmt.Sprintf("t506-oversub-%d-%s", n, org.ID)})
			errs <- e
		}()
	}
	close(start2)
	wg2.Wait()
	close(errs)
	successes, insufficient := 0, 0
	for e := range errs {
		if e == nil {
			successes++
		} else if errors.Is(e, billingdomain.ErrInsufficientBalance) {
			insufficient++
		} else {
			t.Fatalf("unexpected concurrent allocation error: %v", e)
		}
	}
	lockedFinal, err := svc.GetInvoice(env.ctx, org.ID, oversubInvoice.ID)
	if err != nil || successes != 1 || insufficient != 1 || lockedFinal.PaidMinor != 700 || lockedFinal.BalanceDueMinor != 300 {
		t.Fatalf("concurrent over-allocation successes=%d insufficient=%d invoice=%+v err=%v", successes, insufficient, lockedFinal, err)
	}

	agreementID := testUUIDv7(t)
	if _, err := env.db.ExecContext(env.ctx, `INSERT INTO platform.subscription_agreements(id,organization_id,version,status,recurring_price_minor,setup_fee_minor,currency_code,billing_interval) VALUES($1,$2,1,'ACTIVE',2500,750,'AED','MONTHLY')`, agreementID, org.ID); err != nil {
		t.Fatal(err)
	}
	agreement := subdomain.SubscriptionAgreement{ID: agreementID, OrganizationID: org.ID, Version: 1, Status: subdomain.StatusActive, RecurringPriceMinor: 2500, SetupFeeMinor: 750, CurrencyCode: "AED"}
	setup1, err := svc.IssueSetupFee(env.ctx, agreement, nil, "t506-setup-1-"+org.ID, adminID)
	if err != nil {
		t.Fatalf("issue setup fee: %v", err)
	}
	setup2, err := svc.IssueSetupFee(env.ctx, agreement, nil, "t506-setup-2-"+org.ID, adminID)
	if err != nil || setup2.ID != setup1.ID {
		t.Fatalf("setup fee natural idempotency first=%s second=%s err=%v", setup1.ID, setup2.ID, err)
	}
	periodStart := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	periodEnd := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	recur1, err := svc.IssueRecurring(env.ctx, agreement, periodStart, periodEnd, time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), "t506-recurring-1-"+org.ID, adminID)
	if err != nil {
		t.Fatalf("issue recurring invoice: %v", err)
	}
	recur2, err := svc.IssueRecurring(env.ctx, agreement, periodStart, periodEnd, time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), "t506-recurring-2-"+org.ID, adminID)
	if err != nil || recur2.ID != recur1.ID {
		t.Fatalf("recurring natural idempotency first=%s second=%s err=%v", recur1.ID, recur2.ID, err)
	}

	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.saas_invoice_line_items SET description='mutated' WHERE invoice_id=$1`, issued.ID); err == nil {
		t.Fatal("immutable invoice line item update unexpectedly succeeded")
	}
}

func timePtrT506(t time.Time) *time.Time { return &t }
