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
	RefreshToken string `json:"refresh_token"`
	ClientType   string `json:"client_type,omitempty"`
}

type authResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token,omitempty"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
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

	if err := h.setAuthCookies(w, res.RefreshToken); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to issue session cookies.")
		return
	}

	resp := authResponse{
		AccessToken:      res.AccessToken,
		ExpiresInSeconds: res.ExpiresInSeconds,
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

	rawToken := strings.TrimSpace(req.RefreshToken)
	usedCookie := false
	if rawToken == "" {
		cookie, err := r.Cookie(RefreshCookieName)
		if err != nil || strings.TrimSpace(cookie.Value) == "" {
			writeError(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Refresh token is required.")
			return
		}
		// Enforce double-submit CSRF when authenticating refresh via ambient HttpOnly cookie.
		if _, hasBearer := extractBearerToken(r); !hasBearer {
			if !validateDoubleSubmitCSRF(r) {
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
			h.clearAuthCookies(w)
		}
		writeAuthError(w, r, err)
		return
	}

	if err := h.setAuthCookies(w, res.RefreshToken); err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to rotate session cookies.")
		return
	}

	resp := authResponse{
		AccessToken:      res.AccessToken,
		ExpiresInSeconds: res.ExpiresInSeconds,
	}
	if !usedCookie && !strings.EqualFold(req.ClientType, "web") {
		resp.RefreshToken = res.RefreshToken
	}

	writeJSON(w, http.StatusOK, resp)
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

	h.clearAuthCookies(w)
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

	h.clearAuthCookies(w)
	w.WriteHeader(http.StatusNoContent)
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

func (h Handler) setAuthCookies(w http.ResponseWriter, rawRefreshToken string) error {
	csrfToken, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return err
	}

	maxAge := int(h.RefreshTTL.Seconds())
	if maxAge <= 0 {
		maxAge = int((7 * 24 * time.Hour).Seconds())
	}

	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    rawRefreshToken,
		Path:     "/api/v1/auth",
		HttpOnly: true,
		Secure:   h.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    csrfToken,
		Path:     "/",
		HttpOnly: false,
		Secure:   h.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})

	return nil
}

func (h Handler) clearAuthCookies(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    "",
		Path:     "/api/v1/auth",
		HttpOnly: true,
		Secure:   h.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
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
