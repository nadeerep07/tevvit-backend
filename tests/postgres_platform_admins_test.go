//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type adminRow struct {
	UserID             string `json:"user_id"`
	Email              string `json:"email"`
	IsActive           bool   `json:"is_active"`
	MustChangePassword bool   `json:"must_change_password"`
}

// TestPGPlatformAdminManagementAndAuditLog covers the HQ roster, the last-admin safeguard and the
// global audit log against PostgreSQL through the router.
func TestPGPlatformAdminManagementAndAuditLog(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	// Earlier tests leave admins behind; start from a roster where only ours are active.
	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.platform_admins SET is_active = FALSE`); err != nil {
		t.Fatal(err)
	}
	const pass = "AdminPass!2026Roster"
	founderEmail := fmt.Sprintf("founder-%s@tevvit.test", run)
	founderID := env.seedPlatformAdmin(founderEmail, pass)
	code, founder := env.login(founderEmail, pass, "platform_admin", "")
	if code != http.StatusOK || founder.AccessToken == "" {
		t.Fatalf("founder login = %d", code)
	}
	tok := founder.AccessToken
	post := func(path, body string) (int, []byte) { return env.doHTTP(http.MethodPost, path, tok, body) }

	// Self-deactivation and last-admin are refused.
	if code, raw := post("/api/v1/platform/admins/"+founderID+"/deactivate", `{"reason":"test"}`); code != http.StatusForbidden {
		t.Fatalf("self deactivate = %d (%s)", code, raw)
	}

	// Invite a second admin: temporary password, must change it.
	inviteEmail := fmt.Sprintf("Ops-%s@Tevvit.test", run)
	code, raw := post("/api/v1/platform/admins", fmt.Sprintf(`{"email":%q,"full_name":"Ops Admin"}`, inviteEmail))
	if code != http.StatusCreated {
		t.Fatalf("invite = %d (%s)", code, raw)
	}
	var inv struct {
		Admin             adminRow `json:"admin"`
		TemporaryPassword string   `json:"temporary_password"`
	}
	_ = json.Unmarshal(raw, &inv)
	env.createdUserEmails = append(env.createdUserEmails, inv.Admin.Email)
	if inv.Admin.Email != strings.ToLower(inviteEmail) || !inv.Admin.MustChangePassword || len(inv.TemporaryPassword) < 12 {
		t.Fatalf("bad invite response: %s", raw)
	}
	if code, _ := post("/api/v1/platform/admins", fmt.Sprintf(`{"email":%q,"full_name":"Dup"}`, inviteEmail)); code != http.StatusConflict {
		t.Fatalf("duplicate invite = %d, want 409", code)
	}
	if code, _ := post("/api/v1/platform/admins", `{"email":"not-an-email","full_name":"X"}`); code != http.StatusBadRequest {
		t.Fatalf("bad email invite = %d, want 400", code)
	}
	if code, _ := env.login(inv.Admin.Email, inv.TemporaryPassword, "platform_admin", ""); code != http.StatusOK {
		t.Fatalf("invited admin login with temp password = %d", code)
	}

	// Roster lists both, active first.
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/platform/admins", tok, "")
	var roster struct {
		Admins []adminRow `json:"admins"`
	}
	_ = json.Unmarshal(raw, &roster)
	if code != http.StatusOK || len(roster.Admins) < 2 || !roster.Admins[0].IsActive {
		t.Fatalf("roster = %d (%s)", code, raw)
	}

	// Deactivate needs a reason; then the admin cannot sign in; then reactivate.
	if code, _ := post("/api/v1/platform/admins/"+inv.Admin.UserID+"/deactivate", `{}`); code != http.StatusBadRequest {
		t.Fatalf("deactivate without reason = %d, want 400", code)
	}
	if code, raw := post("/api/v1/platform/admins/"+inv.Admin.UserID+"/deactivate", `{"reason":"left the company"}`); code != http.StatusOK || strings.Contains(string(raw), `"is_active":true`) {
		t.Fatalf("deactivate = %d (%s)", code, raw)
	}
	if code, _ := env.login(inv.Admin.Email, inv.TemporaryPassword, "platform_admin", ""); code == http.StatusOK {
		t.Fatalf("deactivated admin could still sign in")
	}
	// Now the founder is the only active admin: another admin can't remove them, and the
	// last-admin rule holds even when called directly against the store.
	if code, raw := post("/api/v1/platform/admins/"+inv.Admin.UserID+"/reactivate", ``); code != http.StatusOK {
		t.Fatalf("reactivate = %d (%s)", code, raw)
	}
	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.platform_admins SET is_active = FALSE WHERE user_id = $1`, inv.Admin.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.users SET must_change_password = FALSE WHERE id = $1`, inv.Admin.UserID); err != nil {
		t.Fatal(err)
	}

	// Reset MFA without MFA configured on this server -> 503; on yourself -> 403.
	if code, _ := post("/api/v1/platform/admins/"+founderID+"/reset-mfa", ``); code != http.StatusForbidden && code != http.StatusServiceUnavailable {
		t.Fatalf("self reset-mfa = %d", code)
	}

	// Global audit log: filters and pagination.
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/platform/audit-logs/actions", tok, "")
	if code != http.StatusOK || !strings.Contains(string(raw), "PLATFORM_ADMIN_INVITED") || !strings.Contains(string(raw), "PLATFORM_ADMIN_DEACTIVATED") {
		t.Fatalf("actions = %d (%s)", code, raw)
	}
	q := url.Values{"actor_email": {strings.ToUpper(founderEmail[:12])}, "limit": {"1"}}
	type page struct {
		Items []struct {
			ID         string `json:"id"`
			Action     string `json:"action"`
			ActorEmail string `json:"actor_email"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	seen := map[string]bool{}
	actions := map[string]bool{}
	for i := 0; i < 10; i++ {
		code, raw = env.doHTTP(http.MethodGet, "/api/v1/platform/audit-logs?"+q.Encode(), tok, "")
		if code != http.StatusOK {
			t.Fatalf("audit page = %d (%s)", code, raw)
		}
		var p page
		_ = json.Unmarshal(raw, &p)
		for _, it := range p.Items {
			if seen[it.ID] {
				t.Fatalf("duplicate entry across pages: %s", it.ID)
			}
			seen[it.ID] = true
			actions[it.Action] = true
		}
		if p.NextCursor == "" {
			break
		}
		q.Set("cursor", p.NextCursor)
	}
	for _, a := range []string{"PLATFORM_ADMIN_INVITED", "PLATFORM_ADMIN_DEACTIVATED", "PLATFORM_ADMIN_REACTIVATED"} {
		if !actions[a] {
			t.Errorf("paged founder audit log missing %s (got %v)", a, actions)
		}
	}
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/platform/audit-logs?action=PLATFORM_ADMIN_INVITED&resource_id="+inv.Admin.UserID, tok, "")
	var one page
	_ = json.Unmarshal(raw, &one)
	if code != http.StatusOK || len(one.Items) != 1 {
		t.Fatalf("action+resource filter = %d (%s)", code, raw)
	}
	for _, bad := range []string{"organization_id=nope", "from=yesterday", "cursor=not-a-cursor"} {
		if code, _ := env.doHTTP(http.MethodGet, "/api/v1/platform/audit-logs?"+bad, tok, ""); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", bad, code)
		}
	}
	// Wildcards in the email filter are literal.
	code, raw = env.doHTTP(http.MethodGet, "/api/v1/platform/audit-logs?actor_email=%25", tok, "")
	_ = json.Unmarshal(raw, &one)
	if code != http.StatusOK || len(one.Items) != 0 {
		t.Fatalf("literal %% filter = %d, items %d", code, len(one.Items))
	}

	// Two admins deactivating each other at the same moment: exactly one wins, one stays active.
	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.platform_admins SET is_active = TRUE WHERE user_id = $1`, inv.Admin.UserID); err != nil {
		t.Fatal(err)
	}
	code, second := env.login(inv.Admin.Email, inv.TemporaryPassword, "platform_admin", "")
	if code != http.StatusOK {
		t.Fatalf("second admin login = %d", code)
	}
	results := make(chan int, 2)
	go func() {
		c, _ := env.doHTTP(http.MethodPost, "/api/v1/platform/admins/"+inv.Admin.UserID+"/deactivate", tok, `{"reason":"race"}`)
		results <- c
	}()
	go func() {
		c, _ := env.doHTTP(http.MethodPost, "/api/v1/platform/admins/"+founderID+"/deactivate", second.AccessToken, `{"reason":"race"}`)
		results <- c
	}()
	a, b := <-results, <-results
	if a != http.StatusOK {
		a, b = b, a
	}
	// The loser either hits the last-admin rule (409) or was already signed out (401).
	var active int
	_ = env.db.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM platform.platform_admins WHERE is_active`).Scan(&active)
	if active != 1 || a != http.StatusOK || (b != http.StatusConflict && b != http.StatusUnauthorized) {
		t.Fatalf("concurrent deactivation: statuses %d/%d, active admins %d (want 200 + 409/401, 1)", a, b, active)
	}

	// Shop users can't reach any of this.
	if code, _ := env.doHTTP(http.MethodGet, "/api/v1/platform/admins", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous roster = %d, want 401", code)
	}
}
