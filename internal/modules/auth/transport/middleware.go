package transport

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

const (
	RefreshCookieName         = "tevvit_refresh"
	CSRFCookieName            = "tevvit_csrf"
	PlatformRefreshCookieName = "tevvit_platform_refresh"
	PlatformCSRFCookieName    = "tevvit_platform_csrf"
	OwnerRefreshCookieName    = "tevvit_owner_refresh"
	OwnerCSRFCookieName       = "tevvit_owner_csrf"
	CSRFHeaderName            = "X-CSRF-Token"
	AppScopeHeaderName        = "X-Tevvit-App"
	UserActivityHeaderName    = "X-Tevvit-User-Activity"
)

// ResolveCookieNames returns the audience/app-scoped refresh and CSRF cookie names so
// shop-web (:3000), owner-admin (:3001), and super-admin (:3002) never overwrite each other's cookies.
func ResolveCookieNames(r *http.Request, audience domain.Audience) (refreshCookie, csrfCookie string) {
	app := ""
	if r != nil {
		app = strings.ToLower(strings.TrimSpace(r.Header.Get(AppScopeHeaderName)))
	}
	if audience == domain.AudiencePlatformAdmin || app == "super-admin" || app == "platform-admin" || app == "platform_admin" {
		return PlatformRefreshCookieName, PlatformCSRFCookieName
	}
	if app == "owner-admin" || app == "owner_admin" {
		return OwnerRefreshCookieName, OwnerCSRFCookieName
	}
	return RefreshCookieName, CSRFCookieName
}

// TokenVerifier verifies a bearer access JWT and returns the authenticated identity.
type TokenVerifier interface {
	Verify(token string) (domain.Identity, error)
}

// SessionValidator verifies that a session referenced by a JWT has not been revoked.
type SessionValidator interface {
	ValidateSession(ctx context.Context, sessionID string) error
}

type SessionActivityValidator interface {
	ValidateSessionActivity(ctx context.Context, sessionID string, qualifyingActivity bool) error
}

// PasswordChangeChecker verifies that the authenticated user has cleared any mandatory password change.
type PasswordChangeChecker interface {
	CheckPasswordChanged(ctx context.Context, userID string) error
}

// RequirePasswordChanged blocks access to business & admin routes with 403 PASSWORD_CHANGE_REQUIRED
// when the user still has must_change_password=true in persistence.
func RequirePasswordChanged(checker PasswordChangeChecker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if checker == nil {
				next.ServeHTTP(w, r)
				return
			}
			id, ok := IdentityFromContext(r.Context())
			if !ok {
				writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
				return
			}
			if err := checker.CheckPasswordChanged(r.Context(), id.UserID); err != nil {
				switch {
				case errors.Is(err, domain.ErrPasswordChangeRequired):
					writeError(w, r, http.StatusForbidden, "PASSWORD_CHANGE_REQUIRED", "You must change your temporary password before continuing.")
				case errors.Is(err, domain.ErrAccountInactive):
					writeError(w, r, http.StatusForbidden, "ACCOUNT_INACTIVE", "Account is inactive.")
				case errors.Is(err, domain.ErrInvalidToken):
					writeError(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Authentication token is invalid.")
				default:
					writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unable to verify password status.")
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Authenticate verifies Authorization: Bearer <jwt> (and optional server-side session liveness)
// and attaches domain.Identity to the request context.
func Authenticate(verifier TokenVerifier, sessions SessionValidator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawToken, ok := extractBearerToken(r)
			if !ok {
				writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Missing or malformed Authorization Bearer token.")
				return
			}

			if verifier == nil {
				writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Authentication verifier is not configured.")
				return
			}

			identity, err := verifier.Verify(rawToken)
			if err != nil {
				if errors.Is(err, domain.ErrTokenExpired) {
					writeError(w, r, http.StatusUnauthorized, "TOKEN_EXPIRED", "Access token has expired.")
					return
				}
				writeError(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Access token is invalid.")
				return
			}

			if sessions != nil {
				var sessionErr error
				if activityValidator, ok := sessions.(SessionActivityValidator); ok {
					qualifyingActivity := r.Header.Get(UserActivityHeaderName) == "1"
					sessionErr = activityValidator.ValidateSessionActivity(r.Context(), identity.SessionID, qualifyingActivity)
				} else {
					sessionErr = sessions.ValidateSession(r.Context(), identity.SessionID)
				}
				if sessionErr != nil {
					switch {
					case errors.Is(sessionErr, domain.ErrSessionIdleExpired):
						writeError(w, r, http.StatusUnauthorized, "SESSION_IDLE_EXPIRED", "Session expired after inactivity.")
					case errors.Is(sessionErr, domain.ErrSessionAbsoluteExpired):
						writeError(w, r, http.StatusUnauthorized, "SESSION_ABSOLUTE_EXPIRED", "Session reached its maximum lifetime.")
					default:
						writeError(w, r, http.StatusUnauthorized, "SESSION_REVOKED", "Session is no longer active.")
					}
					return
				}
			}

			next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), identity)))
		})
	}
}

// RequireAudience enforces strict separation between shop and platform_admin tokens.
func RequireAudience(aud domain.Audience) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := IdentityFromContext(r.Context())
			if !ok {
				writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
				return
			}
			if id.Audience != aud {
				writeError(w, r, http.StatusForbidden, "AUDIENCE_MISMATCH", "Token audience is not permitted for this route.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequirePermission enforces granular RBAC permission checks on the authenticated identity.
func RequirePermission(perm domain.Permission) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := IdentityFromContext(r.Context())
			if !ok {
				writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required.")
				return
			}
			if !id.HasPermission(perm) {
				writeError(w, r, http.StatusForbidden, "FORBIDDEN", "Insufficient permissions for this operation.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireCSRF enforces double-submit CSRF protection (X-CSRF-Token == tevvit_csrf cookie)
// on state-changing HTTP methods when the request does not use Authorization: Bearer auth.
func RequireCSRF() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSafeMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}
			// Stateless Bearer token requests (mobile/API clients) are immune to ambient cookie CSRF.
			if _, hasBearer := extractBearerToken(r); hasBearer {
				next.ServeHTTP(w, r)
				return
			}
			if !validateDoubleSubmitCSRF(r) {
				writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "Missing or invalid CSRF token.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func validateDoubleSubmitCSRF(r *http.Request) bool {
	_, scopedCSRFCookie := ResolveCookieNames(r, "")
	return validateDoubleSubmitCSRFForCookie(r, scopedCSRFCookie)
}

func validateDoubleSubmitCSRFForCookie(r *http.Request, cookieName string) bool {
	headerVal := strings.TrimSpace(r.Header.Get(CSRFHeaderName))
	if headerVal == "" {
		return false
	}
	csrfCookie, err := r.Cookie(cookieName)
	if (err != nil || strings.TrimSpace(csrfCookie.Value) == "") && cookieName != CSRFCookieName {
		csrfCookie, err = r.Cookie(CSRFCookieName)
	}
	if err != nil || strings.TrimSpace(csrfCookie.Value) == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(headerVal)) == 1
}

func extractBearerToken(r *http.Request) (string, bool) {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader == "" {
		return "", false
	}
	parts := strings.SplitN(authHeader, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", false
	}
	return token, true
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":       code,
			"message":    msg,
			"request_id": r.Header.Get("X-Request-ID"),
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
