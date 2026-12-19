package application

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/tracking/domain"
)

const defaultTokenTTL = 30 * 24 * time.Hour

// WorkOrderSnapshot is a cross-module read projection used by the tracking service.
// CustomerPhone is used ONLY by staff-authenticated link creation to build the wa.me URL
// and is NEVER returned by public tracking endpoints.
type WorkOrderSnapshot struct {
	WorkOrderID       string
	OrganizationID    string
	ReferenceID       string
	ItemName          string
	Brand             string
	Model             string
	Status            string
	PaymentStatus     string
	AgreedAmountMinor int64
	PaidAmountMinor   int64
	BalanceDueMinor   int64
	CurrencyCode      string
	CustomerPhone     string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	Timeline          []domain.PublicMilestone
	ActiveQuotation   *QuotationSnapshot
}

// QuotationSnapshot represents the currently relevant quotation for a tracked work order.
type QuotationSnapshot struct {
	ID            string
	WorkOrderID   string
	Version       int
	Status        string
	TotalMinor    int64
	CurrencyCode  string
	Diagnosis     string
	Notes         string
	Lines         []domain.PriceLine
	DiscountMinor int64
	TaxMinor      int64
	ExpiresAt     *time.Time
	CanDecide     bool
}

// WorkOrderReader reads tenant-scoped work order projections without coupling to workorders' repository.
type WorkOrderReader interface {
	GetTrackingSnapshot(ctx context.Context, organizationID, workOrderID string) (*WorkOrderSnapshot, error)
}

// OrgBrandingReader reads customer-safe organization branding for the public tracking page.
type OrgBrandingReader interface {
	GetPublicBranding(ctx context.Context, organizationID string) (domain.PublicOrgBranding, error)
}

// QuotationDecisionResult is returned after recording a customer portal quotation decision.
type QuotationDecisionResult struct {
	RecordID    string
	QuotationID string
	WorkOrderID string
	Decision    string
	Source      string
	RespondedAt time.Time
}

// QuotationDecider delegates customer portal approve/decline decisions to the authoritative workorders service.
type QuotationDecider interface {
	DecideFromCustomerPortal(ctx context.Context, organizationID, workOrderID, quotationID string, expectedVersion int, decision, reason, idempotencyKey string) (QuotationDecisionResult, error)
}

// PublicDecisionInput carries the payload submitted to POST /api/v1/public/track/{token}/quotations/{quotationId}/decision.
type PublicDecisionInput struct {
	Decision         string
	QuotationVersion int
	ApprovalNonce    string
	Reason           string
	IdempotencyKey   string
}

// Option configures optional collaborators on tracking.Service.
type Option func(*Service)

// WithClock overrides the clock function for deterministic testing.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithTrackBaseURL overrides the public tracking URL prefix (defaults to https://track.tevvit.com/t/).
func WithTrackBaseURL(baseURL string) Option {
	return func(s *Service) {
		if strings.TrimSpace(baseURL) != "" {
			s.trackBaseURL = strings.TrimSpace(baseURL)
		}
	}
}

// WithTokenTTL overrides the default tracking token TTL.
func WithTokenTTL(ttl time.Duration) Option {
	return func(s *Service) {
		if ttl > 0 {
			s.tokenTTL = ttl
		}
	}
}

// Service orchestrates customer tracking link lifecycle, public read views, and version-bound quotation approvals.
type Service struct {
	repo         TrackingRepository
	workOrders   WorkOrderReader
	orgBranding  OrgBrandingReader
	decider      QuotationDecider
	trackBaseURL string
	tokenTTL     time.Duration
	now          func() time.Time
}

