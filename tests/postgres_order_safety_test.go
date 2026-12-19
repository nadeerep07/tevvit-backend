//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

// keyed sends a request with an Idempotency-Key.
func (s shopSession) keyed(key, path, body string) (int, string) {
	req, _ := http.NewRequest(http.MethodPost, s.env.server.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := s.env.client.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// together runs all functions at the same moment.
func together(fns ...func()) {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	for _, fn := range fns {
		ready.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			fn()
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
}

func idOf(raw string) string {
	var v struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(raw), &v)
	return v.ID
}

// The customer answers, staff send another price and someone records a payment, all at once.
// Whatever happens first, order, prices and money must agree afterwards.
func TestPGOrderSafety_EverythingAtOnce(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "atonce")
	cust := shop.customer("Sara Ali", true)
	approvedFirst, repricedFirst := 0, 0
	for i := range 15 {
		id, _ := shop.workOrder(cust)
		price := func(minor int64) string { return `{"line_items":[` + aedLine("Service", minor) + `]}` }
		_, raw := shop.keyed(fmt.Sprint("q", i), "/api/v1/work-orders/"+id+"/quotations", price(10000))
		q := idOf(raw)
		var answer, reprice int
		var pay [2]int
		var payRaw [2]string
		together(
			func() {
				answer, _ = shop.keyed(fmt.Sprint("a", i), "/api/v1/quotations/"+q+"/responses", `{"decision":"APPROVE","source":"MANUAL_STAFF"}`)
			},
			func() {
				reprice, _ = shop.keyed(fmt.Sprint("r", i), "/api/v1/work-orders/"+id+"/quotations", price(20000))
			},
			func() {
				pay[0], payRaw[0] = shop.keyed(fmt.Sprint("p1", id), "/api/v1/work-orders/"+id+"/payments", `{"amount":{"amount_minor":4000,"currency":"AED"},"method":"CASH"}`)
			},
			func() {
				pay[1], payRaw[1] = shop.keyed(fmt.Sprint("p2", id), "/api/v1/work-orders/"+id+"/payments", `{"amount":{"amount_minor":6000,"currency":"AED"},"method":"CARD"}`)
			},
		)
		if pay[0] != http.StatusCreated || pay[1] != http.StatusCreated {
			t.Fatalf("a payment failed because of another action: %v %v", pay, payRaw)
		}
		if answer >= 500 || reprice != http.StatusCreated {
			t.Fatalf("answer %d, new price %d", answer, reprice)
		}
		d := shop.detail(id)
		if d.Status != "AWAITING_CUSTOMER_APPROVAL" || len(d.Quotations) != 2 || d.Quotations[1].Status != "SENT" || d.Paid.Minor != 10000 {
			t.Fatalf("order %d: %+v", i, d)
		}
		if answer < 300 {
			approvedFirst++
			if d.Quotations[0].Status != "APPROVED" || d.Agreed.Minor != 10000 || d.PaymentStatus != "PAID" {
				t.Fatalf("approved first, order %d: %+v", i, d)
			}
		} else {
			repricedFirst++
			if answer != http.StatusConflict || d.Quotations[0].Status != "SUPERSEDED" || d.Agreed.Minor != 0 {
				t.Fatalf("new price first, order %d (answer %d): %+v", i, answer, d)
			}
		}
	}
	t.Logf("approved first %d times, new price first %d times", approvedFirst, repricedFirst)

	// Two people press handover at once: one handover, and the order is delivered.
	id, _ := shop.workOrder(cust)
	q := idOf(string(shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations", `{"line_items":[`+aedLine("Service", 5000)+`]}`)))
	shop.keyed("ok"+id, "/api/v1/quotations/"+q+"/responses", `{"decision":"APPROVE","source":"MANUAL_STAFF"}`)
	shop.step(id, "START_SERVICE", "MARK_READY_FOR_COLLECTION")
	var codes [2]int
	hand := func(i int) func() {
		return func() {
			codes[i], _ = shop.do(http.MethodPost, "/api/v1/work-orders/"+id+"/handover", `{"handover_type":"DELIVERED_REPAIRED","recipient_name":"Sara","customer_acknowledged":true}`)
		}
	}
	together(hand(0), hand(1))
	if codes[0]+codes[1] != http.StatusCreated+http.StatusConflict || shop.detail(id).Status != "DELIVERED" {
		t.Fatalf("handover twice = %v, status %s", codes, shop.detail(id).Status)
	}
}

// A repeated request, at once or after a restart, must not create anything twice.
func TestPGOrderSafety_RepeatedRequests(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "repeat")
	cust := shop.customer("Sara Ali", true)
	first, _ := shop.workOrder(cust)
	var cats struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(shop.want(http.StatusOK, http.MethodGet, "/api/v1/organization/service-categories", ""), &cats)
	body := fmt.Sprintf(`{"customer_id":%q,"category_id":%q,"item_name":"Laptop","reported_issue":"No power"}`, cust, cats.Items[0].ID)
	ids := make([]string, 6)
	fns := make([]func(), len(ids))
	for i := range fns {
		fns[i] = func() {
			code, raw := shop.keyed("same-order", "/api/v1/work-orders", body)
			if code >= 300 {
				t.Errorf("create = %d %s", code, raw)
			}
			ids[i] = idOf(raw)
		}
	}
	together(fns...)
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("one request created several orders: %v", ids)
		}
	}
	if n := len(shop.messages("work_order_id=" + ids[0])); n != 1 {
		t.Fatalf("%d messages for one order", n)
	}
	// A new repository knows nothing from memory, like a server after a restart.
	again, err := postgres.NewWorkOrderRepo(env.rt.Starter, env.rt.Resolver.ResolveSchema).GetCreateIdempotency(env.ctx, shop.orgID, "same-order")
	if err != nil || again == nil || again.ID != ids[0] {
		t.Fatalf("forgotten after a restart: %v %v", again, err)
	}

	// Prices.
	path := "/api/v1/work-orders/" + first + "/quotations"
	price := `{"line_items":[` + aedLine("Service", 30000) + `],"expected_version":%d%s}`
	v := shop.version(first)
	_, a := shop.keyed("same-price", path, fmt.Sprintf(price, v, ""))
	code, b := shop.keyed("same-price", path, fmt.Sprintf(price, v, ""))
	if code != http.StatusCreated || idOf(a) == "" || idOf(a) != idOf(b) || len(shop.detail(first).Quotations) != 1 {
		t.Fatalf("repeated price = %d %s", code, b)
	}
	if code, raw := shop.keyed("old-screen", path, fmt.Sprintf(price, v, "")); code != http.StatusConflict || !strings.Contains(raw, "VERSION_CONFLICT") {
		t.Fatalf("price from an old screen = %d %s", code, raw)
	}
	before := len(shop.messages("work_order_id=" + first))
	shop.want(http.StatusCreated, http.MethodPost, path, fmt.Sprintf(price, shop.version(first), `,"skip_customer_message":true`))
	for _, m := range shop.messages("work_order_id=" + first) {
		if strings.Contains(m.Text, "quotation") {
			t.Fatalf("a message was created although staff chose none (before: %d): %+v", before, m)
		}
	}
	shop.want(http.StatusBadRequest, http.MethodPost, path, `{"line_items":[{"description":"x","quantity":9000000,"unit_price":{"amount_minor":9000000000000,"currency":"AED"}}]}`)

	// Payments: the same request is one payment; other details with the same key are refused.
	pay := func(minor int) (int, string) {
		return shop.keyed("same-pay", "/api/v1/work-orders/"+first+"/payments", fmt.Sprintf(`{"amount":{"amount_minor":%d,"currency":"AED"},"method":"CASH"}`, minor))
	}
	_, p1 := pay(5000)
	_, p2 := pay(5000)
	if idOf(p1) == "" || idOf(p1) != idOf(p2) || shop.detail(first).Paid.Minor != 5000 {
		t.Fatalf("repeated payment: %s %s", p1, p2)
	}
	if code, raw := pay(7000); code != http.StatusConflict || !strings.Contains(raw, "PAYMENT_ALREADY_RECORDED") {
		t.Fatalf("other amount with the same key = %d %s", code, raw)
	}
	if code, raw := shop.keyed("same-pay", "/api/v1/work-orders/"+ids[0]+"/payments", `{"amount":{"amount_minor":5000,"currency":"AED"},"method":"CASH"}`); code != http.StatusConflict {
		t.Fatalf("key of another order's payment = %d %s", code, raw)
	}

	// Cancelling closes the open price.
	if code, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+first+"/transitions", fmt.Sprintf(`{"action":"CANCEL","reason":"Customer left","expected_version":%d}`, shop.version(first))); code != http.StatusOK {
		t.Fatalf("cancel = %d %s", code, raw)
	}
	for _, q := range shop.detail(first).Quotations {
		if q.Status == "SENT" {
			t.Fatal("a cancelled order still has a price to approve")
		}
	}
}

