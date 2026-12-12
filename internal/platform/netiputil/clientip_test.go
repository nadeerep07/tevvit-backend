package netiputil

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseTrustedProxies(t *testing.T) {
	t.Run("empty input returns nil slice and no error", func(t *testing.T) {
		got, err := ParseTrustedProxies(nil)
		if err != nil {
			t.Fatalf("ParseTrustedProxies(nil) error = %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("len(got) = %d, want 0", len(got))
		}
	})

	t.Run("parses IPv4, IPv6, and CIDR ranges", func(t *testing.T) {
		got, err := ParseTrustedProxies([]string{"127.0.0.1", "10.0.0.0/8", "::1", "2001:db8::/32"})
		if err != nil {
			t.Fatalf("ParseTrustedProxies() error = %v", err)
		}
		if len(got) != 4 {
			t.Fatalf("len(got) = %d, want 4", len(got))
		}
	})

	t.Run("rejects malformed IP or CIDR fail-fast", func(t *testing.T) {
		for _, bad := range []string{"not-an-ip", "10.0.0.0/99", "256.1.1.1", "10.0.0.0/"} {
			if _, err := ParseTrustedProxies([]string{bad}); err == nil {
				t.Errorf("ParseTrustedProxies(%q) expected error, got nil", bad)
			}
		}
	})
}

func TestClientIP(t *testing.T) {
	trusted, err := ParseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.1", "::1", "fc00::/7"})
	if err != nil {
		t.Fatalf("ParseTrustedProxies: %v", err)
	}

	t.Run("no trusted proxies ignores X-Forwarded-For", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "198.51.100.10:54321"
		req.Header.Set("X-Forwarded-For", "203.0.113.99")

		if got := ClientIP(req, nil); got != "198.51.100.10" {
			t.Fatalf("ClientIP() = %q, want 198.51.100.10", got)
		}
	})

	t.Run("untrusted peer with spoofed XFF ignores XFF completely", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "198.51.100.25:44321"
		req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.0.2")

		if got := ClientIP(req, trusted); got != "198.51.100.25" {
			t.Fatalf("ClientIP() = %q, want 198.51.100.25", got)
		}
	})

	t.Run("trusted proxy with single-hop XFF resolves client IP", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Header.Set("X-Forwarded-For", "203.0.113.42")

		if got := ClientIP(req, trusted); got != "203.0.113.42" {
			t.Fatalf("ClientIP() = %q, want 203.0.113.42", got)
		}
	})

	t.Run("trusted proxy with multi-hop XFF returns right-most untrusted IP", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "10.0.1.5:44321"
		// Attacker injected 1.2.3.4 on the left; edge proxy saw real client 203.0.113.42; internal proxy 10.0.0.2 forwarded.
		req.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.42, 10.0.0.2")

		if got := ClientIP(req, trusted); got != "203.0.113.42" {
			t.Fatalf("ClientIP() = %q, want 203.0.113.42", got)
		}
	})

	t.Run("handles IPv6 RemoteAddr with port and IPv6 XFF", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/public/track/tok", nil)
		req.RemoteAddr = "[::1]:54321"
		req.Header.Set("X-Forwarded-For", "2001:db8::55, fd00::1")

		if got := ClientIP(req, trusted); got != "2001:db8::55" {
			t.Fatalf("ClientIP() = %q, want 2001:db8::55", got)
		}
	})

	t.Run("handles bare IPv4 and IPv6 RemoteAddr without port", func(t *testing.T) {
		req4 := httptest.NewRequest(http.MethodGet, "/", nil)
		req4.RemoteAddr = "198.51.100.7"
		if got := ClientIP(req4, nil); got != "198.51.100.7" {
			t.Fatalf("ClientIP(bare v4) = %q, want 198.51.100.7", got)
		}

		req6 := httptest.NewRequest(http.MethodGet, "/", nil)
		req6.RemoteAddr = "2001:db8::99"
		if got := ClientIP(req6, nil); got != "2001:db8::99" {
			t.Fatalf("ClientIP(bare v6) = %q, want 2001:db8::99", got)
		}
	})

	t.Run("malformed XFF from trusted proxy falls back to direct peer", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "10.0.1.5:44321"
		req.Header.Set("X-Forwarded-For", "garbage-header, 10.0.0.2")

		if got := ClientIP(req, trusted); got != "10.0.1.5" {
			t.Fatalf("ClientIP(malformed XFF) = %q, want 10.0.1.5", got)
		}
	})

	t.Run("empty XFF from trusted proxy falls back to direct peer", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "10.0.1.5:44321"

		if got := ClientIP(req, trusted); got != "10.0.1.5" {
			t.Fatalf("ClientIP(empty XFF) = %q, want 10.0.1.5", got)
		}
	})
}
