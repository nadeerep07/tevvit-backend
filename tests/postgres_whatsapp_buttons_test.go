//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

// fakeMeta records what Tevvit sends to the WhatsApp Cloud API. Nothing reaches real customers.
type fakeMeta struct {
	mu   sync.Mutex
	sent []map[string]any
}

func (f *fakeMeta) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.sent = append(f.sent, body)
	n := len(f.sent)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"messages":[{"id":"wamid.out.%d"}]}`, n)
}

// texts returns the free-text answers sent to a number.
func (f *fakeMeta) texts(toDigits string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, b := range f.sent {
		if b["to"] == toDigits && b["type"] == "text" {
			out = append(out, fmt.Sprint(b["text"].(map[string]any)["body"]))
		}
	}
	return out
}

func TestPGWhatsAppButtons_CancelRequestsAndAnswers(t *testing.T) {
	meta := &fakeMeta{}
	metaSrv := httptest.NewServer(meta)
	defer metaSrv.Close()
	const secret, phoneID = "buttons-app-secret", "555000222"
	env, _ := setupPhaseCTestEnvWith(t, "none", "mock", media.CloudinaryConfig{}, func(rc *postgres.RuntimeConfig) {
		rc.WhatsAppAutoSend = true
		rc.WhatsAppConfig = whatsapp.Config{
			AppSecret: secret, WebhookVerifyToken: "v", PhoneNumberID: phoneID,
			AccessToken: "test-token", BaseURL: metaSrv.URL, APIVersion: "v27.0",
		}
	})
	shop := newShop(t, env, "wabtn")

	// The shop picks Arabic wording for automatic "item received" messages.
	code, raw := shop.do(http.MethodPut, "/api/v1/organization/message-settings",
		`{"settings":[{"event":"WORK_ORDER_RECEIVED","mode":"AUTO","style":"ar"}]}`)
	if code != http.StatusOK || !strings.Contains(string(raw), `"style":"ar"`) || !strings.Contains(string(raw), `"extra_charge"`) {
		t.Fatalf("save settings = %d %s", code, raw)
	}

	phone := fmt.Sprintf("+97155%07d", time.Now().UnixNano()%10000000)
	digits := strings.TrimPrefix(phone, "+")
	code, raw = shop.do(http.MethodPost, "/api/v1/customers", fmt.Sprintf(`{"full_name":"Layla Hassan","phone":%q,"whatsapp_consent":true}`, phone))
	if code != http.StatusCreated {
		t.Fatalf("create customer = %d %s", code, raw)
	}
	var cust struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &cust)
	woID, _ := shop.workOrder(cust.ID)

	if items := shop.messages("work_order_id=" + woID); len(items) != 1 || items[0].Status != "PENDING" || !whatsapp.HasArabic(items[0].Text) || !strings.Contains(items[0].Text, "Layla") {
		t.Fatalf("automatic Arabic message: %+v", items)
	}

	n := 0
	webhook := func(from, msgType, extra string) {
		t.Helper()
		n++
		body := []byte(fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},"messages":[{"id":"wamid.in.%s.%d","from":%q,"type":%q%s}]}}]}]}`,
			phoneID, woID, n, from, msgType, extra))
		req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/webhooks/whatsapp", strings.NewReader(string(body)))
		req.Header.Set("X-Hub-Signature-256", whatsapp.ComputeSignature256(body, secret))
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatalf("webhook: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("webhook status = %d", resp.StatusCode)
		}
	}
	cancelTap := func(from string) {
		webhook(from, "button", fmt.Sprintf(`,"button":{"payload":"wo_cancel:%s:%s:v1","text":"إلغاء الحجز"}`, shop.orgID, woID))
	}
	openRequests := func() []map[string]any {
		t.Helper()
		code, raw := shop.do(http.MethodGet, "/api/v1/work-orders/cancel-requests", "")
		if code != http.StatusOK {
			t.Fatalf("list cancel requests = %d %s", code, raw)
		}
		var res struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.Unmarshal(raw, &res)
		return res.Items
	}
	status := func() string {
		_, raw := shop.do(http.MethodGet, "/api/v1/work-orders/"+woID, "")
		var d struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(raw, &d)
		return d.Status
	}

	// Someone else tapping a forwarded message changes nothing and gets no answer.
	cancelTap("971509999999")
	if len(openRequests()) != 0 || len(meta.texts("971509999999")) != 0 {
		t.Fatal("a stranger must not be able to ask for cancellation")
	}

	cancelTap(digits)
	reqs := openRequests()
	if len(reqs) != 1 || reqs[0]["work_order_id"] != woID || reqs[0]["customer_name"] != "Layla Hassan" {
		t.Fatalf("open requests = %+v", reqs)
	}
	if got := meta.texts(digits); len(got) != 1 || !whatsapp.HasArabic(got[0]) {
		t.Fatalf("customer should get an Arabic confirmation, got %q", got)
	}
	if code, raw := shop.do(http.MethodGet, "/api/v1/work-orders/"+woID+"/cancel-request", ""); code != http.StatusOK || !strings.Contains(string(raw), `"requested_at"`) {
		t.Fatalf("order's cancel request = %d %s", code, raw)
	}

	// Staff keep the order: the request closes, the order is untouched.
	if code, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/cancel-request/resolve", `{"decision":"KEEP"}`); code != http.StatusOK {
		t.Fatalf("keep = %d %s", code, raw)
	}
	if len(openRequests()) != 0 || status() != "RECEIVED" {
		t.Fatalf("after keep: %d open, status %s", len(openRequests()), status())
	}
	if code, _ := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/cancel-request/resolve", `{"decision":"KEEP"}`); code != http.StatusNotFound {
		t.Fatalf("resolving twice = %d, want 404", code)
	}

	// The customer asks again; this time staff cancel.
	cancelTap(digits)
	if len(openRequests()) != 1 {
		t.Fatal("a new tap after a decision should open a new request")
	}
	if code, raw := shop.do(http.MethodPost, "/api/v1/work-orders/"+woID+"/cancel-request/resolve", `{"decision":"CANCEL"}`); code != http.StatusOK || status() != "CANCELLED" {
		t.Fatalf("cancel = %d %s, status %s", code, raw, status())
	}

	// Too late now: the tap is refused politely.
	before := len(meta.texts(digits))
	cancelTap(digits)
	got := meta.texts(digits)
	if len(openRequests()) != 0 || len(got) != before+1 || !strings.Contains(got[len(got)-1], "عذراً") {
		t.Fatalf("late tap: open=%d answers=%q", len(openRequests()), got)
	}

	// Typed messages get one answer a day naming the shop, and nothing is stored.
	before = len(meta.texts(digits))
	webhook(digits, "text", `,"text":{"body":"when is it ready?"}`)
	webhook(digits, "text", `,"text":{"body":"hello??"}`)
	got = meta.texts(digits)
	if len(got) != before+1 || !strings.Contains(got[len(got)-1], "Fix It Shop") || strings.Contains(got[len(got)-1], "when is it ready") {
		t.Fatalf("typed answers = %q", got[before:])
	}
	var stored int
	if err := env.db.QueryRowContext(env.ctx, `SELECT count(*) FROM platform.whatsapp_answers WHERE answer_key = $1`, "typed:"+digits).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("answer log = %d %v", stored, err)
	}
	_, _ = env.db.ExecContext(env.ctx, `DELETE FROM platform.whatsapp_answers WHERE answer_key LIKE $1 OR answer_key LIKE $2`, "typed:"+digits, "ack:wamid.in."+woID+"%")
}
