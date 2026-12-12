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
}

type refreshRequest struct {
	RefreshToken string          `json:"refresh_token"`
	Audience     domain.Audience `json:"audience,omitempty"`
	ClientType   string          `json:"client_type,omitempty"`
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
}

// Login handles POST /api/v1/auth/login.
func (h Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return
	}

	res, err := h.Service.Login(r.Context(), application.LoginInput{
		Email:          req.Email,
		Password:       req.Password,
		Audience:       req.Audience,
		OrganizationID: req.OrganizationID,
	})
	if err != nil {
		writeAuthError(w, r, err)
		return
	}

	refreshCookie, csrfCookie := ResolveCookieNames(r, res.Identity.Audience)
	if err := h.setAuthCookies(w, refreshCookie, csrfCookie, res.RefreshToken); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to issue session cookies.")
		return
	}

	resp := authResponse{
		AccessToken:        res.AccessToken,
		ExpiresInSeconds:   res.ExpiresInSeconds,
		MustChangePassword: res.MustChangePassword,
	}
	if !strings.EqualFold(req.ClientType, "web") {
		resp.RefreshToken = res.RefreshToken
	}

	writeJSON(w, http.StatusOK, resp)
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

	res, err := h.Service.Refresh(r.Context(), rawToken)
	if err != nil {
		if errors.Is(err, domain.ErrRefreshTokenReused) {
			h.clearAuthCookies(w, scopedRefreshCookie, scopedCSRFCookie)
		}
		writeAuthError(w, r, err)
		return
	}

	outRefreshCookie, outCSRFCookie := ResolveCookieNames(r, res.Identity.Audience)
	if err := h.setAuthCookies(w, outRefreshCookie, outCSRFCookie, res.RefreshToken); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to rotate session cookies.")
		return
	}

	resp := authResponse{
		AccessToken:        res.AccessToken,
		ExpiresInSeconds:   res.ExpiresInSeconds,
		MustChangePassword: res.MustChangePassword,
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

func (h Handler) setAuthCookies(w http.ResponseWriter, refreshCookieName, csrfCookieName, rawRefreshToken string) error {
	csrfToken, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return err
	}

	maxAge := int(h.RefreshTTL.Seconds())
	if maxAge <= 0 {
		maxAge = int((7 * 24 * time.Hour).Seconds())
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
	case errors.Is(err, domain.ErrRefreshTokenReused):
		writeError(w, r, http.StatusUnauthorized, "REFRESH_TOKEN_REUSED", "Refresh token reuse detected; all sessions in family revoked.")
	case errors.Is(err, domain.ErrInvalidToken):
		writeError(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Authentication token is invalid.")
	case errors.Is(err, domain.ErrAudienceMismatch):
		writeError(w, r, http.StatusForbidden, "AUDIENCE_MISMATCH", "Account is not authorized for this application audience.")
	case errors.Is(err, domain.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Access denied.")
	case errors.Is(err, domain.ErrCSRFInvalid):
		writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "Missing or invalid CSRF token.")
	default:
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected authentication error occurred.")
	}
}
