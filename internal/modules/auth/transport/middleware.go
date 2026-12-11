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
	RefreshCookieName = "tevvit_refresh"
	CSRFCookieName    = "tevvit_csrf"
	CSRFHeaderName    = "X-CSRF-Token"
)

// TokenVerifier verifies a bearer access JWT and returns the authenticated identity.
type TokenVerifier interface {
	Verify(token string) (domain.Identity, error)
}

// SessionValidator verifies that a session referenced by a JWT has not been revoked.
type SessionValidator interface {
	ValidateSession(ctx context.Context, sessionID string) error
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
				if err := sessions.ValidateSession(r.Context(), identity.SessionID); err != nil {
					writeError(w, r, http.StatusUnauthorized, "SESSION_REVOKED", "Session is no longer active.")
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
	csrfCookie, err := r.Cookie(CSRFCookieName)
	if err != nil || strings.TrimSpace(csrfCookie.Value) == "" {
		return false
	}
	headerVal := strings.TrimSpace(r.Header.Get(CSRFHeaderName))
	if headerVal == "" {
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