// Waiting messages: a replaced price never goes out, and a message taken by a worker that died does.
func TestPGOrderSafety_WaitingMessages(t *testing.T) {
	env, _ := setupPhaseCTestEnvWith(t, "none", "mock", media.CloudinaryConfig{}, func(rc *postgres.RuntimeConfig) { rc.WhatsAppAutoSend = true })
	shop := newShop(t, env, "waiting")
	shop.want(http.StatusOK, http.MethodPut, "/api/v1/organization/message-settings", `{"settings":[{"event":"WORK_ORDER_RECEIVED","mode":"OFF"},{"event":"QUOTATION_READY","mode":"AUTO"}]}`)
	id, _ := shop.workOrder(shop.customer("Sara Ali", true))
	for _, minor := range []int64{10000, 20000} {
		shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations", `{"line_items":[`+aedLine("Service", minor)+`]}`)
	}
	claim := func(at time.Time) (amounts []string) {
		t.Helper()
		jobs, err := env.rt.Outbox.ClaimPending(env.ctx, at, 500)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if j.OrganizationID == shop.orgID {
				amounts = append(amounts, j.Payload["amount_formatted"])
			}
		}
		return amounts
	}
	now := time.Now().Add(time.Second)
	if got := claim(now); len(got) != 1 || got[0] != "AED 200.00" {
		t.Fatalf("messages to send = %v, want only the newest price", got)
	}
	if got := claim(now.Add(5 * time.Minute)); len(got) != 0 {
		t.Fatalf("a message being sent was taken twice: %v", got)
	}
	if got := claim(now.Add(16 * time.Minute)); len(got) != 1 {
		t.Fatalf("a message left by a stopped worker was lost: %v", got)
	}
	skipped := 0
	for _, m := range shop.messages("work_order_id=" + id) {
		if m.Status == "SKIPPED" {
			skipped++
		}
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want the older price", skipped)
	}
}
