//go:build integration

package tests

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/webpush"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

// fakePush stands in for the push services of Google and Apple. No real device is contacted.
type fakePush struct {
	mu   sync.Mutex
	hits map[string]int
	gone map[string]bool
}

func (f *fakePush) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec := httptest.NewRecorder()
	if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
		rec.WriteHeader(http.StatusForbidden)
		return rec.Result(), nil
	}
	f.hits[r.URL.Path]++
	if f.gone[r.URL.Path] {
		rec.WriteHeader(http.StatusGone)
	} else {
		rec.WriteHeader(http.StatusCreated)
	}
	return rec.Result(), nil
}

// expect waits for exactly n alerts on a device, then makes sure no extra one follows.
func (f *fakePush) expect(t *testing.T, what, device string, n int) {
	t.Helper()
	count := func() int { f.mu.Lock(); defer f.mu.Unlock(); return f.hits["/"+device] }
	for end := time.Now().Add(5 * time.Second); count() < n && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	if got := count(); got != n {
		t.Fatalf("%s: device %s got %d alerts, want %d", what, device, got, n)
	}
}

func deviceBody(t *testing.T, device, extra string) string {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	e := base64.RawURLEncoding
	return fmt.Sprintf(`{"endpoint":"https://fcm.googleapis.com/%s","keys":{"p256dh":%q,"auth":%q}%s}`, device, e.EncodeToString(k.PublicKey().Bytes()), e.EncodeToString(auth), extra)
}

