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

func TestPGPlatformOps_OverviewInvoicesHealthAnnouncements(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	id := strings.ReplaceAll(testUUIDv7(t), "-", "")
	run := id[len(id)-8:]
	adminEmail := fmt.Sprintf("ops-admin-%s@tevvit.test", run)
	ownerEmail := fmt.Sprintf("ops-owner-%s@shop.test", run)
	env.seedPlatformAdmin(adminEmail, "AdminPass!2026Ops1")
	env.createdUserEmails = append(env.createdUserEmails, ownerEmail)
	_, admin := env.login(adminEmail, "AdminPass!2026Ops1", "platform_admin", "")
	orgID := env.onboardOrg(admin.AccessToken, "ops-"+run, "Ops Repair "+run, ownerEmail, "TempPass!2026Ops1", 5)
	hq := func(method, path, body string) (int, []byte) {
		return env.doHTTP(method, path, admin.AccessToken, body)
	}

	// Overview counts the new shop and its subscription value.
	code, raw := hq(http.MethodGet, "/api/v1/platform/overview", "")
	if code != http.StatusOK {
		t.Fatalf("overview = %d (%s)", code, raw)
	}
	var ov struct {
		Organizations struct{ Total, Active int } `json:"organizations"`
		MRR           []struct {
			Currency    string `json:"currency"`
			AmountMinor int64  `json:"amount_minor"`
		} `json:"mrr"`
		RecentOrganizations []struct{ ID string } `json:"recent_organizations"`
	}
	_ = json.Unmarshal(raw, &ov)
	if ov.Organizations.Total < 1 || ov.Organizations.Active < 1 || len(ov.MRR) == 0 {
		t.Fatalf("overview missing data: %s", raw)
	}

	// An invoice appears in the cross-shop list with the shop's name.
	body := `{"invoice_type":"MANUAL","currency":"AED","line_items":[{"description":"Setup help","quantity":1,"unit_price_minor":15000}],"due_at":"` +
		time.Now().Add(-24*time.Hour).UTC().Format(time.RFC3339) + `"}`
	req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/platform/organizations/"+orgID+"/invoices", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+admin.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", testUUIDv7(t))
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("issue invoice = %v %v", res.StatusCode, err)
	}
	res.Body.Close()
	code, raw = hq(http.MethodGet, "/api/v1/platform/invoices?status=OVERDUE&q="+run, "")
	var inv struct {
		Items []struct {
			BusinessName string `json:"business_name"`
			Overdue      bool   `json:"overdue"`
			BalanceMinor int64  `json:"balance_due_minor"`
		} `json:"items"`
	}
	_ = json.Unmarshal(raw, &inv)
	if code != http.StatusOK || len(inv.Items) != 1 || !inv.Items[0].Overdue || inv.Items[0].BalanceMinor != 15000 || !strings.Contains(inv.Items[0].BusinessName, run) {
		t.Fatalf("overdue invoices = %d (%s)", code, raw)
	}
	// An invoice without a due date is open but never overdue.
	req, _ = http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/platform/organizations/"+orgID+"/invoices",
		strings.NewReader(`{"invoice_type":"MANUAL","currency":"AED","line_items":[{"description":"No due date","quantity":1,"unit_price_minor":5000}]}`))
	req.Header.Set("Authorization", "Bearer "+admin.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", testUUIDv7(t))
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("issue invoice without due date: %v", err)
	} else {
		res.Body.Close()
	}
	for _, filter := range []string{"OPEN", ""} {
		code, raw = hq(http.MethodGet, "/api/v1/platform/invoices?organization_id="+orgID+"&status="+filter, "")
		if code != http.StatusOK || strings.Count(string(raw), `"invoice_number"`) != 2 || !strings.Contains(string(raw), `"overdue":false`) {
			t.Fatalf("invoices status=%q = %d (%s)", filter, code, raw)
		}
	}
	if code, _ := hq(http.MethodGet, "/api/v1/platform/invoices?status=BOGUS", ""); code != http.StatusBadRequest {
		t.Fatalf("bad status filter = %d", code)
	}

	// Health checks the database and every shop's message queue.
	code, raw = hq(http.MethodGet, "/api/v1/platform/system-health", "")
	// shops_failed is not asserted: the shared test database may hold shops from aborted runs.
	if code != http.StatusOK || !strings.Contains(string(raw), `"database_ok":true`) || strings.Contains(string(raw), `"shops_checked":0`) {
		t.Fatalf("health = %d (%s)", code, raw)
	}

	// Announcement to this shop only: shop owner sees it, HQ can end it, then it disappears.
	code, raw = hq(http.MethodPost, "/api/v1/platform/announcements", `{"title":"Maintenance tonight","body":"10pm to 11pm Gulf time.","severity":"WARNING","organization_id":"`+orgID+`"}`)
	var ann struct {
		ID   string `json:"id"`
		Live bool   `json:"live"`
	}
	_ = json.Unmarshal(raw, &ann)
	if code != http.StatusCreated || !ann.Live {
		t.Fatalf("create announcement = %d (%s)", code, raw)
	}
	if code, _ := hq(http.MethodPost, "/api/v1/platform/announcements", `{"title":""}`); code != http.StatusBadRequest {
		t.Fatalf("empty title = %d", code)
	}
	_, owner := env.login(ownerEmail, "TempPass!2026Ops1", "shop", orgID)
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/announcements", owner.AccessToken, "")
	if code != http.StatusOK || !strings.Contains(string(raw), "Maintenance tonight") || strings.Contains(string(raw), orgID) {
		t.Fatalf("shop announcements = %d (%s)", code, raw)
	}
	if code, _ := env.doHTTP(http.MethodGet, "/api/v1/platform/overview", owner.AccessToken, ""); code != http.StatusForbidden && code != http.StatusUnauthorized {
		t.Fatalf("shop owner reached HQ overview: %d", code)
	}
	if code, raw := hq(http.MethodPost, "/api/v1/platform/announcements/"+ann.ID+"/end", ""); code != http.StatusOK {
		t.Fatalf("end announcement = %d (%s)", code, raw)
	}
	if code, _ := hq(http.MethodPost, "/api/v1/platform/announcements/"+ann.ID+"/end", ""); code != http.StatusNotFound {
		t.Fatalf("ending twice = %d", code)
	}
	_, raw = env.doHTTP(http.MethodGet, "/api/v1/announcements", owner.AccessToken, "")
	if strings.Contains(string(raw), "Maintenance tonight") {
		t.Fatalf("ended announcement still shown: %s", raw)
	}
	code, raw = hq(http.MethodGet, "/api/v1/platform/audit-logs?action=PLATFORM_ANNOUNCEMENT_PUBLISHED", "")
	if code != http.StatusOK || !strings.Contains(string(raw), ann.ID) {
		t.Fatalf("announcement not audited = %d (%s)", code, raw)
	}
}
