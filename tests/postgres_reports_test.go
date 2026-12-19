//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type reportTotal struct {
	Amount struct {
		AmountMinor int64  `json:"amount_minor"`
		Currency    string `json:"currency"`
	} `json:"amount"`
	Payments int `json:"payments"`
}

type salesReport struct {
	Total    reportTotal `json:"total"`
	Today    reportTotal `json:"today"`
	Month    reportTotal `json:"this_month"`
	ByMethod []struct {
		Method string `json:"method"`
		reportTotal
	} `json:"by_method"`
	ByDay []struct {
		Date string `json:"date"`
		reportTotal
	} `json:"by_day"`
	Outstanding struct {
		Amount struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"amount"`
		Orders int `json:"orders"`
	} `json:"outstanding"`
	Other    int `json:"other_currency_payments"`
	Payments []struct {
		Date         string `json:"date"`
		Time         string `json:"time"`
		WorkOrderRef string `json:"work_order_ref"`
		CustomerName string `json:"customer_name"`
	} `json:"payments"`
}

type attentionReport struct {
	ActiveOrders int            `json:"active_orders"`
	Counts       map[string]int `json:"counts"`
	Items        []struct {
		WorkOrderID string  `json:"work_order_id"`
		Reason      string  `json:"reason"`
		Days        int     `json:"days"`
		PromisedOn  *string `json:"promised_on"`
		BalanceDue  struct {
			AmountMinor int64 `json:"amount_minor"`
		} `json:"balance_due"`
	} `json:"items"`
}

func (s shopSession) want(code int, method, path, body string) []byte {
	s.t.Helper()
	got, raw := s.do(method, path, body)
	if got != code {
		s.t.Fatalf("%s %s = %d, want %d (%s)", method, path, got, code, raw)
	}
	return raw
}

// sql runs a statement inside the shop's schema; %[1]s is the quoted schema name.
func (s shopSession) sql(query string, args ...any) {
	s.t.Helper()
	if _, err := s.env.db.ExecContext(s.env.ctx, fmt.Sprintf(query, schemaOf(s.t, s.env, s.orgID)), args...); err != nil {
		s.t.Fatalf("%s: %v", query, err)
	}
}

// approved creates an order with an agreed price, ready to be worked on.
func (s shopSession) approved(priceMinor int64) string {
	s.t.Helper()
	id, _ := s.workOrder(s.customer("Sara Ali", false))
	s.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations",
		fmt.Sprintf(`{"service_charge_minor":%d,"parts_charge_minor":0,"currency_code":"AED","diagnosis":"Replace screen","pre_agreed":true}`, priceMinor))
	return id
}

func (s shopSession) step(id string, actions ...string) {
	s.t.Helper()
	for _, a := range actions {
		s.want(http.StatusOK, http.MethodPost, "/api/v1/work-orders/"+id+"/transitions", fmt.Sprintf(`{"action":%q,"expected_version":%d}`, a, s.version(id)))
	}
}

func (s shopSession) pay(id string, minor int64, method string) {
	s.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, s.env.server.URL+"/api/v1/work-orders/"+id+"/payments",
		strings.NewReader(fmt.Sprintf(`{"amount_minor":%d,"currency":"AED","method":%q}`, minor, method)))
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", testUUIDv7(s.t))
	res, err := s.env.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		s.t.Fatalf("payment = %d", res.StatusCode)
	}
}

func (s shopSession) sales(query string) (r salesReport) {
	s.t.Helper()
	if err := json.Unmarshal(s.want(http.StatusOK, http.MethodGet, "/api/v1/organization/reports/sales"+query, ""), &r); err != nil {
		s.t.Fatal(err)
	}
	return r
}

func (s shopSession) attention() (r attentionReport) {
	s.t.Helper()
	if err := json.Unmarshal(s.want(http.StatusOK, http.MethodGet, "/api/v1/organization/reports/needs-attention", ""), &r); err != nil {
		s.t.Fatal(err)
	}
	return r
}

func TestPGReports_SalesCountsRealPayments(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "sales")
	other := newShop(t, env, "salesother")

	// A part-paid order counts what was received, and the rest is still owed.
	part := shop.approved(30000)
	shop.pay(part, 10000, "CASH")
	full := shop.approved(5000)
	shop.pay(full, 5000, "CARD")
	// Never approved and cancelled orders owe nothing.
	cancelled := shop.approved(99900)
	shop.want(http.StatusOK, http.MethodPost, "/api/v1/work-orders/"+cancelled+"/transitions", fmt.Sprintf(`{"action":"CANCEL","reason":"changed mind","expected_version":%d}`, shop.version(cancelled)))
	// Another shop's money never appears here.
	o := other.approved(70000)
	other.pay(o, 70000, "CASH")

	r := shop.sales("?include=payments")
	if r.Total.Amount.AmountMinor != 15000 || r.Total.Payments != 2 || r.Today != r.Total || r.Month != r.Total {
		t.Fatalf("totals = %+v today %+v month %+v", r.Total, r.Today, r.Month)
	}
	if len(r.ByMethod) != 2 || r.ByMethod[0].Method != "CASH" || r.ByMethod[0].Amount.AmountMinor != 10000 || r.ByMethod[1].Amount.AmountMinor != 5000 {
		t.Fatalf("by method = %+v", r.ByMethod)
	}
	if r.Outstanding.Orders != 1 || r.Outstanding.Amount.AmountMinor != 20000 {
		t.Fatalf("outstanding = %+v", r.Outstanding)
	}
	if len(r.Payments) != 2 || r.Payments[0].CustomerName != "Sara Ali" || r.Payments[0].WorkOrderRef == "" {
		t.Fatalf("payments = %+v", r.Payments)
	}

	// 21:30 UTC on 9 March is 01:30 on 10 March in Dubai.
	shop.sql(`UPDATE %[1]s.payments SET recorded_at = '2026-03-09T21:30:00Z' WHERE method = 'CASH'`)
	if r := shop.sales("?from=2026-03-09&to=2026-03-09"); r.Total.Payments != 0 {
		t.Fatalf("9 March = %+v, want nothing", r.Total)
	}
	r = shop.sales("?from=2026-03-10&to=2026-03-11&include=payments")
	if r.Total.Amount.AmountMinor != 10000 || len(r.ByDay) != 2 || r.ByDay[0].Date != "2026-03-10" || r.ByDay[0].Amount.AmountMinor != 10000 || r.ByDay[1].Payments != 0 {
		t.Fatalf("10 March = %+v %+v", r.Total, r.ByDay)
	}
	if r.Payments[0].Date != "2026-03-10" || r.Payments[0].Time != "01:30" {
		t.Fatalf("payment time = %+v", r.Payments[0])
	}

	// Another currency is reported as left out, never added.
	shop.sql(`UPDATE %[1]s.payments SET currency_code = 'USD' WHERE method = 'CASH'`)
	if r := shop.sales("?from=2026-03-10&to=2026-03-10"); r.Total.Payments != 0 || r.Other != 1 {
		t.Fatalf("other currency = %+v, left out %d", r.Total, r.Other)
	}
	shop.want(http.StatusBadRequest, http.MethodGet, "/api/v1/organization/reports/sales?from=2026-03-10&to=2026-03-01", "")
}

func TestPGReports_NeedsAttentionReasons(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "attention")

	late := shop.approved(1000)
	waiting, _ := shop.workOrder(shop.customer("Omar", false))
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+waiting+"/inspections", `{"repair_feasible":true,"physical_condition":"ok","findings":"screen"}`)
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+waiting+"/quotations", `{"service_charge_minor":15000,"parts_charge_minor":0,"currency_code":"AED","diagnosis":"Replace screen"}`)
	ready := shop.approved(2000)
	shop.step(ready, "START_SERVICE", "MARK_READY_FOR_COLLECTION")
	unpaid := shop.approved(3000)
	shop.pay(unpaid, 1000, "CASH")
	shop.step(unpaid, "START_SERVICE", "MARK_READY_FOR_COLLECTION")
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+unpaid+"/handover", `{"handover_type":"DELIVERED_REPAIRED","recipient_name":"Sara","customer_acknowledged":true}`)
	shop.workOrder(shop.customer("Fine", false))

	// Only the delivered order with money left needs attention today.
	r := shop.attention()
	if r.ActiveOrders != 4 || len(r.Items) != 1 || r.Items[0].WorkOrderID != unpaid || r.Items[0].Reason != "UNPAID" || r.Items[0].BalanceDue.AmountMinor != 2000 {
		t.Fatalf("first report = %+v", r)
	}

	shop.sql(`UPDATE %[1]s.work_orders SET promised_on = CURRENT_DATE - 5 WHERE id = $1`, late)
	shop.sql(`UPDATE %[1]s.quotations SET created_at = NOW() - INTERVAL '50 hours' WHERE work_order_id = $1 AND status = 'SENT'`, waiting)
	shop.sql(`UPDATE %[1]s.work_orders SET status_changed_at = NOW() - INTERVAL '100 hours' WHERE id = $1`, ready)
	// A payment does not restart the waiting time.
	shop.pay(ready, 500, "CASH")

	r = shop.attention()
	want := []struct{ id, reason string }{{late, "LATE"}, {waiting, "QUOTATION_WAITING"}, {ready, "NOT_COLLECTED"}, {unpaid, "UNPAID"}}
	if len(r.Items) != len(want) {
		t.Fatalf("items = %+v", r.Items)
	}
	for i, w := range want {
		if r.Items[i].WorkOrderID != w.id || r.Items[i].Reason != w.reason || r.Counts[w.reason] != 1 {
			t.Fatalf("item %d = %+v (counts %v), want %+v", i, r.Items[i], r.Counts, w)
		}
	}
	if r.Items[0].Days < 5 || r.Items[1].Days != 2 || r.Items[2].Days != 4 || r.Items[2].BalanceDue.AmountMinor != 1500 {
		t.Fatalf("days or balance wrong: %+v", r.Items)
	}

	// Finishing the work removes the late order from the list.
	shop.step(late, "START_SERVICE", "MARK_READY_FOR_COLLECTION")
	if r := shop.attention(); r.Counts["LATE"] != 0 {
		t.Fatalf("finished order is still late: %+v", r.Items)
	}
}

func TestPGReports_PromisedDate(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "promise")
	day := time.Now().UTC().AddDate(0, 0, 3).Format("2006-01-02")
	id, _ := shop.workOrder(shop.customer("Sara Ali", false))
	put := func(code int, body string) (wo struct {
		PromisedOn *string `json:"promised_on"`
		Version    int     `json:"version"`
	}) {
		t.Helper()
		_ = json.Unmarshal(shop.want(code, http.MethodPut, "/api/v1/work-orders/"+id+"/promised-date", body), &wo)
		return wo
	}
	if wo := put(http.StatusOK, fmt.Sprintf(`{"promised_on":%q,"expected_version":1}`, day)); wo.PromisedOn == nil || *wo.PromisedOn != day || wo.Version != 2 {
		t.Fatalf("set = %+v", wo)
	}
	put(http.StatusConflict, fmt.Sprintf(`{"promised_on":%q,"expected_version":1}`, day))
	put(http.StatusBadRequest, `{"promised_on":"2020-01-01","expected_version":2}`)
	// The date survives other changes to the order.
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations", `{"service_charge_minor":100,"parts_charge_minor":0,"currency_code":"AED","diagnosis":"x","pre_agreed":true}`)
	if raw := string(shop.want(http.StatusOK, http.MethodGet, "/api/v1/work-orders/"+id, "")); !strings.Contains(raw, `"promised_on":"`+day+`"`) {
		t.Fatalf("order lost its date: %s", raw)
	}
	if wo := put(http.StatusOK, fmt.Sprintf(`{"promised_on":null,"expected_version":%d}`, shop.version(id))); wo.PromisedOn != nil {
		t.Fatalf("clear = %+v", wo)
	}
	shop.step(id, "START_SERVICE", "MARK_READY_FOR_COLLECTION")
	put(http.StatusConflict, fmt.Sprintf(`{"promised_on":%q,"expected_version":%d}`, day, shop.version(id)))

	// Set while creating the order.
	_, cats := shop.do(http.MethodGet, "/api/v1/organization/service-categories", "")
	var c struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(cats, &c)
	body := `{"customer_id":%q,"category_id":%q,"item_name":"TV","reported_issue":"No sound","promised_on":%q}`
	raw := shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders", fmt.Sprintf(body, shop.customer("Ali", false), c.Items[0].ID, day))
	if !strings.Contains(string(raw), `"promised_on":"`+day+`"`) {
		t.Fatalf("created order = %s", raw)
	}
	shop.want(http.StatusBadRequest, http.MethodPost, "/api/v1/work-orders", fmt.Sprintf(body, shop.customer("Ali", false), c.Items[0].ID, "soon"))
}

// Money totals are for the owner. Managers still get the list of orders to act on; technicians get neither.
func TestPGReports_Permissions(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "reportroles")
	for role, want := range map[string][2]int{"manager": {403, 200}, "receptionist": {403, 200}, "technician": {403, 403}} {
		email := fmt.Sprintf("%s-%s@shop.test", role, strings.ReplaceAll(testUUIDv7(t), "-", ""))
		env.createdUserEmails = append(env.createdUserEmails, email)
		shop.want(http.StatusCreated, http.MethodPost, "/api/v1/organization/staff", fmt.Sprintf(`{"email":%q,"full_name":"Staff","role_key":%q,"password":"TempPass!2026Rep1"}`, email, role))
		_, login := env.login(email, "TempPass!2026Rep1", "shop", shop.orgID)
		staff := shopSession{env: env, token: login.AccessToken, orgID: shop.orgID, t: t}
		staff.want(http.StatusOK, http.MethodPost, "/api/v1/auth/change-password", `{"current_password":"TempPass!2026Rep1","new_password":"PermPass!2026Rep1"}`)
		_, login = env.login(email, "PermPass!2026Rep1", "shop", shop.orgID)
		staff.token = login.AccessToken
		staff.want(want[0], http.MethodGet, "/api/v1/organization/reports/sales", "")
		staff.want(want[1], http.MethodGet, "/api/v1/organization/reports/needs-attention", "")
	}
}