func TestPGStaffAlerts_LateAnswersAndPush(t *testing.T) {
	meta := &fakeMeta{}
	metaSrv := httptest.NewServer(meta)
	defer metaSrv.Close()
	push := &fakePush{hits: map[string]int{}, gone: map[string]bool{}}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const secret, phoneID = "alerts-app-secret", "555000333"
	env, _ := setupPhaseCTestEnvWith(t, "none", "mock", media.CloudinaryConfig{}, func(rc *postgres.RuntimeConfig) {
		rc.WebPushPrivateKey = base64.RawURLEncoding.EncodeToString(key.Bytes())
		rc.WebPushClient = &http.Client{Transport: push}
		rc.WhatsAppConfig = whatsapp.Config{
			AppSecret: secret, WebhookVerifyToken: "v", PhoneNumberID: phoneID,
			AccessToken: "test-token", BaseURL: metaSrv.URL, APIVersion: "v27.0",
		}
		rc.WhatsAppAutoSend = true
	})
	shop, other := newShop(t, env, "alerts"), newShop(t, env, "alertsother")
	run := strings.ReplaceAll(shop.orgID, "-", "")
	mine, theirs, old := "mine"+run, "theirs"+run, "old"+run

	// Devices.
	if raw := shop.want(http.StatusOK, http.MethodGet, "/api/v1/organization/push", ""); !strings.Contains(string(raw), base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())) {
		t.Fatalf("push config = %s", raw)
	}
	const subs = "/api/v1/organization/push-subscriptions"
	shop.want(http.StatusBadRequest, http.MethodPost, subs, strings.Replace(deviceBody(t, "x", ""), "fcm.googleapis.com", "169.254.169.254", 1))
	shop.want(http.StatusOK, http.MethodPost, subs, deviceBody(t, mine, `,"test":true`))
	push.expect(t, "first alert", mine, 1)
	shop.want(http.StatusOK, http.MethodPost, subs, deviceBody(t, mine, "")) // Opening the app again is silent.
	shop.want(http.StatusOK, http.MethodPost, subs, deviceBody(t, old, ""))
	other.want(http.StatusOK, http.MethodPost, subs, deviceBody(t, theirs, ""))
	push.gone["/"+old] = true

	// Orders with a customer who can tap buttons.
	n := 0
	tap := func(from, action, q, title string) string {
		t.Helper()
		n++
		msgID := fmt.Sprintf("wamid.late.%s.%d", run, n)
		body := fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},"messages":[{"id":%q,"from":%q,"type":"button","button":{"payload":"%s:%s:%s:v1","text":%q}}]}}]}]}`, phoneID, msgID, from, action, shop.orgID, q, title)
		req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/webhooks/whatsapp", strings.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", whatsapp.ComputeSignature256([]byte(body), secret))
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("webhook = %d", resp.StatusCode)
		}
		texts := meta.texts(from)
		if len(texts) == 0 {
			return ""
		}
		return texts[len(texts)-1]
	}
	newOrder := func(i int) (id, quote, digits string) {
		t.Helper()
		phone := fmt.Sprintf("+9715%d%07d", i, time.Now().UnixNano()%10000000)
		var c, q struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(shop.want(http.StatusCreated, http.MethodPost, "/api/v1/customers", fmt.Sprintf(`{"full_name":"Layla Hassan","phone":%q,"whatsapp_consent":true}`, phone)), &c)
		id, _ = shop.workOrder(c.ID)
		_ = json.Unmarshal(shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id+"/quotations", `{"line_items":[`+aedLine("Service", 30000)+`]}`), &q)
		return id, q.ID, strings.TrimPrefix(phone, "+")
	}
	type late struct {
		ID     string `json:"work_order_id"`
		Answer string `json:"answer"`
		Phone  string `json:"customer_phone"`
		Amount struct {
			Minor int64 `json:"amount_minor"`
		} `json:"amount"`
	}
	open := func(s shopSession) []late {
		t.Helper()
		var res struct {
			Items []late `json:"items"`
		}
		_ = json.Unmarshal(s.want(http.StatusOK, http.MethodGet, "/api/v1/work-orders/late-answers", ""), &res)
		return res.Items
	}

	// Approve, then decline: the approval stands, staff see one alert.
	id, q, digits := newOrder(0)
	tap(digits, "quote_approve", q, "Approve")
	push.expect(t, "approved", mine, 2)
	push.expect(t, "a dead device is tried once", old, 1)
	if got := tap(digits, "quote_approve", q, "Approve"); !strings.Contains(got, "nothing more to do") || len(open(shop)) != 0 {
		t.Fatalf("double tap answer = %q", got)
	}
	if got := tap(digits, "quote_decline", q, "Decline"); !strings.Contains(got, "now want to decline") {
		t.Fatalf("answer = %q", got)
	}
	tap(digits, "quote_decline", q, "رفض")
	push.expect(t, "declined after approving", mine, 3)
	items := open(shop)
	if len(items) != 1 || items[0].ID != id || items[0].Answer != "REJECTED" || items[0].Phone != "+"+digits || items[0].Amount.Minor != 30000 {
		t.Fatalf("alerts = %+v", items)
	}
	if d := shop.detail(id); d.Status != "APPROVED_WAITING_FOR_SERVICE" || d.Agreed.Minor != 30000 {
		t.Fatalf("the order changed: %+v", d)
	}
	resolve := "/api/v1/work-orders/" + id + "/late-answer/resolve"
	if len(open(other)) != 0 {
		t.Fatal("another shop sees the alert")
	}
	other.want(http.StatusNotFound, http.MethodPost, resolve, `{}`)
	shop.want(http.StatusOK, http.MethodPost, resolve, `{}`)
	shop.want(http.StatusNotFound, http.MethodPost, resolve, `{}`)
	if len(open(shop)) != 0 {
		t.Fatal("alert still open")
	}
	// Declining again later is a new alert; tapping Approve after that closes it.
	tap(digits, "quote_decline", q, "Decline")
	if len(open(shop)) != 1 {
		t.Fatal("asking again must alert again")
	}
	tap(digits, "quote_approve", q, "Approve")
	if len(open(shop)) != 0 {
		t.Fatal("back to the approval must close the alert")
	}
	push.expect(t, "asked again", mine, 4)

	// Decline, then approve: staff are told; a new price makes the alert disappear.
	id2, q2, digits2 := newOrder(2)
	tap(digits2, "quote_decline", q2, "Decline")
	if got := tap(digits2, "quote_approve", q2, "موافقة"); !whatsapp.HasArabic(got) {
		t.Fatalf("answer = %q", got)
	}
	push.expect(t, "declined, then approve", mine, 6)
	if items := open(shop); len(items) != 1 || items[0].Answer != "APPROVED" {
		t.Fatalf("alerts = %+v", items)
	}
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id2+"/quotations", `{"line_items":[`+aedLine("Service", 25000)+`]}`)
	if len(open(shop)) != 0 {
		t.Fatal("the alert must go once a new price is sent")
	}
	if got := tap(digits2, "quote_approve", q2, "Approve"); !strings.Contains(got, "newer price: AED 250.00") || len(open(shop)) != 0 {
		t.Fatalf("old price answer = %q", got)
	}

	// A stranger with a forwarded message changes nothing.
	if got := tap("971509999998", "quote_decline", q, "Decline"); got != "" || len(open(shop)) != 0 {
		t.Fatal("a stranger must not raise an alert")
	}

	membership := func(status string) {
		t.Helper()
		if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.organization_memberships SET status = $1 WHERE organization_id = $2`, status, shop.orgID); err != nil {
			t.Fatal(err)
		}
	}
	// Turning off, and staff who left, stop the alerts. The other shop never got any.
	approveAnother := func() { _, qx, dx := newOrder(5); tap(dx, "quote_approve", qx, "Approve") }
	membership("DEACTIVATED")
	if subs, err := postgres.NewPushRepo(env.db).ListPushSubscriptions(env.ctx, shop.orgID); err != nil || len(subs) != 0 {
		t.Fatalf("staff who left still get alerts: %d (%v)", len(subs), err)
	}
	membership("ACTIVE")
	other.want(http.StatusOK, http.MethodPost, subs+"/remove", `{"endpoint":"https://fcm.googleapis.com/`+mine+`"}`)
	approveAnother()
	push.expect(t, "another user cannot turn off my device", mine, 7)
	shop.want(http.StatusOK, http.MethodPost, subs+"/remove", `{"all_devices":true}`)
	approveAnother()
	push.expect(t, "after turning off", mine, 7)
	push.expect(t, "the other shop", theirs, 0)
	push.expect(t, "dead device stays deleted", old, 1)

	// Staff send the same price again while the first message is still on its way: the customer's
	// answer to the older message counts.
	const same = `{"line_items":[{"description":"Service","quantity":1,"unit_price":{"amount_minor":30000,"currency":"AED"}}]}`
	texts := func(id string) string {
		return string(shop.want(http.StatusOK, http.MethodGet, "/api/v1/organization/messages?work_order_id="+id, ""))
	}
	id3, q3, digits3 := newOrder(6)
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id3+"/quotations", same)
	if raw := texts(id3); strings.Count(raw, "The total is AED 300.00") != 2 || strings.Contains(raw, "extra work") {
		t.Fatalf("a price nobody agreed to yet is not an extra charge: %s", raw)
	}
	if got := tap(digits3, "quote_approve", q3, "Approve"); !strings.Contains(got, "Thank you") {
		t.Fatalf("approving the same price on an older message = %q", got)
	}
	if d := shop.detail(id3); d.Agreed.Minor != 30000 || d.Quotations[1].Status != "APPROVED" {
		t.Fatalf("after approval: %+v", d)
	}
	if got := tap(digits3, "quote_approve", q3, "Approve"); !strings.Contains(got, "already approved") {
		t.Fatalf("approving twice = %q", got)
	}
	shop.want(http.StatusCreated, http.MethodPost, "/api/v1/work-orders/"+id3+"/quotations", `{"line_items":[`+aedLine("Service", 30000)+`,`+aedLine("Battery", 5000)+`]}`)
	if raw := texts(id3); !strings.Contains(raw, "xtra work") || !strings.Contains(raw, "AED 350.00") {
		t.Fatalf("a higher price after an agreement is an extra charge: %s", raw)
	}
	// Agreeing to 300 is never taken as agreeing to 350.
	if got := tap(digits3, "quote_approve", q3, "Approve"); !strings.Contains(got, "newer price: AED 350.00") {
		t.Fatalf("old price after an extra = %q", got)
	}
	if d := shop.detail(id3); d.Agreed.Minor != 30000 {
		t.Fatalf("agreed = %d", d.Agreed.Minor)
	}
	shop.want(http.StatusBadRequest, http.MethodPost, "/api/v1/work-orders/"+id3+"/quotations", `{"line_items":[`+aedLine("Service", 2000)+`],"discount_amount":{"amount_minor":2000,"currency":"AED"}}`)

	// Delivery reports for our own automatic answers are accepted, so Meta does not repeat them.
	report := func(messageID string) int {
		body := fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},"statuses":[{"id":%q,"status":"delivered","timestamp":"%d","recipient_id":%q}]}}]}]}`, phoneID, messageID, time.Now().Unix(), digits3)
		req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/webhooks/whatsapp", strings.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", whatsapp.ComputeSignature256([]byte(body), secret))
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := report(fmt.Sprintf("wamid.out.%d", len(meta.sent))); got != http.StatusOK {
		t.Fatalf("report for an own answer = %d", got)
	}
	if got := report("wamid.unknown." + run); got != http.StatusServiceUnavailable {
		t.Fatalf("report for a message that may still be saving = %d", got)
	}

	// A password change or reset ends the sign-ins, so it must end the alerts too.
	var userID string
	if err := env.db.QueryRowContext(env.ctx, `SELECT user_id FROM platform.organization_memberships WHERE organization_id = $1 LIMIT 1`, shop.orgID).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	devices := postgres.NewPushRepo(env.db)
	sessions, err := postgres.NewSessionRepo(env.db)
	if err != nil {
		t.Fatal(err)
	}
	for name, end := range map[string]func() error{
		"reset": func() error { return sessions.RevokeAllByUser(env.ctx, userID, time.Now()) },
		"change": func() error {
			return sessions.RevokeOtherByUser(env.ctx, userID, "00000000-0000-4000-8000-000000000001", time.Now())
		},
	} {
		if err := devices.SavePushSubscription(env.ctx, shop.orgID, userID, webpush.Subscription{Endpoint: "https://fcm.googleapis.com/" + name, P256dh: "k", Auth: "a"}); err != nil {
			t.Fatal(err)
		}
		if err := end(); err != nil {
			t.Fatal(err)
		}
		if left, err := devices.ListPushSubscriptions(env.ctx, shop.orgID); err != nil || len(left) != 0 {
			t.Fatalf("alerts after a password %s: %d (%v)", name, len(left), err)
		}
	}
}
