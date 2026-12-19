//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

type orderDetail struct {
	Status        string `json:"status"`
	PaymentStatus string `json:"payment_status"`
	Agreed        struct {
		Minor int64 `json:"amount_minor"`
	} `json:"agreed_amount"`
	Paid struct {
		Minor int64 `json:"amount_minor"`
	} `json:"paid_amount"`
	Balance struct {
		Minor int64 `json:"amount_minor"`
	} `json:"balance_due"`
	Technician *struct {
		FullName string `json:"full_name"`
	} `json:"assigned_technician"`
	Quotations []struct {
		ID       string `json:"id"`
		Version  int    `json:"version"`
		Status   string `json:"status"`
		Subtotal struct {
			Minor int64 `json:"amount_minor"`
		} `json:"subtotal_amount"`
		Total struct {
			Minor int64 `json:"amount_minor"`
		} `json:"total_amount"`
		Lines []struct {
			Description string `json:"description"`
			LineTotal   struct {
				Minor int64 `json:"amount_minor"`
			} `json:"line_total"`
		} `json:"line_items"`
	} `json:"quotations"`
	Timeline []struct {
		To        string  `json:"to_status"`
		ActorName *string `json:"actor_name"`
		ActorType string  `json:"actor_type"`
	} `json:"timeline"`
}

func (s shopSession) detail(id string) (d orderDetail) {
	s.t.Helper()
	if err := json.Unmarshal(s.want(http.StatusOK, http.MethodGet, "/api/v1/work-orders/"+id, ""), &d); err != nil {
		s.t.Fatal(err)
	}
	return d
}

func (d orderDetail) steps() string {
	var out []string
	for _, e := range d.Timeline {
		out = append(out, e.To)
	}
	return strings.Join(out, " ")
}

func aedLine(text string, minor int64) string {
	return fmt.Sprintf(`{"description":%q,"quantity":1,"unit_price":{"amount_minor":%d,"currency":"AED"}}`, text, minor)
}

// One job from start to end: price, extra charge, payments and history must all agree, also after the
// server restarts.
func TestPGOrder_MoneyAndHistoryFromStartToEnd(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "wholejob")
	id, _ := shop.workOrder(shop.customer("Sara Ali", false))
	quote := func(body string) string {
		t.Helper()
		var q struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations", body), &q)
		return q.ID
	}
	decide := func(q, decision string) {
		t.Helper()
		if c, raw := shop.do(http.MethodPost, "/api/v1/quotations/"+q+"/responses", fmt.Sprintf(`{"decision":%q,"source":"MANUAL_STAFF"}`, decision)); c >= 300 {
			t.Fatalf("%s = %d %s", decision, c, raw)
		}
	}
	money := func(stage string, agreed, paid, balance int64, payment string) orderDetail {
		t.Helper()
		d := shop.detail(id)
		if d.Agreed.Minor != agreed || d.Paid.Minor != paid || d.Balance.Minor != balance || d.PaymentStatus != payment {
			t.Fatalf("%s: agreed %d paid %d balance %d %s, want %d %d %d %s", stage, d.Agreed.Minor, d.Paid.Minor, d.Balance.Minor, d.PaymentStatus, agreed, paid, balance, payment)
		}
		return d
	}

	// 200 service + 100 parts + 15 VAT - 15 discount = 300
	first := quote(`{"line_items":[` + aedLine("Service", 20000) + `,` + aedLine("Screen", 10000) + `],"tax_amount":{"amount_minor":1500,"currency":"AED"},"discount_amount":{"amount_minor":1500,"currency":"AED"}}`)
	d := money("price sent", 0, 0, 0, "UNPAID")
	if q := d.Quotations[0]; q.Subtotal.Minor != 30000 || q.Total.Minor != 30000 || len(q.Lines) != 2 || q.Lines[1].Description != "Screen" || q.Lines[1].LineTotal.Minor != 10000 {
		t.Fatalf("stored quotation = %+v", q)
	}
	decide(first, "APPROVE")
	money("approved", 30000, 0, 30000, "UNPAID")
	shop.pay(id, 10000, "CASH")
	money("deposit", 30000, 10000, 20000, "PARTIALLY_PAID")
	shop.pay(id, 20000, "CARD")
	money("paid in full", 30000, 30000, 0, "PAID")
	shop.step(id, "START_SERVICE")

	// Extra work of 50 while repairing. Until the customer agrees, the old price stands.
	extra := quote(`{"line_items":[` + aedLine("Service", 20000) + `,` + aedLine("Screen", 10000) + `,` + aedLine("Battery", 5000) + `],"tax_amount":{"amount_minor":1500,"currency":"AED"},"discount_amount":{"amount_minor":1500,"currency":"AED"}}`)
	money("extra asked", 30000, 30000, 0, "PAID")
	decide(extra, "APPROVE")
	d = money("extra approved", 35000, 30000, 5000, "PARTIALLY_PAID")
	if d.Quotations[0].Status != "SUPERSEDED" || d.Quotations[1].Status != "APPROVED" {
		t.Fatalf("only the newest price may be approved: %+v", d.Quotations)
	}
	shop.step(id, "START_SERVICE", "MARK_READY_FOR_COLLECTION")
	shop.pay(id, 5000, "CASH")
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/handover", `{"handover_type":"DELIVERED_REPAIRED","recipient_name":"Sara","customer_acknowledged":true}`)
	d = money("handed over", 35000, 35000, 0, "PAID")

	want := "RECEIVED UNDER_INSPECTION AWAITING_CUSTOMER_APPROVAL APPROVED_WAITING_FOR_SERVICE SERVICE_IN_PROGRESS AWAITING_CUSTOMER_APPROVAL APPROVED_WAITING_FOR_SERVICE SERVICE_IN_PROGRESS READY_FOR_COLLECTION DELIVERED"
	if d.steps() != want {
		t.Fatalf("timeline = %s\nwant       %s", d.steps(), want)
	}
	for i, e := range d.Timeline {
		if e.ActorName == nil || *e.ActorName == "" {
			t.Fatalf("timeline entry %d does not say who: %+v", i, e)
		}
	}
	// A fresh repository knows nothing from before, like the server after a restart.
	wo, err := postgres.NewWorkOrderRepo(env.rt.Starter, env.rt.Resolver.ResolveSchema).GetByID(env.ctx, shop.orgID, id)
	if err != nil || len(wo.History) != 10 {
		t.Fatalf("history after a restart = %d entries (%v)", len(wo.History), err)
	}
}