// NewService constructs a tracking application service.
func NewService(
	repo TrackingRepository,
	workOrders WorkOrderReader,
	orgBranding OrgBrandingReader,
	decider QuotationDecider,
	opts ...Option,
) *Service {
	if repo == nil {
		repo = NewInMemoryTrackingRepository()
	}
	s := &Service{
		repo:         repo,
		workOrders:   workOrders,
		orgBranding:  orgBranding,
		decider:      decider,
		trackBaseURL: domain.DefaultTrackBaseURL,
		tokenTTL:     defaultTokenTTL,
		now:          func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// CreateOrRotateTrackingLink generates a new 256-bit opaque tracking token (revoking any previous active token),
// persists only its SHA-256 hash, builds the manual WhatsApp click-to-chat URL, and logs MANUAL_PREPARED.
func (s *Service) CreateOrRotateTrackingLink(ctx context.Context, organizationID, workOrderID, actorUserID string) (domain.TrackingLinkResult, error) {
	return s.createTrackingLink(ctx, organizationID, workOrderID, actorUserID, true)
}

// AddTrackingLink creates a tracking link and keeps earlier ones working, so the buttons in
// messages a customer already received do not stop working when the next message is sent.
// Revoking or rotating the work order's link still ends all of them.
func (s *Service) AddTrackingLink(ctx context.Context, organizationID, workOrderID, actorUserID string) (domain.TrackingLinkResult, error) {
	return s.createTrackingLink(ctx, organizationID, workOrderID, actorUserID, false)
}

func (s *Service) createTrackingLink(ctx context.Context, organizationID, workOrderID, actorUserID string, revokeEarlier bool) (domain.TrackingLinkResult, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.TrackingLinkResult{}, domain.ErrWorkOrderNotFound
	}
	if s.workOrders == nil {
		return domain.TrackingLinkResult{}, domain.ErrWorkOrderNotFound
	}

	snap, err := s.workOrders.GetTrackingSnapshot(ctx, orgID, woID)
	if err != nil {
		return domain.TrackingLinkResult{}, err
	}
	if snap == nil {
		return domain.TrackingLinkResult{}, domain.ErrWorkOrderNotFound
	}

	now := s.now().UTC()
	if revokeEarlier {
		if err := s.repo.RevokeActiveForWorkOrder(ctx, orgID, woID, now); err != nil {
			return domain.TrackingLinkResult{}, err
		}
	}

	rawToken, err := generateOpaqueToken()
	if err != nil {
		return domain.TrackingLinkResult{}, err
	}
	tokenID, err := newUUIDv4()
	if err != nil {
		return domain.TrackingLinkResult{}, err
	}
	shareLogID, err := newUUIDv4()
	if err != nil {
		return domain.TrackingLinkResult{}, err
	}

	expiresAt := now.Add(s.tokenTTL)
	tok := domain.TrackingToken{
		ID:             tokenID,
		OrganizationID: orgID,
		WorkOrderID:    woID,
		TokenHash:      domain.HashToken(rawToken),
		ExpiresAt:      expiresAt,
		CreatedBy:      strings.TrimSpace(actorUserID),
		CreatedAt:      now,
	}
	if err := s.repo.SaveToken(ctx, tok); err != nil {
		return domain.TrackingLinkResult{}, err
	}

	trackURL := s.trackBaseURL + rawToken

	businessName := "your service centre"
	if s.orgBranding != nil {
		if b, err := s.orgBranding.GetPublicBranding(ctx, orgID); err == nil && strings.TrimSpace(b.BusinessName) != "" {
			businessName = b.BusinessName
		}
	}
	shareMessage := fmt.Sprintf("Hello from %s! Track your service order %s (%s) here: %s",
		businessName, snap.ReferenceID, snap.ItemName, trackURL)
	waShareURL := domain.BuildWhatsAppShareURL(snap.CustomerPhone, shareMessage)

	_ = s.repo.LogManualShare(ctx, domain.ManualShareLog{
		ID:             shareLogID,
		OrganizationID: orgID,
		WorkOrderID:    woID,
		Channel:        domain.ShareChannelManualWhatsApp,
		Status:         domain.ShareStatusManualPrepared,
		PreparedBy:     strings.TrimSpace(actorUserID),
		PreparedAt:     now,
	})

	return domain.TrackingLinkResult{
		TokenID:          tok.ID,
		TrackURL:         trackURL,
		WhatsAppShareURL: waShareURL,
		ShareChannel:     domain.ShareChannelManualWhatsApp,
		ShareStatus:      domain.ShareStatusManualPrepared,
		ExpiresAt:        expiresAt,
	}, nil
}

// RevokeTrackingLink immediately revokes the active tracking token for a work order.
func (s *Service) RevokeTrackingLink(ctx context.Context, organizationID, workOrderID string) error {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.ErrWorkOrderNotFound
	}
	if s.workOrders != nil {
		snap, err := s.workOrders.GetTrackingSnapshot(ctx, orgID, woID)
		if err != nil {
			return err
		}
		if snap == nil {
			return domain.ErrWorkOrderNotFound
		}
	}
	return s.repo.RevokeActiveForWorkOrder(ctx, orgID, woID, s.now().UTC())
}

