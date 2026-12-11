package domain

import (
	"strings"
	"testing"
	"time"
)

func TestTrackingTokenHashingAndApprovalNonce(t *testing.T) {
	raw := "super-secret-256-bit-token-sample"
	hash := HashToken(raw)
	if len(hash) != 64 {
		t.Fatalf("HashToken length = %d, want 64 hex chars", len(hash))
	}
	if hash == raw {
		t.Fatal("token hash must not equal raw token")
	}

	nonceV1 := ComputeApprovalNonce(hash, "q-1", 1)
	nonceV2 := ComputeApprovalNonce(hash, "q-1", 2)
	if nonceV1 == nonceV2 {
		t.Fatal("approval nonces for different quotation versions must differ")
	}
	if !VerifyApprovalNonce(hash, "q-1", 1, nonceV1) {
		t.Fatal("expected valid nonce verification for v1")
	}
	if VerifyApprovalNonce(hash, "q-1", 2, nonceV1) {
		t.Fatal("v1 nonce must NOT validate against v2")
	}

	now := time.Now().UTC()
	tok := TrackingToken{
		TokenHash: hash,
		ExpiresAt: now.Add(time.Hour),
	}
	if !tok.IsActive(now) {
		t.Fatal("expected token to be active")
	}
	if tok.IsActive(now.Add(2 * time.Hour)) {
		t.Fatal("expected expired token to be inactive")
	}
	rev := now
	tok.RevokedAt = &rev
	if tok.IsActive(now) {
		t.Fatal("expected revoked token to be inactive")
	}
}

func TestBuildWhatsAppShareURL(t *testing.T) {
	u := BuildWhatsAppShareURL("+971 50-123-4567", "Track AME-000001")
	if !strings.HasPrefix(u, "https://wa.me/971501234567?text=") {
		t.Fatalf("unexpected wa.me url: %q", u)
	}
	if !strings.Contains(u, "AME-000001") {
		t.Fatalf("expected encoded message in wa.me url: %q", u)
	}
}
