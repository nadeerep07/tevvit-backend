//go:build integration

package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
)

func TestPGSessionSecurity_BoundedLifecycleRotationActivityAndReplay(t *testing.T) {
	run := strings.ReplaceAll(testUUIDv7(t), "-", "")[:8]
	adminEmail := fmt.Sprintf("session-s1-%s@tevvit.test", run)
	const adminPassword = "AdminPass!SessionS1"
	env := setupPhaseBTestEnv(t, nil, false)
	adminID := env.seedPlatformAdmin(adminEmail, adminPassword)

	type loginResponse struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		ExpiresInSeconds int    `json:"expires_in_seconds"`
		SessionExpiresAt string `json:"session_expires_at"`
		IdleExpiresAt    string `json:"idle_expires_at"`
	}
	login := func() loginResponse {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"email": adminEmail, "password": adminPassword, "audience": "platform_admin", "client_type": "mobile"})
		code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/login", "", string(body))
		var out loginResponse
		if err := json.Unmarshal(raw, &out); err != nil || code != http.StatusOK {
			t.Fatalf("HQ login = %d %s (decode error %v)", code, raw, err)
		}
		return out
	}
	type sessionRow struct {
		ID           string
		FamilyID     string
		CreatedAt    time.Time
		AbsoluteAt   time.Time
		LastActivity time.Time
		ExpiresAt    time.Time
		Policy       string
		TokenHash    string
		RevokedAt    *time.Time
	}
	readSession := func(refreshToken string) sessionRow {
		t.Helper()
		var row sessionRow
		err := env.db.QueryRowContext(env.ctx, `
SELECT id::text, token_family_id::text, created_at, absolute_expires_at, last_activity_at,
       expires_at, policy_key, refresh_token_hash, revoked_at
FROM platform.sessions WHERE refresh_token_hash = $1`, security.HashRefreshToken(refreshToken)).
			Scan(&row.ID, &row.FamilyID, &row.CreatedAt, &row.AbsoluteAt, &row.LastActivity, &row.ExpiresAt, &row.Policy, &row.TokenHash, &row.RevokedAt)
		if err != nil {
			t.Fatalf("read session row: %v", err)
		}
		return row
	}
	postRefresh := func(token string) (int, []byte) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"refresh_token": token})
		return env.doHTTP(http.MethodPost, "/api/v1/auth/refresh", "", string(body))
	}
	requestWithActivity := func(path, accessToken string, marked bool) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(env.ctx, http.MethodGet, env.server.URL+path, nil)
		if err != nil {
			t.Fatalf("build authenticated request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
		if marked {
			req.Header.Set("X-Tevvit-User-Activity", "1")
			req.Header.Set("X-Tevvit-Activity-At", "2099-01-01T00:00:00Z")
		}
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatalf("authenticated request: %v", err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	first := login()
	if first.ExpiresInSeconds != 300 {
		t.Fatalf("HQ access lifetime = %d seconds, want 300", first.ExpiresInSeconds)
	}
	initial := readSession(first.RefreshToken)
	if initial.Policy != "hq" || initial.AbsoluteAt.Sub(initial.CreatedAt) > 4*time.Hour || initial.AbsoluteAt.Sub(initial.CreatedAt) < 4*time.Hour-time.Second {
		t.Fatalf("HQ session policy/deadline = %q / %s after create, want hq / 4h", initial.Policy, initial.AbsoluteAt.Sub(initial.CreatedAt))
	}
	if initial.TokenHash == first.RefreshToken || initial.TokenHash != security.HashRefreshToken(first.RefreshToken) {
		t.Fatal("refresh token is not stored solely as its SHA-256 hash")
	}
	if _, err := time.Parse(time.RFC3339, first.SessionExpiresAt); err != nil {
		t.Fatalf("session expiry metadata is invalid: %v", err)
	}

	// Ordinary GET polling must not advance server activity; only an explicit
	// user-activity intent advances it using server time, never a client timestamp.
	if code, raw := requestWithActivity("/api/v1/me", first.AccessToken, false); code != http.StatusOK {
		t.Fatalf("unmarked polling request = %d %s", code, raw)
	}
	noTouch := readSession(first.RefreshToken)
	if !noTouch.LastActivity.Equal(initial.LastActivity) {
		t.Fatalf("background poll advanced activity: %s -> %s", initial.LastActivity, noTouch.LastActivity)
	}
	sessionRepo, err := postgres.NewSessionRepo(env.db)
	if err != nil {
		t.Fatalf("construct session repo: %v", err)
	}
	touched, err := sessionRepo.TouchActivity(env.ctx, noTouch.ID, time.Now().UTC(), 10*time.Minute)
	if err != nil || !touched {
		t.Fatalf("direct TouchActivity touched=%v err=%v row=%+v", touched, err, noTouch)
	}
	if code, raw := requestWithActivity("/api/v1/me", first.AccessToken, true); code != http.StatusOK {
		t.Fatalf("marked user read = %d %s", code, raw)
	}
	active := readSession(first.RefreshToken)
	if !active.LastActivity.After(initial.LastActivity) {
		t.Fatalf("qualified user request did not advance activity: before=%s after=%s", initial.LastActivity, active.LastActivity)
	}

	refreshCode, refreshRaw := postRefresh(first.RefreshToken)
	var refreshed loginResponse
	if err := json.Unmarshal(refreshRaw, &refreshed); err != nil || refreshCode != http.StatusOK {
		t.Fatalf("refresh = %d %s (decode error %v)", refreshCode, refreshRaw, err)
	}
	rotated := readSession(refreshed.RefreshToken)
	if rotated.FamilyID != initial.FamilyID || !rotated.AbsoluteAt.Equal(initial.AbsoluteAt) || !rotated.LastActivity.Equal(active.LastActivity) {
		t.Fatalf("rotation changed family/deadline/activity: before=%+v after=%+v", initial, rotated)
	}
	if code, raw := postRefresh(first.RefreshToken); code != http.StatusUnauthorized || !bytes.Contains(raw, []byte("REFRESH_TOKEN_REUSED")) {
		t.Fatalf("replayed refresh token = %d %s, want 401 REFRESH_TOKEN_REUSED", code, raw)
	}
	if code, raw := requestWithActivity("/api/v1/me", refreshed.AccessToken, false); code != http.StatusUnauthorized || !bytes.Contains(raw, []byte("SESSION_REVOKED")) {
		t.Fatalf("rotated session after replay = %d %s, want 401 SESSION_REVOKED", code, raw)
	}

	idleLogin := login()
	idleRow := readSession(idleLogin.RefreshToken)
	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.sessions SET last_activity_at = NOW() - INTERVAL '11 minutes' WHERE id = $1`, idleRow.ID); err != nil {
		t.Fatalf("expire idle session fixture: %v", err)
	}
	if code, raw := requestWithActivity("/api/v1/me", idleLogin.AccessToken, false); code != http.StatusUnauthorized || !bytes.Contains(raw, []byte("SESSION_IDLE_EXPIRED")) {
		t.Fatalf("idle session request = %d %s, want 401 SESSION_IDLE_EXPIRED", code, raw)
	}
	if code, raw := postRefresh(idleLogin.RefreshToken); code != http.StatusUnauthorized || !bytes.Contains(raw, []byte("SESSION_IDLE_EXPIRED")) {
		t.Fatalf("idle session refresh = %d %s, want 401 SESSION_IDLE_EXPIRED", code, raw)
	}

	absoluteLogin := login()
	absoluteRow := readSession(absoluteLogin.RefreshToken)
	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.sessions SET created_at = NOW() - INTERVAL '5 hours', absolute_expires_at = NOW() - INTERVAL '1 second' WHERE id = $1`, absoluteRow.ID); err != nil {
		t.Fatalf("expire absolute session fixture: %v", err)
	}
	if code, raw := requestWithActivity("/api/v1/me", absoluteLogin.AccessToken, true); code != http.StatusUnauthorized || !bytes.Contains(raw, []byte("SESSION_ABSOLUTE_EXPIRED")) {
		t.Fatalf("absolute session request = %d %s, want 401 SESSION_ABSOLUTE_EXPIRED", code, raw)
	}
	if code, raw := postRefresh(absoluteLogin.RefreshToken); code != http.StatusUnauthorized || !bytes.Contains(raw, []byte("SESSION_ABSOLUTE_EXPIRED")) {
		t.Fatalf("absolute session refresh = %d %s, want 401 SESSION_ABSOLUTE_EXPIRED", code, raw)
	}
	_ = adminID // The seeded user is tracked by setupPhaseBTestEnv cleanup.
}

// The same rules against real PostgreSQL: Workspace survives a quick double refresh, also when both
// arrive at once; a late replay ends the sign-in; signing out is final.
func TestPGSessionSecurity_WorkspaceQuickDoubleRefresh(t *testing.T) {
	env, _ := setupPhaseCTestEnv(t, "none", "mock")
	shop := newShop(t, env, "doublerefresh")
	var email string
	if err := env.db.QueryRowContext(env.ctx, `SELECT u.email FROM platform.users u JOIN platform.organization_memberships m ON m.user_id = u.id WHERE m.organization_id = $1`, shop.orgID).Scan(&email); err != nil {
		t.Fatal(err)
	}
	type tokens struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Idle    string `json:"idle_expires_at"`
	}
	login := func() (out tokens) {
		t.Helper()
		body := fmt.Sprintf(`{"email":%q,"password":"PermPass!2026Msg1","audience":"shop","organization_id":%q,"client_type":"mobile"}`, email, shop.orgID)
		code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/login", "", body)
		if code != http.StatusOK {
			t.Fatalf("login = %d %s", code, raw)
		}
		_ = json.Unmarshal(raw, &out)
		if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.sessions SET policy_key = 'workspace' WHERE refresh_token_hash = $1`, security.HashRefreshToken(out.Refresh)); err != nil {
			t.Fatal(err)
		}
		return out
	}
	refresh := func(token string) (code int, out tokens) {
		code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/refresh", "", fmt.Sprintf(`{"refresh_token":%q}`, token))
		_ = json.Unmarshal(raw, &out)
		return code, out
	}
	me := func(tok tokens) int {
		code, _ := env.doHTTP(http.MethodGet, "/api/v1/me", tok.Access, "")
		return code
	}

	start := login()
	type result struct {
		code int
		tok  tokens
	}
	both := make(chan result, 2)
	for range 2 {
		go func() {
			code, tok := refresh(start.Refresh)
			both <- result{code, tok}
		}()
	}
	a, b := <-both, <-both
	if a.code != http.StatusOK || b.code != http.StatusOK || me(a.tok) != http.StatusOK || me(b.tok) != http.StatusOK {
		t.Fatalf("double refresh = %d and %d, want both signed in", a.code, b.code)
	}
	if idle, err := time.Parse(time.RFC3339, a.tok.Idle); err != nil || time.Until(idle) < 119*time.Minute || time.Until(idle) > 2*time.Hour {
		t.Fatalf("idle limit ends at %q, want about two hours from now", a.tok.Idle)
	}

	if _, err := env.db.ExecContext(env.ctx, `UPDATE platform.sessions SET rotated_at = rotated_at - INTERVAL '11 seconds' WHERE refresh_token_hash = $1`, security.HashRefreshToken(start.Refresh)); err != nil {
		t.Fatal(err)
	}
	if code, _ := refresh(start.Refresh); code != http.StatusUnauthorized {
		t.Fatalf("late replay = %d, want 401", code)
	}
	if me(a.tok) != http.StatusUnauthorized || me(b.tok) != http.StatusUnauthorized {
		t.Fatal("a late replay must end every session of this sign-in")
	}

	start = login()
	_, next := refresh(start.Refresh)
	if code, raw := env.doHTTP(http.MethodPost, "/api/v1/auth/logout", next.Access, `{}`); code >= 300 {
		t.Fatalf("logout = %d %s", code, raw)
	}
	if code, _ := refresh(start.Refresh); code != http.StatusUnauthorized {
		t.Fatalf("refresh after sign-out = %d, want 401", code)
	}
}