// GetPublicTrackingView resolves a raw opaque token and returns a strictly customer-safe tracking projection.
// Any invalid, expired, or revoked token returns domain.ErrTokenNotFound (uniform 404 anti-enumeration).
func (s *Service) GetPublicTrackingView(ctx context.Context, rawToken string) (domain.PublicTrackingView, error) {
	tok, err := s.resolveActiveToken(ctx, rawToken)
	if err != nil {
		return domain.PublicTrackingView{}, err
	}
	if s.workOrders == nil {
		return domain.PublicTrackingView{}, domain.ErrTokenNotFound
	}

	snap, err := s.workOrders.GetTrackingSnapshot(ctx, tok.OrganizationID, tok.WorkOrderID)
	if err != nil || snap == nil {
		return domain.PublicTrackingView{}, domain.ErrTokenNotFound
	}

	var branding domain.PublicOrgBranding
	if s.orgBranding != nil {
		if b, err := s.orgBranding.GetPublicBranding(ctx, tok.OrganizationID); err == nil {
			branding = b
		}
	}

	var activeQ *domain.PublicQuotation
	if snap.ActiveQuotation != nil {
		aq := snap.ActiveQuotation
		activeQ = &domain.PublicQuotation{
			ID:            aq.ID,
			Version:       aq.Version,
			Status:        aq.Status,
			TotalMinor:    aq.TotalMinor,
			CurrencyCode:  aq.CurrencyCode,
			Diagnosis:     aq.Diagnosis,
			Notes:         aq.Notes,
			Lines:         aq.Lines,
			DiscountMinor: aq.DiscountMinor,
			TaxMinor:      aq.TaxMinor,
			ExpiresAt:     aq.ExpiresAt,
			ApprovalNonce: domain.ComputeApprovalNonce(tok.TokenHash, aq.ID, aq.Version),
			CanDecide:     aq.CanDecide,
		}
	}

	timeline := snap.Timeline
	if timeline == nil {
		timeline = []domain.PublicMilestone{}
	}

	return domain.PublicTrackingView{
		Organization:    branding,
		ReferenceID:     snap.ReferenceID,
		ItemName:        snap.ItemName,
		Brand:           snap.Brand,
		Model:           snap.Model,
		Status:          snap.Status,
		CollectionReady: snap.Status == "READY_FOR_COLLECTION",
		CreatedAt:       snap.CreatedAt,
		UpdatedAt:       snap.UpdatedAt,
		Timeline:        timeline,
		ActiveQuotation: activeQ,
		PaymentSummary: domain.PublicPaymentSummary{
			PaymentStatus:   snap.PaymentStatus,
			AgreedMinor:     snap.AgreedAmountMinor,
			PaidMinor:       snap.PaidAmountMinor,
			BalanceDueMinor: snap.BalanceDueMinor,
			CurrencyCode:    snap.CurrencyCode,
		},
	}, nil
}

// SubmitPublicQuotationDecision validates the tracking token, quotation version, and version-bound approval nonce,
// then applies the approve/decline decision to the authoritative workorders service.
func (s *Service) SubmitPublicQuotationDecision(ctx context.Context, rawToken, quotationID string, in PublicDecisionInput) (QuotationDecisionResult, error) {
	tok, err := s.resolveActiveToken(ctx, rawToken)
	if err != nil {
		return QuotationDecisionResult{}, err
	}
	qID := strings.TrimSpace(quotationID)
	if qID == "" {
		return QuotationDecisionResult{}, domain.ErrInvalidDecision
	}

	normalizedDecision := strings.ToUpper(strings.TrimSpace(in.Decision))
	switch normalizedDecision {
	case "APPROVE", "APPROVED":
		normalizedDecision = "APPROVED"
	case "REJECT", "REJECTED", "DECLINE", "DECLINED":
		normalizedDecision = "REJECTED"
	default:
		return QuotationDecisionResult{}, fmt.Errorf("%w: decision must be APPROVE or REJECT", domain.ErrInvalidDecision)
	}

	if in.QuotationVersion < 1 {
		return QuotationDecisionResult{}, fmt.Errorf("%w: quotation_version must be >= 1", domain.ErrInvalidDecision)
	}
	if !domain.VerifyApprovalNonce(tok.TokenHash, qID, in.QuotationVersion, in.ApprovalNonce) {
		return QuotationDecisionResult{}, fmt.Errorf("%w: invalid or mismatched approval_nonce", domain.ErrQuotationConflict)
	}

	if s.decider == nil {
		return QuotationDecisionResult{}, domain.ErrQuotationConflict
	}
	return s.decider.DecideFromCustomerPortal(
		ctx,
		tok.OrganizationID,
		tok.WorkOrderID,
		qID,
		in.QuotationVersion,
		normalizedDecision,
		strings.TrimSpace(in.Reason),
		strings.TrimSpace(in.IdempotencyKey),
	)
}

// ListManualShares returns the manual WhatsApp share preparation audit logs for a work order.
func (s *Service) ListManualShares(ctx context.Context, organizationID, workOrderID string) ([]domain.ManualShareLog, error) {
	return s.repo.ListManualShares(ctx, strings.TrimSpace(organizationID), strings.TrimSpace(workOrderID))
}

func (s *Service) resolveActiveToken(ctx context.Context, rawToken string) (domain.TrackingToken, error) {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return domain.TrackingToken{}, domain.ErrTokenNotFound
	}
	tok, err := s.repo.GetByTokenHash(ctx, domain.HashToken(trimmed))
	if err != nil || tok == nil {
		return domain.TrackingToken{}, domain.ErrTokenNotFound
	}
	if !tok.IsActive(s.now().UTC()) {
		return domain.TrackingToken{}, domain.ErrTokenNotFound
	}
	return *tok, nil
}

// generateOpaqueToken returns a 256-bit (32-byte) cryptographically random base64url token.
func generateOpaqueToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate tracking token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
