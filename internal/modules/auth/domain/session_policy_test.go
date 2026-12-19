package domain

import (
	"errors"
	"testing"
	"time"
)

func TestDefaultSessionPolicies(t *testing.T) {
	policies := DefaultSessionPolicies()
	want := map[SessionPolicyKey]SessionPolicy{
		SessionPolicyHQ:              {5 * time.Minute, 10 * time.Minute, 4 * time.Hour, 0, false},
		SessionPolicyOwner:           {10 * time.Minute, 15 * time.Minute, 8 * time.Hour, 0, true},
		SessionPolicyWorkspace:       {15 * time.Minute, 2 * time.Hour, 12 * time.Hour, 10 * time.Second, true},
		SessionPolicyWorkspaceDevice: {15 * time.Minute, 7 * 24 * time.Hour, 30 * 24 * time.Hour, 10 * time.Second, true},
		SessionPolicyMobile:          {15 * time.Minute, 30 * time.Minute, 12 * time.Hour, 0, false},
	}
	if err := policies.Validate(); err != nil {
		t.Fatalf("default policy validation: %v", err)
	}
	for key, expected := range want {
		if got := policies[key]; got != expected {
			t.Errorf("policy %q = %+v, want %+v", key, got, expected)
		}
	}
}

func TestSessionExpiryErrorBoundaries(t *testing.T) {
	created := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	policy := SessionPolicy{AccessTokenTTL: time.Minute, IdleTimeout: 10 * time.Minute, AbsoluteTimeout: time.Hour}
	session := Session{
		CreatedAt:         created,
		ExpiresAt:         created.Add(time.Hour),
		AbsoluteExpiresAt: created.Add(time.Hour),
		LastActivityAt:    created,
	}
	if err := session.ExpiryError(created.Add(9*time.Minute), policy); err != nil {
		t.Fatalf("session should be active before idle boundary: %v", err)
	}
	if err := session.ExpiryError(created.Add(10*time.Minute), policy); !errors.Is(err, ErrSessionIdleExpired) {
		t.Fatalf("idle boundary error = %v, want ErrSessionIdleExpired", err)
	}
	session.LastActivityAt = created.Add(55 * time.Minute)
	if err := session.ExpiryError(created.Add(time.Hour), policy); !errors.Is(err, ErrSessionAbsoluteExpired) {
		t.Fatalf("absolute boundary error = %v, want ErrSessionAbsoluteExpired", err)
	}
}

func TestSessionPoliciesRejectInvalidLimits(t *testing.T) {
	policies := DefaultSessionPolicies()
	bad := policies[SessionPolicyHQ]
	bad.IdleTimeout = bad.AccessTokenTTL - time.Second
	policies[SessionPolicyHQ] = bad
	if err := policies.Validate(); err == nil {
		t.Fatal("expected access-token lifetime longer than idle timeout to be rejected")
	}
}
