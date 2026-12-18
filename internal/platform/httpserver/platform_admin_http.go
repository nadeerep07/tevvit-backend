package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
)

// PlatformAuditLogReader serves the HQ global audit log.
type PlatformAuditLogReader interface {
	ListGlobal(ctx context.Context, f orgdomain.AuditLogFilter) ([]orgdomain.PlatformAuditLog, error)
	ListActions(ctx context.Context) ([]string, error)
}

// platformAdminHandler serves HQ administrator management and the global audit log.
type platformAdminHandler struct {
	auth  *authapp.Service
	audit PlatformAuditLogReader
}

func (h platformAdminHandler) identity(r *http.Request) authdomain.Identity {
	id, _ := authtransport.IdentityFromContext(r.Context())
	return id
}

func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Body == nil {
		return true
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeLogoError(w, r, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON.")
		return false
	}
	return true
}

func writeAdminError(w http.ResponseWriter, r *http.Request, err error) {
	msg := err.Error()
	switch {
	case errors.Is(err, authdomain.ErrInvalidInput):
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", strings.TrimPrefix(msg, "invalid input: "))
	case errors.Is(err, authdomain.ErrEmailInUse):
		writeLogoError(w, r, http.StatusConflict, "EMAIL_IN_USE", "An account with this email already exists.")
	case errors.Is(err, authdomain.ErrLastPlatformAdmin):
		writeLogoError(w, r, http.StatusConflict, "LAST_PLATFORM_ADMIN", "The last active HQ administrator cannot be deactivated.")
	case errors.Is(err, authdomain.ErrPlatformAdminNotFound):
		writeLogoError(w, r, http.StatusNotFound, "NOT_FOUND", "HQ administrator not found.")
	case errors.Is(err, authdomain.ErrForbidden):
		writeLogoError(w, r, http.StatusForbidden, "FORBIDDEN", strings.TrimPrefix(msg, "forbidden: "))
	case errors.Is(err, authdomain.ErrMFAUnavailable), errors.Is(err, authdomain.ErrAdminManagementDisabled):
		writeLogoError(w, r, http.StatusServiceUnavailable, "UNAVAILABLE", "This feature is not configured on this server.")
	default:
		writeLogoError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unexpected error.")
	}
}

// List handles GET /api/v1/platform/admins.
func (h platformAdminHandler) List(w http.ResponseWriter, r *http.Request) {
	admins, err := h.auth.ListPlatformAdmins(r.Context())
	if err != nil {
		writeAdminError(w, r, err)
		return
	}
	writeLogoJSON(w, http.StatusOK, map[string]any{"admins": admins})
}

// Invite handles POST /api/v1/platform/admins. The temporary password is returned once.
func (h platformAdminHandler) Invite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		FullName string `json:"full_name"`
	}
	if !decodeOptionalJSON(w, r, &req) {
		return
	}
	admin, temp, err := h.auth.InvitePlatformAdmin(r.Context(), h.identity(r), req.Email, req.FullName, r.Header.Get("X-Request-ID"))
	if err != nil {
		writeAdminError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeLogoJSON(w, http.StatusCreated, map[string]any{"admin": admin, "temporary_password": temp})
}

func (h platformAdminHandler) setActive(active bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Reason string `json:"reason"`
		}
		if !decodeOptionalJSON(w, r, &req) {
			return
		}
		admin, err := h.auth.SetPlatformAdminActive(r.Context(), h.identity(r), r.PathValue("user_id"), active, req.Reason, r.Header.Get("X-Request-ID"))
		if err != nil {
			writeAdminError(w, r, err)
			return
		}
		writeLogoJSON(w, http.StatusOK, map[string]any{"admin": admin})
	}
}

