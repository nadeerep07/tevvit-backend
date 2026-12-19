//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

type msgItem struct {
	ID           string `json:"id"`
	Event        string `json:"event"`
	WorkOrderID  string `json:"work_order_id"`
	WorkOrderRef string `json:"work_order_ref"`
	Text         string `json:"text"`
	Status       string `json:"status"`
}

type shopSession struct {
	env   *phaseBTestEnv
	token string
	orgID string
	t     *testing.T
}

func newShop(t *testing.T, env *phaseBTestEnv, tag string) shopSession {
	t.Helper()
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("%s-admin-%s@tevvit.test", tag, run)
	ownerEmail := fmt.Sprintf("%s-owner-%s@shop.test", tag, run)
	const adminPass, tempPass, permPass = "AdminPass!2026Msg1", "TempPass!2026Msg1", "PermPass!2026Msg1"
	env.seedPlatformAdmin(adminEmail, adminPass)
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)
	_, admin := env.login(adminEmail, adminPass, "platform_admin", "")
	orgID := env.onboardOrg(admin.AccessToken, tag+"-org-"+run, "Fix It Shop", ownerEmail, tempPass, 0)
	_, owner := env.login(ownerEmail, tempPass, "shop", orgID)
	cp, _ := json.Marshal(map[string]string{"current_password": tempPass, "new_password": permPass})
	if c, _ := env.doHTTP(http.MethodPost, "/api/v1/auth/change-password", owner.AccessToken, string(cp)); c != http.StatusOK {
		t.Fatalf("change-password = %d", c)
	}
	_, owner = env.login(ownerEmail, permPass, "shop", orgID)
	return shopSession{env: env, token: owner.AccessToken, orgID: orgID, t: t}
}

func (s shopSession) do(method, path, body string) (int, []byte) {
	return s.env.doHTTP(method, path, s.token, body)
}

func (s shopSession) customer(name string, whatsapp bool) string {
	s.t.Helper()
	phone := fmt.Sprintf("+97150%07d", time.Now().UnixNano()%10000000)
	code, raw := s.do(http.MethodPost, "/api/v1/customers", fmt.Sprintf(`{"full_name":%q,"phone":%q,"whatsapp_consent":%t}`, name, phone, whatsapp))
	if code != http.StatusCreated {
		s.t.Fatalf("create customer = %d (%s)", code, raw)
	}
	var c struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &c)
	return c.ID
}

func (s shopSession) workOrder(customerID string) (id, ref string) {
	s.t.Helper()
	return s.workOrderWithMode(customerID, "")
}

func (s shopSession) workOrderWithMode(customerID, whatsappMode string) (id, ref string) {
	s.t.Helper()
	_, catRaw := s.do(http.MethodGet, "/api/v1/organization/service-categories", "")
	var cats struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(catRaw, &cats)
	req := map[string]any{"customer_id": customerID, "category_id": cats.Items[0].ID, "item_name": "iPhone 15", "reported_issue": "Cracked screen"}
	if whatsappMode != "" {
		req["whatsapp_mode"] = whatsappMode
	}
	body, _ := json.Marshal(req)
	code, raw := s.do(http.MethodPost, "/api/v1/work-orders", string(body))
	if code != http.StatusCreated {
		s.t.Fatalf("create work order = %d (%s)", code, raw)
	}
	var wo struct {
		ID          string `json:"id"`
		ReferenceID string `json:"reference_id"`
	}
	_ = json.Unmarshal(raw, &wo)
	return wo.ID, wo.ReferenceID
}

func (s shopSession) messages(query string) []msgItem {
	s.t.Helper()
	code, raw := s.do(http.MethodGet, "/api/v1/organization/messages?"+query, "")
	if code != http.StatusOK {
		s.t.Fatalf("list messages = %d (%s)", code, raw)
	}
	var res struct {
		Items []msgItem `json:"items"`
	}
	_ = json.Unmarshal(raw, &res)
	return res.Items
}

func (s shopSession) version(woID string) int {
	_, raw := s.do(http.MethodGet, "/api/v1/work-orders/"+woID, "")
	var d struct {
		Version int `json:"version"`
	}
	_ = json.Unmarshal(raw, &d)
	return d.Version
}

func byEvent(items []msgItem, event string) *msgItem {
	for i := range items {
		if items[i].Event == event {
			return &items[i]
		}
	}
	return nil
}

