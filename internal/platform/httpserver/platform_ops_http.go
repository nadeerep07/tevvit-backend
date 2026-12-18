package httpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/platformops"
)

// PlatformAuditWriter records HQ actions in the platform audit log.
type PlatformAuditWriter interface {
	Record(ctx context.Context, entry orgdomain.PlatformAuditLog) error
}

// SystemInfo describes this deployment for the HQ health page. It never holds secrets.
type SystemInfo struct {
	Version          string
	Environment      string
	WhatsAppProvider string
	WhatsAppAutoSend bool
	EmailProvider    string
	StorageProvider  string
	StartedAt        time.Time
}

// platformOpsHandler serves the HQ overview, cross-shop invoices, system health and announcements.
type platformOpsHandler struct {
	store  platformops.Store
	audit  PlatformAuditWriter
	system SystemInfo
	now    func() time.Time
}

func (h platformOpsHandler) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now().UTC()
}

func (h platformOpsHandler) available(w http.ResponseWriter, r *http.Request) bool {
	if h.store == nil {
		writeLogoError(w, r, http.StatusServiceUnavailable, "UNAVAILABLE", "This feature is not configured on this server.")
		return false
	}
	return true
}

func writeOpsError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, platformops.ErrInvalidInput):
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", strings.TrimPrefix(err.Error(), "invalid input: "))
	case errors.Is(err, platformops.ErrNotFound):
		writeLogoError(w, r, http.StatusNotFound, "NOT_FOUND", "Not found or already ended.")
	default:
		writeLogoError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Unexpected error.")
	}
}

// Overview handles GET /api/v1/platform/overview.
func (h platformOpsHandler) Overview(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	ov, err := h.store.Overview(r.Context(), h.clock())
	if err != nil {
		writeOpsError(w, r, err)
		return
	}
	writeLogoJSON(w, http.StatusOK, ov)
}

// Invoices handles GET /api/v1/platform/invoices.
func (h platformOpsHandler) Invoices(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	q := r.URL.Query()
	f := platformops.InvoiceFilter{
		Status:         q.Get("status"),
		OrganizationID: strings.TrimSpace(q.Get("organization_id")),
		Query:          strings.TrimSpace(q.Get("q")),
		Limit:          50,
	}
	if f.OrganizationID != "" && !looksLikeUUID(f.OrganizationID) {
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "organization_id must be a UUID.")
		return
	}
	if len(f.Query) > 100 {
		writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Search text is too long.")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "limit must be between 1 and 200.")
			return
		}
		f.Limit = n
	}
	if c := q.Get("cursor"); c != "" {
		t, id, ok := decodeAuditCursor(c)
		if !ok {
			writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid cursor.")
			return
		}
		f.BeforeCreated, f.BeforeID = &t, id
	}
	rows, err := h.store.ListInvoices(r.Context(), f, h.clock())
	if err != nil {
		writeOpsError(w, r, err)
		return
	}
	next := ""
	if len(rows) == f.Limit {
		last := rows[len(rows)-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + last.ID))
	}
	writeLogoJSON(w, http.StatusOK, map[string]any{"items": rows, "next_cursor": next})
}

// Health handles GET /api/v1/platform/system-health.
func (h platformOpsHandler) Health(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	hl, err := h.store.Health(r.Context(), h.clock())
	if err != nil {
		writeOpsError(w, r, err)
		return
	}
	uptime := int64(0)
	if !h.system.StartedAt.IsZero() {
		uptime = int64(h.clock().Sub(h.system.StartedAt).Seconds())
	}
	w.Header().Set("Cache-Control", "no-store")
	writeLogoJSON(w, http.StatusOK, map[string]any{
		"health": hl,
		"system": map[string]any{
			"version":            h.system.Version,
			"environment":        h.system.Environment,
			"whatsapp_provider":  h.system.WhatsAppProvider,
			"whatsapp_auto_send": h.system.WhatsAppAutoSend,
			"email_provider":     h.system.EmailProvider,
			"storage_provider":   h.system.StorageProvider,
			"uptime_seconds":     uptime,
		},
	})
}

// ListAnnouncements handles GET /api/v1/platform/announcements?include_ended=true.
func (h platformOpsHandler) ListAnnouncements(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	list, err := h.store.ListAnnouncements(r.Context(), r.URL.Query().Get("include_ended") == "true", h.clock())
	if err != nil {
		writeOpsError(w, r, err)
		return
	}
	writeLogoJSON(w, http.StatusOK, map[string]any{"items": list})
}

var announcementSeverities = map[string]bool{"INFO": true, "WARNING": true, "CRITICAL": true}

