package security

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B test vectors (SHA-1, secret "12345678901234567890"), last 6 digits.
func TestTOTPCodeRFC6238Vectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"}
	for unix, want := range cases {
		got, err := TOTPCode(secret, TOTPStep(time.Unix(unix, 0)))
		if err != nil || got != want {
			t.Errorf("t=%d: got %q (%v), want %q", unix, got, err, want)
		}
	}
}

func TestMatchTOTPSkewAndRejects(t *testing.T) {
	secret, _ := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	prev, _ := TOTPCode(secret, TOTPStep(now)-1)
	if step, ok := MatchTOTP(secret, prev, now); !ok || step != TOTPStep(now)-1 {
		t.Fatalf("previous-step code should match with its step")
	}
	old, _ := TOTPCode(secret, TOTPStep(now)-3)
	if _, ok := MatchTOTP(secret, old, now); ok {
		t.Fatalf("code 3 steps old must not match")
	}
	if _, ok := MatchTOTP(secret, "12345", now); ok {
		t.Fatalf("short code must not match")
	}
}

func TestMFACipherRoundTripAndBinding(t *testing.T) {
	c, err := NewMFACipher(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	ct, nonce, err := c.Encrypt("user-1", "SECRETBASE32")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Decrypt("user-1", ct, nonce); err != nil || got != "SECRETBASE32" {
		t.Fatalf("round trip failed: %q %v", got, err)
	}
	if _, err := c.Decrypt("user-2", ct, nonce); err == nil {
		t.Fatalf("ciphertext must be bound to its user")
	}
	if _, err := NewMFACipher("short"); err == nil {
		t.Fatalf("short key must be rejected")
	}
	if c.HashRecoveryCode("u", "ABCDE-fghij") != c.HashRecoveryCode("u", "abcde fghij") {
		t.Fatalf("recovery code hash must ignore case, spaces and dashes")
	}
	if c.HashRecoveryCode("u", "abcde-fghij") == c.HashRecoveryCode("v", "abcde-fghij") {
		t.Fatalf("recovery code hash must be bound to its user")
	}
}

func TestRecoveryCodesFormat(t *testing.T) {
	codes, err := NewRecoveryCodes(RecoveryCodes)
	if err != nil || len(codes) != 10 {
		t.Fatalf("codes=%v err=%v", codes, err)
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || seen[c] {
			t.Fatalf("bad or duplicate code %q", c)
		}
		seen[c] = true
	}
	uri := TOTPProvisioningURI("Tevvit HQ", "a@b.com", "ABC")
	if !strings.HasPrefix(uri, "otpauth://totp/Tevvit%20HQ:a@b.com?") || !strings.Contains(uri, "secret=ABC") {
		t.Fatalf("uri = %s", uri)
	}
}