func TestPGCustomerMessages_AskFirstFlow(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "msg")

	// Defaults: everything asks first, Delivered is off, nothing automatic without Meta.
	code, raw := shop.do(http.MethodGet, "/api/v1/organization/message-settings", "")
	if code != http.StatusOK || !strings.Contains(string(raw), `"auto_send_available":false`) || !strings.Contains(string(raw), `"event":"DELIVERED","mode":"OFF"`) {
		t.Fatalf("default settings = %d (%s)", code, raw)
	}

	alice := shop.customer("Alice Smith", true)
	woID, ref := shop.workOrder(alice)

	// Received -> message waiting for review, personalised.
	items := shop.messages("work_order_id=" + woID)
	rec := byEvent(items, "WORK_ORDER_RECEIVED")
	if rec == nil || rec.Status != "AWAITING_REVIEW" || rec.WorkOrderRef != ref ||
		!strings.HasPrefix(rec.Text, "Hello Alice, Fix It Shop has received iPhone 15. Your job number is "+ref) {
		t.Fatalf("received message: %+v", items)
	}

	// Quotation -> quote message with the amount.
	if c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/inspections", `{"repair_feasible":true,"physical_condition":"ok","findings":"screen"}`); c != http.StatusCreated {
		t.Fatalf("inspection = %d (%s)", c, raw)
	}
	code, raw = shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/quotations", `{"service_charge_minor":15000,"parts_charge_minor":20000,"currency_code":"AED","diagnosis":"Replace screen"}`)
	if code != http.StatusCreated {
		t.Fatalf("quotation = %d (%s)", code, raw)
	}
	var q struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &q)
	quote := byEvent(shop.messages("work_order_id="+woID), "QUOTATION_READY")
	if quote == nil || !strings.Contains(quote.Text, "The total is AED 350.00.") {
		t.Fatalf("quote message missing or without amount: %+v", quote)
	}

	// Approve, start, ready for collection -> third message.
	if c, raw := shop.do(http.MethodPost, "/api/v1/quotations/"+q.ID+"/responses", `{"decision":"APPROVE","source":"MANUAL_STAFF"}`); c != http.StatusOK && c != http.StatusCreated {
		t.Fatalf("approve = %d (%s)", c, raw)
	}
	for _, action := range []string{"START_SERVICE", "MARK_READY_FOR_COLLECTION"} {
		if c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/transitions", fmt.Sprintf(`{"action":%q,"expected_version":%d}`, action, shop.version(woID))); c != http.StatusOK {
			t.Fatalf("%s = %d (%s)", action, c, raw)
		}
	}
	ready := byEvent(shop.messages("work_order_id="+woID), "READY_FOR_COLLECTION")
	if ready == nil || !strings.Contains(ready.Text, "is ready for collection at Fix It Shop") {
		t.Fatalf("ready message: %+v", ready)
	}
	// Only the message that still fits the order is offered.
	if n := len(shop.messages("status=AWAITING_REVIEW")); n != 1 {
		t.Fatalf("to-send list = %d, want 1", n)
	}

	// Nothing reaches the delivery worker without approval.
	var pending int
	_ = env.db.QueryRowContext(env.ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s.notification_outbox WHERE status = 'PENDING'`, schemaOf(t, env, shop.orgID))).Scan(&pending)
	if pending != 0 {
		t.Fatalf("%d messages reached the worker without approval", pending)
	}

	// Prepare fills the tracking link once; the wa.me link carries the exact text.
	code, raw = shop.do(http.MethodPost, "/api/v1/organization/messages/"+rec.ID+"/prepare", "")
	var prep struct {
		Message     msgItem `json:"message"`
		WhatsAppURL string  `json:"whatsapp_url"`
	}
	_ = json.Unmarshal(raw, &prep)
	u, _ := url.Parse(prep.WhatsAppURL)
	if code != http.StatusOK || u == nil || u.Host != "wa.me" || strings.Contains(prep.Message.Text, "{tracking_link}") ||
		!strings.Contains(prep.Message.Text, "/t/") || u.Query().Get("text") != prep.Message.Text {
		t.Fatalf("prepare = %d (%s)", code, raw)
	}
	_, raw2 := shop.do(http.MethodPost, "/api/v1/organization/messages/"+rec.ID+"/prepare", "")
	var prep2 struct {
		Message msgItem `json:"message"`
	}
	_ = json.Unmarshal(raw2, &prep2)
	if prep2.Message.Text != prep.Message.Text {
		t.Fatalf("second prepare created a new tracking link")
	}

	// Send (edited) -> recorded as sent from the staff member's WhatsApp; only once.
	code, raw = shop.do(http.MethodPost, "/api/v1/organization/messages/"+rec.ID+"/send", `{"text":"Hi Alice, we have your phone."}`)
	if code != http.StatusOK || !strings.Contains(string(raw), `"delivery":"open_whatsapp"`) || !strings.Contains(string(raw), `"status":"SENT_MANUALLY"`) ||
		!strings.Contains(string(raw), "wa.me") {
		t.Fatalf("send = %d (%s)", code, raw)
	}
	if code, _ := shop.do(http.MethodPost, "/api/v1/organization/messages/"+rec.ID+"/send", ``); code != http.StatusConflict {
		t.Fatalf("second send = %d, want 409", code)
	}
	// What WhatsApp reports about delivery reaches the staff's list.
	if _, raw := shop.do(http.MethodGet, "/api/v1/organization/messages?work_order_id="+woID, ""); strings.Contains(string(raw), "delivery_status") {
		t.Fatalf("delivery shown before WhatsApp reported it: %s", raw)
	}
	if _, err := env.db.ExecContext(env.ctx, fmt.Sprintf(`UPDATE %s.notification_outbox SET delivery_status = 'DELIVERED' WHERE id = $1`, schemaOf(t, env, shop.orgID)), rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, raw := shop.do(http.MethodGet, "/api/v1/organization/messages?work_order_id="+woID, ""); !strings.Contains(string(raw), `"delivery_status":"DELIVERED"`) {
		t.Fatalf("delivery missing: %s", raw)
	}
	if code, raw := shop.do(http.MethodPost, "/api/v1/organization/messages/"+quote.ID+"/skip", ``); code != http.StatusOK || !strings.Contains(string(raw), `"status":"SKIPPED"`) {
		t.Fatalf("skip = %d (%s)", code, raw)
	}
	if code, _ := shop.do(http.MethodPost, "/api/v1/organization/messages/"+quote.ID+"/send", ``); code != http.StatusConflict {
		t.Fatalf("send after skip = %d, want 409", code)
	}
	if n := len(shop.messages("status=AWAITING_REVIEW")); n != 1 {
		t.Fatalf("to-send list after send+skip = %d, want 1", n)
	}

	// Settings: OFF stops new messages; a customer with WhatsApp off never gets one.
	code, raw = shop.do(http.MethodPut, "/api/v1/organization/message-settings", `{"settings":[{"event":"WORK_ORDER_RECEIVED","mode":"OFF"},{"event":"READY_FOR_COLLECTION","mode":"AUTO","extra_note":"Open 9am-9pm."}]}`)
	if code != http.StatusOK || !strings.Contains(string(raw), `"event":"WORK_ORDER_RECEIVED","mode":"OFF"`) {
		t.Fatalf("save settings = %d (%s)", code, raw)
	}
	if code, _ := shop.do(http.MethodPut, "/api/v1/organization/message-settings", `{"settings":[{"event":"DELIVERED","mode":"LOUD"}]}`); code != http.StatusBadRequest {
		t.Fatalf("bad mode = %d, want 400", code)
	}
	wo2, _ := shop.workOrder(alice)
	if items := shop.messages("work_order_id=" + wo2); len(items) != 0 {
		t.Fatalf("OFF still created %+v", items)
	}
	bob := shop.customer("Bob NoWhatsApp", false)
	if code, _ := shop.do(http.MethodPut, "/api/v1/organization/message-settings", `{"settings":[{"event":"WORK_ORDER_RECEIVED","mode":"ASK"}]}`); code != http.StatusOK {
		t.Fatal("re-enable received")
	}
	wo3, _ := shop.workOrder(bob)
	if items := shop.messages("work_order_id=" + wo3); len(items) != 0 {
		t.Fatalf("customer without WhatsApp got %+v", items)
	}

	// Validation and isolation.
	if code, _ := shop.do(http.MethodPost, "/api/v1/organization/messages/not-a-uuid/send", ``); code != http.StatusNotFound {
		t.Fatalf("bad id = %d, want 404", code)
	}
	other := newShop(t, env, "msg2")
	if code, _ := other.do(http.MethodPost, "/api/v1/organization/messages/"+ready.ID+"/send", ``); code != http.StatusNotFound {
		t.Fatalf("other shop could send this shop's message: %d", code)
	}
}

func TestPGCustomerMessages_AutomaticWhenWhatsAppBusinessConnected(t *testing.T) {
	env, _ := setupPhaseCTestEnvWith(t, "none", "mock", media.CloudinaryConfig{}, func(rc *postgres.RuntimeConfig) {
		rc.WhatsAppAutoSend = true
	})
	shop := newShop(t, env, "msgauto")
	if code, _ := shop.do(http.MethodPut, "/api/v1/organization/message-settings", `{"settings":[{"event":"WORK_ORDER_RECEIVED","mode":"AUTO"}]}`); code != http.StatusOK {
		t.Fatal("save auto")
	}
	alice := shop.customer("Alice Auto", true)
	woID, _ := shop.workOrder(alice)
	items := shop.messages("work_order_id=" + woID)
	// Automatic messages use the shop's approved wording; the tracking link travels as the
	// template's "Track repair" button, so the worker payload keeps it separately.
	if len(items) != 1 || items[0].Status != "PENDING" || strings.Contains(items[0].Text, "{tracking_link}") ||
		!strings.HasPrefix(items[0].Text, "Hello Alice, Fix It Shop has received your iPhone 15.") {
		t.Fatalf("automatic message: %+v", items)
	}
	var summary, style, trackingURL string
	_ = env.db.QueryRowContext(env.ctx, fmt.Sprintf(`SELECT payload_json->'params'->>'message_summary', payload_json->'params'->>'template_style', payload_json->'params'->>'tracking_url' FROM %s.notification_outbox WHERE id = $1`, schemaOf(t, env, shop.orgID)), items[0].ID).Scan(&summary, &style, &trackingURL)
	if style != "en" || !strings.Contains(summary, "/t/") || !strings.Contains(trackingURL, "/t/") {
		t.Fatalf("worker payload: style %q summary %q tracking %q", style, summary, trackingURL)
	}
}

func schemaOf(t *testing.T, env *phaseBTestEnv, orgID string) string {
	t.Helper()
	var schema string
	if err := env.db.QueryRowContext(env.ctx, `SELECT schema_name FROM platform.organizations WHERE id = $1`, orgID).Scan(&schema); err != nil {
		t.Fatalf("schema lookup: %v", err)
	}
	return `"` + schema + `"`
}

// The per-order choice made while booking in wins over the shop settings.
func TestPGCustomerMessages_WorkOrderChoice(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "msgmode")
	alice := shop.customer("Alice Smith", true)

	silent, _ := shop.workOrderWithMode(alice, "DISABLED")
	if items := shop.messages("work_order_id=" + silent); len(items) != 0 {
		t.Fatalf("order booked with no messages still created %+v", items)
	}
	manual, _ := shop.workOrderWithMode(alice, "MANUAL")
	if rec := byEvent(shop.messages("work_order_id="+manual), "WORK_ORDER_RECEIVED"); rec == nil || rec.Status != "AWAITING_REVIEW" {
		t.Fatalf("ask-first order: %+v", rec)
	}
}

// Every message has a "Track repair" button. Each needs its own working link, and sending a later
// message must not stop the links in earlier ones; revoking ends them all.
func TestPGCustomerMessages_AllTrackingButtonsKeepWorking(t *testing.T) {
	env, _ := setupPhaseCTestEnvWith(t, "none", "mock", media.CloudinaryConfig{}, func(rc *postgres.RuntimeConfig) {
		rc.WhatsAppAutoSend = true
	})
	shop := newShop(t, env, "msglinks")
	if code, raw := shop.do(http.MethodPut, "/api/v1/organization/message-settings", `{"settings":[{"event":"WORK_ORDER_RECEIVED","mode":"AUTO"},{"event":"QUOTATION_READY","mode":"AUTO"},{"event":"READY_FOR_COLLECTION","mode":"ASK"}]}`); code != http.StatusOK {
		t.Fatalf("settings = %d (%s)", code, raw)
	}
	woID, _ := shop.workOrder(shop.customer("Alice Links", true))
	if c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/inspections", `{"repair_feasible":true,"physical_condition":"ok","findings":"screen"}`); c != http.StatusCreated {
		t.Fatalf("inspection = %d (%s)", c, raw)
	}
	c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/quotations", `{"service_charge_minor":15000,"parts_charge_minor":0,"currency_code":"AED","diagnosis":"Replace screen"}`)
	if c != http.StatusCreated {
		t.Fatalf("quotation = %d (%s)", c, raw)
	}
	var q struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &q)
	if c, raw := shop.do(http.MethodPost, "/api/v1/quotations/"+q.ID+"/responses", `{"decision":"APPROVE","source":"MANUAL_STAFF"}`); c != http.StatusOK && c != http.StatusCreated {
		t.Fatalf("approve = %d (%s)", c, raw)
	}
	for _, action := range []string{"START_SERVICE", "MARK_READY_FOR_COLLECTION"} {
		if c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/transitions", fmt.Sprintf(`{"action":%q,"expected_version":%d}`, action, shop.version(woID))); c != http.StatusOK {
			t.Fatalf("%s = %d (%s)", action, c, raw)
		}
	}
	ready := byEvent(shop.messages("work_order_id="+woID), "READY_FOR_COLLECTION")
	if ready == nil {
		t.Fatal("no ready message")
	}
	if c, raw := shop.do(http.MethodPost, "/api/v1/organization/messages/"+ready.ID+"/send", `{"via":"automatic"}`); c != http.StatusOK {
		t.Fatalf("send ready = %d (%s)", c, raw)
	}

	tokens := map[string]string{}
	for _, m := range shop.messages("work_order_id=" + woID) {
		var link string
		_ = env.db.QueryRowContext(env.ctx, fmt.Sprintf(`SELECT COALESCE(payload_json->'params'->>'tracking_url','') FROM %s.notification_outbox WHERE id = $1`, schemaOf(t, env, shop.orgID)), m.ID).Scan(&link)
		_, token, ok := strings.Cut(link, "/t/")
		if !ok || token == "" {
			t.Fatalf("%s has no tracking link: %q", m.Event, link)
		}
		tokens[m.Event] = token
	}
	if len(tokens) != 3 {
		t.Fatalf("want 3 messages with links, got %d", len(tokens))
	}
	open := func(want int) {
		t.Helper()
		for event, token := range tokens {
			if c, _ := env.doHTTP(http.MethodGet, "/api/v1/public/track/"+token, "", ""); c != want {
				t.Fatalf("%s link = %d, want %d", event, c, want)
			}
		}
	}
	open(http.StatusOK)
	if c, raw := shop.do(http.MethodDelete, "/api/v1/work-orders/"+woID+"/tracking-link", ""); c != http.StatusOK && c != http.StatusNoContent {
		t.Fatalf("revoke = %d (%s)", c, raw)
	}
	open(http.StatusNotFound)
}

// A waiting message disappears from the list once the order has moved past it, so staff are never
// offered "please approve" for a quotation that was already decided.
func TestPGCustomerMessages_OutdatedWaitingMessagesAreHidden(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "msgstale")
	woID, _ := shop.workOrder(shop.customer("Sara Ali", true))
	want := func(stage string, events ...string) {
		t.Helper()
		items := shop.messages("status=AWAITING_REVIEW")
		if len(items) != len(events) {
			t.Fatalf("%s: waiting = %+v, want %v", stage, items, events)
		}
		for _, e := range events {
			if byEvent(items, e) == nil {
				t.Fatalf("%s: %s is missing from %+v", stage, e, items)
			}
		}
	}
	want("new order", "WORK_ORDER_RECEIVED")
	if c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/inspections", `{"repair_feasible":true,"physical_condition":"ok","findings":"screen"}`); c != http.StatusCreated {
		t.Fatalf("inspection = %d (%s)", c, raw)
	}
	c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/quotations", `{"service_charge_minor":15000,"parts_charge_minor":0,"currency_code":"AED","diagnosis":"Replace screen"}`)
	if c != http.StatusCreated {
		t.Fatalf("quotation = %d (%s)", c, raw)
	}
	var q struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &q)
	want("quotation sent", "WORK_ORDER_RECEIVED", "QUOTATION_READY")
	if c, raw := shop.do(http.MethodPost, "/api/v1/quotations/"+q.ID+"/responses", `{"decision":"APPROVE","source":"MANUAL_STAFF"}`); c != http.StatusOK && c != http.StatusCreated {
		t.Fatalf("approve = %d (%s)", c, raw)
	}
	want("quotation approved", "WORK_ORDER_RECEIVED")
	for _, action := range []string{"START_SERVICE", "MARK_READY_FOR_COLLECTION"} {
		if c, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/transitions", fmt.Sprintf(`{"action":%q,"expected_version":%d}`, action, shop.version(woID))); c != http.StatusOK {
			t.Fatalf("%s = %d (%s)", action, c, raw)
		}
	}
	want("ready", "READY_FOR_COLLECTION")
}
