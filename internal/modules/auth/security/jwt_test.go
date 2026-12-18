package security

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

func TestJWTSigner_IssueAndVerify(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	signer, err := NewJWTSigner("super-secret-signing-key-at-least-32-chars", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}
	signer.WithClock(func() time.Time { return now })

	in := domain.Identity{
		UserID:               "user-123",
		SessionID:            "sess-456",
		Audience:             domain.AudienceShop,
		ActiveOrganizationID: "org-789",
		Role:                 domain.RoleOwner,
	}

	tok, expSec, err := signer.Issue(in)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if expSec != 900 {
		t.Fatalf("expiresInSeconds = %d, want 900", expSec)
	}

	got, err := signer.Verify(tok)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if got.UserID != in.UserID ||
		got.SessionID != in.SessionID ||
		got.Audience != in.Audience ||
		got.ActiveOrganizationID != in.ActiveOrganizationID ||
		got.Role != in.Role {
		t.Fatalf("Verify() identity mismatch: got %+v, want %+v", got, in)
	}
	if !got.HasPermission(domain.PermWorkOrdersCreate) {
		t.Fatalf("expected OWNER identity to have work_orders:create permission")
	}
}

func TestJWTSigner_ExpiredToken(t *testing.T) {
	current := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	signer, err := NewJWTSigner("super-secret-signing-key-at-least-32-chars", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}
	signer.WithClock(func() time.Time { return current })

	tok, _, err := signer.Issue(domain.Identity{
		UserID:               "user-1",
		SessionID:            "sess-1",
		Audience:             domain.AudienceShop,
		ActiveOrganizationID: "org-1",
		Role:                 domain.RoleTechnician,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	// Advance clock by 15 minutes (at or past exp)
	current = current.Add(15 * time.Minute)
	_, err = signer.Verify(tok)
	if !errors.Is(err, domain.ErrTokenExpired) {
		t.Fatalf("Verify() after expiration err = %v, want ErrTokenExpired", err)
	}
}

func TestJWTSigner_UsesSessionPolicyTTL(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	signer, err := NewJWTSigner("super-secret-signing-key-at-least-32-chars", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}
	signer.WithClock(func() time.Time { return now })
	signer.WithAccessTokenTTLResolver(func(identity domain.Identity) time.Duration {
		if identity.SessionPolicyKey == domain.SessionPolicyHQ {
			return 5 * time.Minute
		}
		return 15 * time.Minute
	})
	token, expiresIn, err := signer.Issue(domain.Identity{
		UserID:           "admin-1",
		SessionID:        "session-1",
		Audience:         domain.AudiencePlatformAdmin,
		Role:             domain.RolePlatformAdmin,
		SessionPolicyKey: domain.SessionPolicyHQ,
	})
	if err != nil {
		t.Fatalf("Issue(): %v", err)
	}
	if expiresIn != 300 {
		t.Fatalf("HQ expires_in_seconds = %d, want 300", expiresIn)
	}
	now = now.Add(5 * time.Minute)
	if _, err := signer.Verify(token); !errors.Is(err, domain.ErrTokenExpired) {
		t.Fatalf("HQ token at 5m = %v, want ErrTokenExpired", err)
	}
}

func TestJWTSigner_TamperedSignatureAndAlgNoneRejected(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	signer, err := NewJWTSigner("super-secret-signing-key-at-least-32-chars", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner() error = %v", err)
	}
	signer.WithClock(func() time.Time { return now })

	tok, _, err := signer.Issue(domain.Identity{
		UserID:               "user-1",
		SessionID:            "sess-1",
		Audience:             domain.AudienceShop,
		ActiveOrganizationID: "org-1",
		Role:                 domain.RoleReceptionist,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}

	// 1. Tamper with signature
	parts := strings.Split(tok, ".")
	tampered := parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-2] + "AA"
	if _, err := signer.Verify(tampered); !errors.Is(err, domain.ErrInvalidToken) {
		t.Fatalf("tampered signature err = %v, want ErrInvalidToken", err)
	}

	// 2. Different signing secret
	otherSigner, _ := NewJWTSigner("different-secret-key-at-least-32-characters", 15*time.Minute)
	otherSigner.WithClock(func() time.Time { return now })
	if _, err := otherSigner.Verify(tok); !errors.Is(err, domain.ErrInvalidToken) {
		t.Fatalf("wrong secret err = %v, want ErrInvalidToken", err)
	}

	// 3. Reject alg: none unsigned token
	noneHeader := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	noneToken := noneHeader + "." + parts[1] + "."
	if _, err := signer.Verify(noneToken); !errors.Is(err, domain.ErrInvalidToken) {
		t.Fatalf("alg:none token err = %v, want ErrInvalidToken", err)
	}
}
