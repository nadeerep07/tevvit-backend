package transport

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func lockoutHandler(okPassword string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), `"password":"`+okPassword+`"`) {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
}

func doLogin(h http.Handler, ip, email, password string) int {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	req.RemoteAddr = ip + ":5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestLoginLockoutLocksEmailAfterFailures(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	l := NewLoginLockout(LoginLockoutConfig{}).WithClock(func() time.Time { return now })
	h := l.Middleware(lockoutHandler("right"))

	for i := 0; i < 5; i++ {
		if c := doLogin(h, "203.0.113.1", "Owner@Shop.test", "wrong"); c != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, c)
		}
	}
	// Locked: even the right password is refused, from any IP, for any letter case.
	if c := doLogin(h, "198.51.100.7", "owner@shop.test", "right"); c != http.StatusTooManyRequests {
		t.Fatalf("locked account = %d, want 429", c)
	}
	// Other accounts are unaffected.
	if c := doLogin(h, "203.0.113.1", "other@shop.test", "right"); c != http.StatusOK {
		t.Fatalf("other account = %d, want 200", c)
	}
	now = now.Add(16 * time.Minute)
	if c := doLogin(h, "198.51.100.7", "owner@shop.test", "right"); c != http.StatusOK {
		t.Fatalf("after lock expiry = %d, want 200", c)
	}
}

func TestLoginLockoutSuccessResetsCountAndIPLimit(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	l := NewLoginLockout(LoginLockoutConfig{MaxFailuresPerIP: 6}).WithClock(func() time.Time { return now })
	h := l.Middleware(lockoutHandler("right"))

	for i := 0; i < 4; i++ {
		doLogin(h, "203.0.113.9", "a@shop.test", "wrong")
	}
	if c := doLogin(h, "203.0.113.50", "a@shop.test", "right"); c != http.StatusOK {
		t.Fatalf("success before limit = %d", c)
	}
	// Count restarted: 4 more failures do not lock the email.
	for i := 0; i < 4; i++ {
		doLogin(h, "203.0.113.50", "a@shop.test", "wrong")
	}
	if c := doLogin(h, "203.0.113.51", "a@shop.test", "right"); c != http.StatusOK {
		t.Fatalf("email should not be locked after reset, got %d", c)
	}
	// IP spraying many accounts is locked by the per-IP limit (6, set above; 4 already used from .9).
	doLogin(h, "203.0.113.9", "b@shop.test", "wrong")
	doLogin(h, "203.0.113.9", "c@shop.test", "wrong")
	if c := doLogin(h, "203.0.113.9", "d@shop.test", "right"); c != http.StatusTooManyRequests {
		t.Fatalf("spraying IP = %d, want 429", c)
	}
}
