package domain

import (
	"errors"
	"time"
)

// SessionPolicyKey identifies the trusted application session profile selected by
// the authentication transport. It is persisted across refresh-token rotation.
type SessionPolicyKey string

const (
	SessionPolicyHQ        SessionPolicyKey = "hq"
	SessionPolicyOwner     SessionPolicyKey = "owner_admin"
	SessionPolicyWorkspace SessionPolicyKey = "workspace"
	// SessionPolicyWorkspaceDevice is Workspace on a staff member's own device, chosen at sign-in.
	SessionPolicyWorkspaceDevice SessionPolicyKey = "workspace_device"
	SessionPolicyMobile          SessionPolicyKey = "mobile"
)

// SessionPolicy bounds access tokens, inactivity, and total authenticated time.
type SessionPolicy struct {
	AccessTokenTTL  time.Duration
	IdleTimeout     time.Duration
	AbsoluteTimeout time.Duration
	// RotationGrace accepts a refresh token again for this long after it was replaced, so a page
	// reloaded twice quickly stays signed in. Zero treats every second use as a stolen token.
	RotationGrace time.Duration
	// PhoneBrowser marks web apps people use in a phone browser or from the home screen. There a
	// refresh may lose its answer when the signal drops, and an iPhone starts a home screen app with
	// a copy of the browser's cookies. Both are handled instead of being treated as a stolen token.
	PhoneBrowser bool
}

// SessionPolicies holds the application-specific session limits.
type SessionPolicies map[SessionPolicyKey]SessionPolicy

// DefaultSessionPolicies returns the founder-approved session limits.
func DefaultSessionPolicies() SessionPolicies {
	return SessionPolicies{
		SessionPolicyHQ:              {AccessTokenTTL: 5 * time.Minute, IdleTimeout: 10 * time.Minute, AbsoluteTimeout: 4 * time.Hour},
		SessionPolicyOwner:           {AccessTokenTTL: 10 * time.Minute, IdleTimeout: 15 * time.Minute, AbsoluteTimeout: 8 * time.Hour, PhoneBrowser: true},
		SessionPolicyWorkspace:       {AccessTokenTTL: 15 * time.Minute, IdleTimeout: 2 * time.Hour, AbsoluteTimeout: 12 * time.Hour, RotationGrace: 10 * time.Second, PhoneBrowser: true},
		SessionPolicyWorkspaceDevice: {AccessTokenTTL: 15 * time.Minute, IdleTimeout: 7 * 24 * time.Hour, AbsoluteTimeout: 30 * 24 * time.Hour, RotationGrace: 10 * time.Second, PhoneBrowser: true},
		SessionPolicyMobile:          {AccessTokenTTL: 15 * time.Minute, IdleTimeout: 30 * time.Minute, AbsoluteTimeout: 12 * time.Hour},
	}
}

// Validate rejects incomplete or unsafe policy configurations.
func (p SessionPolicies) Validate() error {
	for _, key := range []SessionPolicyKey{SessionPolicyHQ, SessionPolicyOwner, SessionPolicyWorkspace, SessionPolicyWorkspaceDevice, SessionPolicyMobile} {
		policy, ok := p[key]
		if !ok || policy.AccessTokenTTL <= 0 || policy.IdleTimeout <= 0 || policy.AbsoluteTimeout <= 0 {
			return errors.New("all session policies require positive access, idle, and absolute limits")
		}
		if policy.AccessTokenTTL > policy.IdleTimeout || policy.IdleTimeout > policy.AbsoluteTimeout {
			return errors.New("session policy must satisfy access token <= idle <= absolute timeout")
		}
	}
	return nil
}

// For returns a policy, falling back to workspace only for an empty legacy key.
func (p SessionPolicies) For(key SessionPolicyKey) (SessionPolicy, bool) {
	if key == "" {
		key = SessionPolicyWorkspace
	}
	policy, ok := p[key]
	return policy, ok
}