func TestPGOrder_DeclinedExtraKeepsTheAgreedPrice(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "declined")
	id := shop.approved(30000)
	shop.pay(id, 10000, "CASH")
	var q struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations", `{"line_items":[`+aedLine("Agreed", 30000)+`,`+aedLine("Battery", 5000)+`]}`), &q)
	if c, raw := shop.do(http.MethodPost, "/api/v1/quotations/"+q.ID+"/responses", `{"decision":"REJECT","source":"MANUAL_STAFF","reason":"too expensive"}`); c >= 300 {
		t.Fatalf("reject = %d %s", c, raw)
	}
	d := shop.detail(id)
	if d.Agreed.Minor != 30000 || d.Balance.Minor != 20000 || d.PaymentStatus != "PARTIALLY_PAID" || d.Quotations[0].Status != "APPROVED" || d.Quotations[1].Status != "REJECTED" {
		t.Fatalf("after declining the extra: %+v", d)
	}
	shop.step(id, "continue_agreed_price", "START_SERVICE")
	d = shop.detail(id)
	if d.Status != "SERVICE_IN_PROGRESS" || d.Agreed.Minor != 30000 || d.Balance.Minor != 20000 || d.PaymentStatus != "PARTIALLY_PAID" || d.Quotations[1].Status != "REJECTED" {
		t.Fatalf("after continuing at the agreed price: %+v", d)
	}
}