// ResetMFA handles POST /api/v1/platform/admins/{user_id}/reset-mfa (lost phone).
func (h platformAdminHandler) ResetMFA(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.ResetUserMFA(r.Context(), h.identity(r), r.PathValue("user_id"), r.Header.Get("X-Request-ID")); err != nil {
		if errors.Is(err, authdomain.ErrForbidden) {
			writeLogoError(w, r, http.StatusForbidden, "FORBIDDEN", "You cannot reset your own two-step sign-in.")
			return
		}
		writeAdminError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type auditLogView struct {
	ID                   string         `json:"id"`
	ActorUserID          string         `json:"actor_user_id,omitempty"`
	ActorEmail           string         `json:"actor_email,omitempty"`
	ActorAudience        string         `json:"actor_audience,omitempty"`
	Action               string         `json:"action"`
	TargetOrganizationID string         `json:"target_organization_id,omitempty"`
	TargetResourceType   string         `json:"target_resource_type,omitempty"`
	TargetResourceID     string         `json:"target_resource_id,omitempty"`
	Reason               string         `json:"reason,omitempty"`
	Before               map[string]any `json:"before,omitempty"`
	After                map[string]any `json:"after,omitempty"`
	RequestID            string         `json:"request_id,omitempty"`
	Result               string         `json:"result"`
	CreatedAt            time.Time      `json:"created_at"`
}

func encodeAuditCursor(a orgdomain.PlatformAuditLog) string {
	return base64.RawURLEncoding.EncodeToString([]byte(a.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + a.ID))
}

func decodeAuditCursor(c string) (time.Time, string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", false
	}
	ts, id, ok := strings.Cut(string(raw), "|")
	if !ok || !looksLikeUUID(id) {
		return time.Time{}, "", false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	return t, id, err == nil
}

func parseAuditTime(v string, endOfDay bool) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, true
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		if endOfDay {
			t = t.AddDate(0, 0, 1)
		}
		return t, true
	}
	return time.Time{}, false
}

// AuditLogs handles GET /api/v1/platform/audit-logs (all organizations, newest first).
func (h platformAdminHandler) AuditLogs(w http.ResponseWriter, r *http.Request) {
	if h.audit == nil {
		writeAdminError(w, r, authdomain.ErrAdminManagementDisabled)
		return
	}
	q := r.URL.Query()
	f := orgdomain.AuditLogFilter{
		Action:         q.Get("action"),
		ActorEmail:     q.Get("actor_email"),
		OrganizationID: q.Get("organization_id"),
		ResourceID:     q.Get("resource_id"),
		Result:         strings.ToUpper(q.Get("result")),
	}
	if f.OrganizationID != "" && !looksLikeUUID(f.OrganizationID) {
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "organization_id must be a UUID.")
		return
	}
	var ok bool
	if f.From, ok = parseAuditTime(q.Get("from"), false); !ok {
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "from must be YYYY-MM-DD or RFC 3339.")
		return
	}
	if f.To, ok = parseAuditTime(q.Get("to"), true); !ok {
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "to must be YYYY-MM-DD or RFC 3339.")
		return
	}
	if c := q.Get("cursor"); c != "" {
		if f.BeforeCreatedAt, f.BeforeID, ok = decodeAuditCursor(c); !ok {
			writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid cursor.")
			return
		}
	}
	f.Limit = 50
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 && l <= 200 {
		f.Limit = l
	}
	want := f.Limit
	f.Limit++ // one extra row tells us whether another page exists
	logs, err := h.audit.ListGlobal(r.Context(), f)
	if err != nil {
		writeAdminError(w, r, err)
		return
	}
	next := ""
	if len(logs) > want {
		logs = logs[:want]
		next = encodeAuditCursor(logs[want-1])
	}
	items := make([]auditLogView, 0, len(logs))
	for _, a := range logs {
		items = append(items, auditLogView{
			ID: a.ID, ActorUserID: a.ActorUserID, ActorEmail: a.ActorEmail, ActorAudience: a.ActorAudience,
			Action: a.Action, TargetOrganizationID: a.TargetOrganizationID, TargetResourceType: a.TargetResourceType,
			TargetResourceID: a.TargetResourceID, Reason: a.Reason, Before: a.BeforeJSON, After: a.AfterJSON,
			RequestID: a.RequestID, Result: a.Result, CreatedAt: a.CreatedAt.UTC(),
		})
	}
	resp := map[string]any{"items": items}
	if next != "" {
		resp["next_cursor"] = next
	}
	writeLogoJSON(w, http.StatusOK, resp)
}

// AuditActions handles GET /api/v1/platform/audit-logs/actions (filter menu values).
func (h platformAdminHandler) AuditActions(w http.ResponseWriter, r *http.Request) {
	if h.audit == nil {
		writeAdminError(w, r, authdomain.ErrAdminManagementDisabled)
		return
	}
	actions, err := h.audit.ListActions(r.Context())
	if err != nil {
		writeAdminError(w, r, err)
		return
	}
	writeLogoJSON(w, http.StatusOK, map[string]any{"actions": actions})
}

func looksLikeUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
	}
	return true
}
