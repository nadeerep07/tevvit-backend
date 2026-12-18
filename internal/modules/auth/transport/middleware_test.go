package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

type activityRecordingSessionValidator struct {
	qualifying []bool
}

func (v *activityRecordingSessionValidator) ValidateSession(context.Context, string) error {
	return nil
}

func (v *activityRecordingSessionValidator) ValidateSessionActivity(_ context.Context, _ string, qualifying bool) error {
	v.qualifying = append(v.qualifying, qualifying)
	return nil
}

func TestAuthenticate_OnlyExplicitUserActivityAdvancesIdleClock(t *testing.T) {
	signer, err := security.NewJWTSigner("middleware-test-secret-key-at-least-32-bytes", time.Minute)
	if err != nil {
		t.Fatalf("NewJWTSigner(): %v", err)
	}
	token, _, err := signer.Issue(domain.Identity{
		UserID:    "user-1",
		SessionID: "session-1",
		Audience:  domain.AudienceShop,
		Role:      domain.RoleTechnician,
	})
	if err != nil {
		t.Fatalf("Issue(): %v", err)
	}
	sessions := &activityRecordingSessionValidator{}
	handler := Authenticate(signer, sessions)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	// Background polling uses an ordinary read and cannot advance the idle clock.
	poll := httptest.NewRequest(http.MethodGet, "/api/v1/organization/notifications", nil)
	poll.Header.Set("Authorization", "Bearer "+token)
	poll.Header.Set("X-Tevvit-Activity-At", "2099-01-01T00:00:00Z") // arbitrary client time is ignored
	pollRec := httptest.NewRecorder()
	handler.ServeHTTP(pollRec, poll)
	if pollRec.Code != http.StatusNoContent {
		t.Fatalf("poll status = %d, want 204", pollRec.Code)
	}

	// User-initiated reads use a boolean intent hint; the backend records server time.
	userRead := httptest.NewRequest(http.MethodGet, "/api/v1/work-orders", nil)
	userRead.Header.Set("Authorization", "Bearer "+token)
	userRead.Header.Set(UserActivityHeaderName, "1")
	userRec := httptest.NewRecorder()
	handler.ServeHTTP(userRec, userRead)
	if userRec.Code != http.StatusNoContent {
		t.Fatalf("user read status = %d, want 204", userRec.Code)
	}

	if len(sessions.qualifying) != 2 || sessions.qualifying[0] || !sessions.qualifying[1] {
		t.Fatalf("qualifying activity calls = %v, want [false true]", sessions.qualifying)
	}
}

func TestSessionPolicyForRequestScopesApplicationAndAudience(t *testing.T) {
	ownerReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	ownerReq.Header.Set(AppScopeHeaderName, "owner-admin")
	if got := sessionPolicyForRequest(ownerReq, domain.AudienceShop, "web"); got != domain.SessionPolicyOwner {
		t.Fatalf("owner-admin policy = %q, want %q", got, domain.SessionPolicyOwner)
	}
	workspaceReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	workspaceReq.Header.Set(AppScopeHeaderName, "shop-web")
	if got := sessionPolicyForRequest(workspaceReq, domain.AudienceShop, "web"); got != domain.SessionPolicyWorkspace {
		t.Fatalf("workspace policy = %q, want %q", got, domain.SessionPolicyWorkspace)
	}
	if got := sessionPolicyForRequest(workspaceReq, domain.AudienceShop, "mobile"); got != domain.SessionPolicyMobile {
		t.Fatalf("mobile policy = %q, want %q", got, domain.SessionPolicyMobile)
	}
	if got := sessionPolicyForRequest(ownerReq, domain.AudiencePlatformAdmin, "mobile"); got != domain.SessionPolicyHQ {
		t.Fatalf("platform audience policy = %q, want %q", got, domain.SessionPolicyHQ)
	}
}