// The first answer counts. A second, different answer changes nothing.
func TestPGOrder_FirstAnswerCounts(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "firstanswer")
	for _, c := range []struct{ first, second, status string }{
		{"APPROVE", "REJECT", "APPROVED_WAITING_FOR_SERVICE"},
		{"REJECT", "APPROVE", "CUSTOMER_REJECTED"},
	} {
		id, _ := shop.workOrder(shop.customer("Sara", false))
		var q struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations", `{"line_items":[`+aedLine("Service", 30000)+`]}`), &q)
		answer := func(decision string) int {
			code, _ := shop.do(http.MethodPost, "/api/v1/quotations/"+q.ID+"/responses", `{"decision":"`+decision+`","source":"MANUAL_STAFF"}`)
			return code
		}
		if code := answer(c.first); code >= 300 {
			t.Fatalf("%s = %d", c.first, code)
		}
		before := shop.detail(id)
		if code := answer(c.second); code != http.StatusConflict {
			t.Fatalf("%s after %s = %d, want 409", c.second, c.first, code)
		}
		if d := shop.detail(id); d.Status != c.status || d.steps() != before.steps() || d.Agreed != before.Agreed {
			t.Fatalf("%s after %s changed the order: %+v", c.second, c.first, d)
		}
		if c.first == "REJECT" {
			// No price was ever agreed, so there is nothing to continue with.
			var v struct {
				Version int `json:"version"`
			}
			_ = json.Unmarshal(shop.want(http.StatusOK, http.MethodGet, "/api/v1/work-orders/"+id, ""), &v)
			shop.want(http.StatusConflict, http.MethodPost, "/api/v1/work-orders/"+id+"/transitions", fmt.Sprintf(`{"action":"continue_agreed_price","expected_version":%d}`, v.Version))
		}
	}
}

func TestPGNotifications_DismissFailed(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop, other := newShop(t, env, "dismiss"), newShop(t, env, "dismissother")
	failed := func(s shopSession) (n struct {
		Count int `json:"failed_count"`
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}) {
		t.Helper()
		_ = json.Unmarshal(s.want(http.StatusOK, http.MethodGet, "/api/v1/organization/notifications?status=FAILED", ""), &n)
		return n
	}
	for _, s := range []shopSession{shop, other} {
		for range 3 {
			s.workOrder(s.customer("Sara", true))
		}
		s.sql(`UPDATE %[1]s.notification_outbox SET status = 'DEAD_LETTER'`)
	}
	list := failed(shop)
	if list.Count != 3 {
		t.Fatalf("failed = %d", list.Count)
	}
	shop.want(http.StatusOK, http.MethodPost, "/api/v1/organization/notifications/"+list.Items[0].ID+"/dismiss", `{}`)
	if n := failed(shop).Count; n != 2 {
		t.Fatalf("after one dismissal = %d", n)
	}
	shop.want(http.StatusNotFound, http.MethodPost, "/api/v1/organization/notifications/"+list.Items[0].ID+"/dismiss", `{}`)
	shop.want(http.StatusNotFound, http.MethodPost, "/api/v1/organization/notifications/"+failed(other).Items[0].ID+"/dismiss", `{}`)
	shop.want(http.StatusOK, http.MethodPost, "/api/v1/organization/notifications/dismiss-failed", `{}`)
	if a, b := failed(shop).Count, failed(other).Count; a != 0 || b != 3 {
		t.Fatalf("after dismissing all: this shop %d, the other shop %d", a, b)
	}
}

// The customer's page shows the staff's note and how the price is made up, but nothing from the inspection.
func TestPGOrder_TrackingPageShowsPriceAndNote(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "trackprice")
	id, _ := shop.workOrder(shop.customer("Sara Ali", false))
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/inspections", `{"is_repairable":true,"findings":"SECRET-FINDING","notes":"SECRET-NOTE","estimated_amount":{"amount_minor":99900,"currency":"AED"}}`)
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations",
		`{"line_items":[`+aedLine("Service", 20000)+`,`+aedLine("Screen", 10000)+`],"tax_amount":{"amount_minor":1500,"currency":"AED"},"discount_amount":{"amount_minor":500,"currency":"AED"},"notes":"3 months warranty"}`)
	var link struct {
		TrackURL string `json:"track_url"`
	}
	_ = json.Unmarshal(shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/tracking-link", `{}`), &link)
	token := link.TrackURL[strings.LastIndex(link.TrackURL, "/")+1:]
	raw := string(shop.want(http.StatusOK, http.MethodGet, "/api/v1/public/track/"+token, ""))
	for _, want := range []string{
		`"notes":"3 months warranty"`,
		`"lines":[{"description":"Service","quantity":1,"total":{"amount_minor":20000,"currency":"AED"}},{"description":"Screen","quantity":1,"total":{"amount_minor":10000,"currency":"AED"}}]`,
		`"discount_amount":{"amount_minor":500,"currency":"AED"}`, `"tax_amount":{"amount_minor":1500,"currency":"AED"}`,
		`"total_amount":{"amount_minor":31000,"currency":"AED"}`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %s in %s", want, raw)
		}
	}
	if strings.Contains(raw, "SECRET") || strings.Contains(raw, "99900") {
		t.Fatalf("inspection details reached the customer: %s", raw)
	}
}