// CreateAnnouncement handles POST /api/v1/platform/announcements.
func (h platformOpsHandler) CreateAnnouncement(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	var req struct {
		Title          string  `json:"title"`
		Body           string  `json:"body"`
		Severity       string  `json:"severity"`
		OrganizationID string  `json:"organization_id"`
		StartsAt       *string `json:"starts_at"`
		EndsAt         *string `json:"ends_at"`
	}
	if !decodeOptionalJSON(w, r, &req) {
		return
	}
	now := h.clock()
	in := platformops.NewAnnouncement{
		Title:          strings.TrimSpace(req.Title),
		Body:           strings.TrimSpace(req.Body),
		Severity:       strings.ToUpper(strings.TrimSpace(req.Severity)),
		OrganizationID: strings.TrimSpace(req.OrganizationID),
		StartsAt:       now,
	}
	if in.Severity == "" {
		in.Severity = "INFO"
	}
	bad := func(msg string) { writeLogoError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", msg) }
	switch {
	case in.Title == "" || len([]rune(in.Title)) > 120:
		bad("Title is required and must be at most 120 characters.")
		return
	case len([]rune(in.Body)) > 1000:
		bad("Message must be at most 1000 characters.")
		return
	case !announcementSeverities[in.Severity]:
		bad("severity must be INFO, WARNING or CRITICAL.")
		return
	case in.OrganizationID != "" && !looksLikeUUID(in.OrganizationID):
		bad("organization_id must be a UUID.")
		return
	}
	if req.StartsAt != nil && strings.TrimSpace(*req.StartsAt) != "" {
		t, err := time.Parse(time.RFC3339, *req.StartsAt)
		if err != nil {
			bad("starts_at must be an RFC 3339 time.")
			return
		}
		in.StartsAt = t.UTC()
	}
	if req.EndsAt != nil && strings.TrimSpace(*req.EndsAt) != "" {
		t, err := time.Parse(time.RFC3339, *req.EndsAt)
		if err != nil || !t.After(in.StartsAt) || !t.After(now) {
			bad("ends_at must be a future time after starts_at.")
			return
		}
		t = t.UTC()
		in.EndsAt = &t
	}
	id, _ := authtransport.IdentityFromContext(r.Context())
	in.CreatedBy = id.UserID
	a, err := h.store.CreateAnnouncement(r.Context(), in)
	if err != nil {
		writeOpsError(w, r, err)
		return
	}
	h.record(r, id, "PLATFORM_ANNOUNCEMENT_PUBLISHED", a, "")
	writeLogoJSON(w, http.StatusCreated, a)
}

// EndAnnouncement handles POST /api/v1/platform/announcements/{id}/end.
func (h platformOpsHandler) EndAnnouncement(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	annID := r.PathValue("id")
	if !looksLikeUUID(annID) {
		writeLogoError(w, r, http.StatusNotFound, "NOT_FOUND", "Not found or already ended.")
		return
	}
	id, _ := authtransport.IdentityFromContext(r.Context())
	a, err := h.store.EndAnnouncement(r.Context(), annID, id.UserID, h.clock())
	if err != nil {
		writeOpsError(w, r, err)
		return
	}
	h.record(r, id, "PLATFORM_ANNOUNCEMENT_ENDED", a, "")
	writeLogoJSON(w, http.StatusOK, a)
}

func (h platformOpsHandler) record(r *http.Request, id authdomain.Identity, action string, a platformops.Announcement, reason string) {
	if h.audit == nil {
		return
	}
	_ = h.audit.Record(r.Context(), orgdomain.PlatformAuditLog{
		ActorUserID:          id.UserID,
		ActorAudience:        string(id.Audience),
		Action:               action,
		TargetOrganizationID: a.OrganizationID,
		TargetResourceType:   "announcement",
		TargetResourceID:     a.ID,
		Reason:               reason,
		AfterJSON:            map[string]any{"title": a.Title, "severity": a.Severity, "all_shops": a.OrganizationID == ""},
		RequestID:            r.Header.Get("X-Request-ID"),
		Result:               "SUCCESS",
		CreatedAt:            h.clock(),
	})
}

// ShopAnnouncements handles GET /api/v1/announcements for signed-in shop users.
// It deliberately works for suspended shops too, so HQ can explain the suspension.
func (h platformOpsHandler) ShopAnnouncements(w http.ResponseWriter, r *http.Request) {
	id, ok := authtransport.IdentityFromContext(r.Context())
	if !ok || id.Audience == authdomain.AudiencePlatformAdmin || !looksLikeUUID(id.ActiveOrganizationID) {
		writeLogoJSON(w, http.StatusOK, map[string]any{"items": []platformops.Announcement{}})
		return
	}
	if h.store == nil {
		writeLogoJSON(w, http.StatusOK, map[string]any{"items": []platformops.Announcement{}})
		return
	}
	list, err := h.store.LiveAnnouncementsFor(r.Context(), id.ActiveOrganizationID, h.clock())
	if err != nil {
		writeOpsError(w, r, err)
		return
	}
	writeLogoJSON(w, http.StatusOK, map[string]any{"items": list})
}
