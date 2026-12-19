package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

// Handler exposes /api/v1/auth/* and /api/v1/me endpoints aligned with openapi.v1.yaml.
type Handler struct {
	Service      *application.Service
	CookieSecure bool
	RefreshTTL   time.Duration
}

type loginRequest struct {
	Email          string          `json:"email"`
	Password       string          `json:"password"`
	Audience       domain.Audience `json:"audience,omitempty"`
	OrganizationID string          `json:"organization_id,omitempty"`
	ClientType     string          `json:"client_type,omitempty"` // "web" or "mobile"
	// RememberDevice keeps a Workspace web sign-in on this device; other apps ignore it.
	RememberDevice bool `json:"remember_device,omitempty"`
}

type refreshRequest struct {
	RefreshToken string          `json:"refresh_token"`
	Audience     domain.Audience `json:"audience,omitempty"`
	ClientType   string          `json:"client_type,omitempty"`
	// SeparateSession is sent by an iPhone home screen app on its first start.
	SeparateSession bool `json:"separate_session,omitempty"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type forgotPasswordRequest struct {
	Email    string          `json:"email"`
	Audience domain.Audience `json:"audience,omitempty"`
}

type resetPasswordRequest struct {
	Token       string          `json:"token"`
	Audience    domain.Audience `json:"audience,omitempty"`
	NewPassword string          `json:"new_password"`
}

type authResponse struct {
	AccessToken        string `json:"access_token"`
	RefreshToken       string `json:"refresh_token,omitempty"`
	ExpiresInSeconds   int    `json:"expires_in_seconds"`
	MustChangePassword bool   `json:"must_change_password"`
	SessionExpiresAt   string `json:"session_expires_at"`
	IdleExpiresAt      string `json:"idle_expires_at"`
	SessionPolicy      string `json:"session_policy"`
}

// Login handles POST /api/v1/auth/login.
func (h Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	policyKey := sessionPolicyForRequest(r, req.Audience, req.ClientType)
	if req.RememberDevice && policyKey == domain.SessionPolicyWorkspace {
		policyKey = domain.SessionPolicyWorkspaceDevice
	}
	res, err := h.Service.Login(r.Context(), application.LoginInput{
		Email:            req.Email,
		Password:         req.Password,
		Audience:         req.Audience,
		OrganizationID:   req.OrganizationID,
		SessionPolicyKey: policyKey,
	})
	if err != nil {
		writeAuthError(w, r, err)
		return
	}

	if res.MFAChallengeToken != "" {
		writeJSON(w, http.StatusOK, mfaChallengeResponse{
			MFARequired:           res.MFARequired,
			MFAEnrollmentRequired: res.MFAEnrollmentRequired,
			MFAChallengeToken:     res.MFAChallengeToken,
			MFAChallengeExpiresAt: res.MFAChallengeExpiresAt.UTC().Format(time.RFC3339),
		})
		return
	}
	h.writeSession(w, r, res, req.ClientType)
}

// mfaChallengeResponse is returned by login instead of tokens when a second factor is needed.
type mfaChallengeResponse struct {
	MFARequired           bool   `json:"mfa_required"`
	MFAEnrollmentRequired bool   `json:"mfa_enrollment_required"`
	MFAChallengeToken     string `json:"mfa_challenge_token"`
	MFAChallengeExpiresAt string `json:"mfa_challenge_expires_at"`
}

type mfaCodeRequest struct {
	ChallengeToken string `json:"mfa_challenge_token"`
	Code           string `json:"code"`
	ClientType     string `json:"client_type,omitempty"`
}

// writeSession sets the session cookies and writes the token response.
func (h Handler) writeSession(w http.ResponseWriter, r *http.Request, res application.AuthResult, clientType string) {
	refreshCookie, csrfCookie := ResolveCookieNames(r, res.Identity.Audience)
	if err := h.setAuthCookies(w, refreshCookie, csrfCookie, res.RefreshToken, res.RefreshExpiresInSeconds); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to issue session cookies.")
		return
	}

	resp := authResponse{
		AccessToken:        res.AccessToken,
		ExpiresInSeconds:   res.ExpiresInSeconds,
		MustChangePassword: res.MustChangePassword,
		SessionExpiresAt:   res.SessionExpiresAt.UTC().Format(time.RFC3339),
		IdleExpiresAt:      res.IdleExpiresAt.UTC().Format(time.RFC3339),
		SessionPolicy:      string(res.SessionPolicyKey),
	}
	if !strings.EqualFold(clientType, "web") {
		resp.RefreshToken = res.RefreshToken
	}
	writeJSON(w, http.StatusOK, resp)
}

func decodeMFARequest(w http.ResponseWriter, r *http.Request) (mfaCodeRequest, bool) {
	var req mfaCodeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil || strings.TrimSpace(req.ChallengeToken) == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request must include mfa_challenge_token.")
		return req, false
	}
	return req, true
}

// MFAVerify handles POST /api/v1/auth/mfa/verify (authenticator or recovery code).
func (h Handler) MFAVerify(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeMFARequest(w, r)
	if !ok {
		return
	}
	res, err := h.Service.VerifyMFA(r.Context(), req.ChallengeToken, req.Code, r.Header.Get("X-Request-ID"))
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.writeSession(w, r, res, req.ClientType)
}

// MFAEnroll handles POST /api/v1/auth/mfa/totp/enroll. The secret and recovery codes are shown once.
func (h Handler) MFAEnroll(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeMFARequest(w, r)
	if !ok {
		return
	}
	enr, err := h.Service.EnrollTOTP(r.Context(), req.ChallengeToken)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, enr)
}

// MFAConfirm handles POST /api/v1/auth/mfa/totp/confirm: first code -> MFA enabled -> session.
func (h Handler) MFAConfirm(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeMFARequest(w, r)
	if !ok {
		return
	}
	res, err := h.Service.ConfirmTOTP(r.Context(), req.ChallengeToken, req.Code, r.Header.Get("X-Request-ID"))
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.writeSession(w, r, res, req.ClientType)
}

func sessionPolicyForRequest(r *http.Request, audience domain.Audience, clientType string) domain.SessionPolicyKey {
	if audience == domain.AudiencePlatformAdmin {
		return domain.SessionPolicyHQ
	}
	if strings.EqualFold(strings.TrimSpace(clientType), "mobile") {
		return domain.SessionPolicyMobile
	}
	app := strings.ToLower(strings.TrimSpace(r.Header.Get(AppScopeHeaderName)))
	if app == "owner-admin" || app == "owner_admin" {
		return domain.SessionPolicyOwner
	}
	return domain.SessionPolicyWorkspace
}

// Refresh handles POST /api/v1/auth/refresh.
// Accepts refresh token from JSON body (mobile/API) or HttpOnly cookie (web, with CSRF double-submit).
func (h Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
			return
		}
	}

	scopedRefreshCookie, scopedCSRFCookie := ResolveCookieNames(r, req.Audience)
	rawToken := strings.TrimSpace(req.RefreshToken)
	usedCookie := false
	if rawToken == "" {
		cookie, err := r.Cookie(scopedRefreshCookie)
		activeCSRF := scopedCSRFCookie
		if (err != nil || strings.TrimSpace(cookie.Value) == "") && scopedRefreshCookie != RefreshCookieName {
			cookie, err = r.Cookie(RefreshCookieName)
			activeCSRF = CSRFCookieName
		}
		if err != nil || strings.TrimSpace(cookie.Value) == "" {
			writeError(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Refresh token is required.")
			return
		}
		// Enforce double-submit CSRF when authenticating refresh via ambient HttpOnly cookie.
		if _, hasBearer := extractBearerToken(r); !hasBearer {
			if !validateDoubleSubmitCSRFForCookie(r, activeCSRF) {
				writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "Missing or invalid CSRF token.")
				return
			}
		}
		rawToken = cookie.Value
		usedCookie = true
	}

	refresh := h.Service.Refresh
	if req.SeparateSession {
		refresh = h.Service.RefreshSeparate
	}
	res, err := refresh(r.Context(), rawToken)
	if err != nil {
		if errors.Is(err, domain.ErrRefreshTokenReused) || errors.Is(err, domain.ErrSessionIdleExpired) || errors.Is(err, domain.ErrSessionAbsoluteExpired) || errors.Is(err, domain.ErrTokenExpired) {
			h.clearAuthCookies(w, scopedRefreshCookie, scopedCSRFCookie)
		}
		writeAuthError(w, r, err)
		return
	}

	outRefreshCookie, outCSRFCookie := ResolveCookieNames(r, res.Identity.Audience)
	if err := h.setAuthCookies(w, outRefreshCookie, outCSRFCookie, res.RefreshToken, res.RefreshExpiresInSeconds); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to rotate session cookies.")
		return
	}

	resp := authResponse{
		AccessToken:        res.AccessToken,
		ExpiresInSeconds:   res.ExpiresInSeconds,
		MustChangePassword: res.MustChangePassword,
		SessionExpiresAt:   res.SessionExpiresAt.UTC().Format(time.RFC3339),
		IdleExpiresAt:      res.IdleExpiresAt.UTC().Format(time.RFC3339),
		SessionPolicy:      string(res.SessionPolicyKey),
	}
	if !usedCookie && !strings.EqualFold(req.ClientType, "web") {
		resp.RefreshToken = res.RefreshToken
	}

	writeJSON(w, http.StatusOK, resp)
}

// ChangePassword handles POST /api/v1/auth/change-password.
func (h Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	id, ok := IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	var req changePasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	if strings.TrimSpace(req.CurrentPassword) == "" || strings.TrimSpace(req.NewPassword) == "" {
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "current_password and new_password are required.")
		return
	}

	if err := h.Service.ChangePassword(r.Context(), id.UserID, id.SessionID, req.CurrentPassword, req.NewPassword); err != nil {
		writeAuthError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":               "password_changed",
		"must_change_password": false,
	})
}

// Logout handles POST /api/v1/auth/logout (204 No Content).
func (h Handler) Logout(w http.ResponseWriter, r *http.Request) {
	id, ok := IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	if err := h.Service.Logout(r.Context(), id.SessionID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to revoke session.")
		return
	}

	refreshCookie, csrfCookie := ResolveCookieNames(r, id.Audience)
	h.clearAuthCookies(w, refreshCookie, csrfCookie)
	w.WriteHeader(http.StatusNoContent)
}

// LogoutAll handles POST /api/v1/auth/logout-all (204 No Content).
func (h Handler) LogoutAll(w http.ResponseWriter, r *http.Request) {
	id, ok := IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	if err := h.Service.LogoutAll(r.Context(), id.UserID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to revoke user sessions.")
		return
	}

	refreshCookie, csrfCookie := ResolveCookieNames(r, id.Audience)
	h.clearAuthCookies(w, refreshCookie, csrfCookie)
	w.WriteHeader(http.StatusNoContent)
}

// LogoutOther handles POST /api/v1/auth/logout-other (204 No Content).
func (h Handler) LogoutOther(w http.ResponseWriter, r *http.Request) {
	id, ok := IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	if err := h.Service.LogoutOther(r.Context(), id.UserID, id.SessionID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to revoke other user sessions.")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// RecoveryConfig handles GET /api/v1/auth/recovery-config.
func (h Handler) RecoveryConfig(w http.ResponseWriter, _ *http.Request) {
	enabled := h.Service != nil && h.Service.EmailRecoveryEnabled()
	mode := "admin_assisted"
	msg := "Email password recovery is not configured. Please contact your organization owner or Tevvit platform administrator for assistance."
	if enabled {
		mode = "email"
		msg = "Password recovery instructions can be sent to your registered email address."
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"email_recovery_enabled": enabled,
		"recovery_mode":          mode,
		"message":                msg,
	})
}

// ForgotPassword handles POST /api/v1/auth/forgot-password.
func (h Handler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	if strings.TrimSpace(req.Email) == "" {
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "email is required.")
		return
	}

	err := h.Service.ForgotPassword(r.Context(), application.ForgotPasswordInput{
		Email:       req.Email,
		Audience:    req.Audience,
		RequestedIP: r.RemoteAddr,
		RequestID:   r.Header.Get("X-Request-ID"),
	})
	if err != nil {
		writeAuthError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "accepted",
		"message": "If an account matches this email, recovery instructions have been sent.",
	})
}

// ResetPassword handles POST /api/v1/auth/reset-password.
func (h Handler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}
	if strings.TrimSpace(req.Token) == "" || strings.TrimSpace(req.NewPassword) == "" {
		writeError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "token and new_password are required.")
		return
	}

	err := h.Service.ResetPassword(r.Context(), application.ResetPasswordInput{
		Token:       req.Token,
		Audience:    req.Audience,
		NewPassword: req.NewPassword,
		RequestID:   r.Header.Get("X-Request-ID"),
	})
	if err != nil {
		writeAuthError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":               "password_reset",
		"must_change_password": false,
	})
}

// Me handles GET /api/v1/me.
func (h Handler) Me(w http.ResponseWriter, r *http.Request) {
	id, ok := IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
		return
	}

	profile, err := h.Service.Me(r.Context(), id)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, profile)
}

func (h Handler) setAuthCookies(w http.ResponseWriter, refreshCookieName, csrfCookieName, rawRefreshToken string, maxAge int) error {
	csrfToken, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return err
	}

	if maxAge <= 0 {
		return domain.ErrSessionAbsoluteExpired
	}

	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    rawRefreshToken,
		Path:     "/api/v1/auth",
		HttpOnly: true,
		Secure:   h.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    csrfToken,
		Path:     "/",
		HttpOnly: false,
		Secure:   h.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})

	return nil
}

func (h Handler) clearAuthCookies(w http.ResponseWriter, refreshCookieName, csrfCookieName string) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/api/v1/auth",
		HttpOnly: true,
		Secure:   h.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: false,
		Secure:   h.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidCredentials):
		writeError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid email or password.")
	case errors.Is(err, domain.ErrAccountInactive):
		writeError(w, r, http.StatusForbidden, "ACCOUNT_INACTIVE", "Account is inactive.")
	case errors.Is(err, domain.ErrOrganizationSuspended):
		writeError(w, r, http.StatusForbidden, "ORGANIZATION_SUSPENDED", "Organization is suspended.")
	case errors.Is(err, domain.ErrOrganizationArchived):
		writeError(w, r, http.StatusForbidden, "ORGANIZATION_ARCHIVED", "Organization is archived.")
	case errors.Is(err, domain.ErrWeakPassword):
		writeError(w, r, http.StatusBadRequest, "WEAK_PASSWORD", err.Error())
	case errors.Is(err, domain.ErrPasswordChangeRequired):
		writeError(w, r, http.StatusForbidden, "PASSWORD_CHANGE_REQUIRED", "You must change your temporary password before continuing.")
	case errors.Is(err, domain.ErrRecoveryEmailUnavailable):
		writeError(w, r, http.StatusBadRequest, "RECOVERY_EMAIL_UNAVAILABLE", "Email recovery is not available. Please contact your organization owner or Tevvit administrator for assistance.")
	case errors.Is(err, domain.ErrInvalidResetToken):
		writeError(w, r, http.StatusBadRequest, "INVALID_RESET_TOKEN", "Password reset token is invalid, expired, or has already been used.")
	case errors.Is(err, domain.ErrTokenExpired):
		writeError(w, r, http.StatusUnauthorized, "TOKEN_EXPIRED", "Authentication token has expired.")
	case errors.Is(err, domain.ErrSessionIdleExpired):
		writeError(w, r, http.StatusUnauthorized, "SESSION_IDLE_EXPIRED", "Session expired after inactivity.")
	case errors.Is(err, domain.ErrSessionAbsoluteExpired):
		writeError(w, r, http.StatusUnauthorized, "SESSION_ABSOLUTE_EXPIRED", "Session reached its maximum lifetime.")
	case errors.Is(err, domain.ErrRefreshTokenReused):
		writeError(w, r, http.StatusUnauthorized, "REFRESH_TOKEN_REUSED", "Refresh token reuse detected; all sessions in family revoked.")
	case errors.Is(err, domain.ErrInvalidToken):
		writeError(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Authentication token is invalid.")
	case errors.Is(err, domain.ErrAudienceMismatch):
		writeError(w, r, http.StatusForbidden, "AUDIENCE_MISMATCH", "Account is not authorized for this application audience.")
	case errors.Is(err, domain.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Access denied.")
	case errors.Is(err, domain.ErrMFAChallengeInvalid):
		writeError(w, r, http.StatusUnauthorized, "MFA_CHALLENGE_INVALID", "Two-step sign-in expired or failed too many times. Please sign in again.")
	case errors.Is(err, domain.ErrMFACodeInvalid):
		writeError(w, r, http.StatusUnauthorized, "MFA_CODE_INVALID", "That code is not valid. Check your authenticator app and try again.")
	case errors.Is(err, domain.ErrMFAAlreadyEnabled):
		writeError(w, r, http.StatusConflict, "MFA_ALREADY_ENABLED", "Two-step sign-in is already set up for this account.")
	case errors.Is(err, domain.ErrMFAUnavailable):
		writeError(w, r, http.StatusServiceUnavailable, "MFA_UNAVAILABLE", "Two-step sign-in is not configured on this server.")
	case errors.Is(err, domain.ErrCSRFInvalid):
		writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "Missing or invalid CSRF token.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected authentication error occurred.")
	}
}
