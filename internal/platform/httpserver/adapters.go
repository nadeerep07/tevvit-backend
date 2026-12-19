package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	notifapp "github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	payapp "github.com/tevvit/tevvit-backend/internal/modules/payments/application"
	paydomain "github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
	trackapp "github.com/tevvit/tevvit-backend/internal/modules/tracking/application"
	trackdomain "github.com/tevvit/tevvit-backend/internal/modules/tracking/domain"
	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/email"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
)

type paymentEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a paymentEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
	if a.sub == nil {
		return nil
	}
	ent, err := a.sub.ResolveEntitlements(ctx, organizationID)
	if err != nil {
		if errors.Is(err, subdomain.ErrAgreementNotFound) {
			return nil
		}
		return err
	}
	if !ent.CanWriteOperations() {
		return paydomain.ErrSubscriptionReadOnly
	}
	return nil
}

type workOrderPaymentPortAdapter struct {
	wo *woapp.Service
}

func (a workOrderPaymentPortAdapter) GetWorkOrderPaymentTarget(ctx context.Context, organizationID, workOrderID string) (*payapp.WorkOrderPaymentTarget, error) {
	if a.wo == nil {
		return nil, nil
	}
	order, err := a.wo.GetWorkOrder(ctx, organizationID, workOrderID)
	if err != nil {
		if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
			return nil, paydomain.ErrWorkOrderNotFound
		}
		return nil, err
	}
	return &payapp.WorkOrderPaymentTarget{
		WorkOrderID:       order.ID,
		CurrencyCode:      order.CurrencyCode,
		AgreedAmountMinor: order.AgreedAmountMinor,
	}, nil
}

func (a workOrderPaymentPortAdapter) UpdateWorkOrderPaymentTotals(ctx context.Context, organizationID, workOrderID string, totalPaidMinor int64, paymentStatus paydomain.PaymentStatus) error {
	if a.wo == nil {
		return nil
	}
	err := a.wo.UpdatePaymentTotals(ctx, organizationID, workOrderID, totalPaidMinor, wodomain.PaymentStatus(paymentStatus))
	if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
		return paydomain.ErrWorkOrderNotFound
	}
	return err
}

type paymentSummaryReaderAdapter struct {
	payments *payapp.Service
}

func (a paymentSummaryReaderAdapter) ListPaymentsByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]woapp.PaymentSummary, error) {
	if a.payments == nil {
		return []woapp.PaymentSummary{}, nil
	}
	list, err := a.payments.ListPaymentsByWorkOrder(ctx, organizationID, workOrderID)
	if err != nil {
		return nil, err
	}
	out := make([]woapp.PaymentSummary, 0, len(list))
	for _, p := range list {
		out = append(out, woapp.PaymentSummary{
			ID:             p.ID,
			WorkOrderID:    p.WorkOrderID,
			AmountMinor:    p.AmountMinor,
			CurrencyCode:   p.CurrencyCode,
			Method:         string(p.Method),
			Reference:      p.Reference,
			Notes:          p.Notes,
			RecordedBy:     p.RecordedBy,
			RecordedByName: p.RecordedByName,
			RecordedAt:     p.RecordedAt,
		})
	}
	return out, nil
}

type trackingWorkOrderAdapter struct {
	wo *woapp.Service
}

func (a trackingWorkOrderAdapter) GetTrackingSnapshot(ctx context.Context, organizationID, workOrderID string) (*trackapp.WorkOrderSnapshot, error) {
	if a.wo == nil {
		return nil, nil
	}
	detail, err := a.wo.GetWorkOrderDetail(ctx, organizationID, workOrderID)
	if err != nil {
		if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
			return nil, trackdomain.ErrWorkOrderNotFound
		}
		return nil, err
	}

	wo := detail.WorkOrder
	milestones := make([]trackdomain.PublicMilestone, 0, len(wo.History))
	for _, h := range wo.History {
		milestones = append(milestones, trackdomain.PublicMilestone{
			Status:     string(h.ToStatus),
			Label:      trackdomain.CustomerSafeStatusLabel(string(h.ToStatus)),
			OccurredAt: h.CreatedAt,
		})
	}

	var activeQ *trackapp.QuotationSnapshot
	now := time.Now().UTC()
	for i := len(detail.Quotations) - 1; i >= 0; i-- {
		q := detail.Quotations[i]
		if q.Status == wodomain.QuotationStatusSent || q.Status == wodomain.QuotationStatusApproved {
			activeQ = &trackapp.QuotationSnapshot{
				ID:            q.ID,
				WorkOrderID:   q.WorkOrderID,
				Version:       q.Version,
				Status:        string(q.Status),
				TotalMinor:    q.TotalMinor,
				CurrencyCode:  q.CurrencyCode,
				Diagnosis:     q.Diagnosis,
				Notes:         q.Notes,
				DiscountMinor: q.DiscountMinor,
				TaxMinor:      q.TaxMinor,
				ExpiresAt:     q.ExpiresAt,
				CanDecide:     wo.Status == wodomain.StatusAwaitingCustomerApproval && q.CanDecide(now),
			}
			for _, l := range q.PriceLines() {
				activeQ.Lines = append(activeQ.Lines, trackdomain.PriceLine{Description: l.Description, Quantity: l.Quantity, TotalMinor: l.LineTotalMinor})
			}
			break
		}
	}

	var customerPhone string
	if detail.Customer != nil {
		customerPhone = detail.Customer.Phone
	}

	return &trackapp.WorkOrderSnapshot{
		WorkOrderID:       wo.ID,
		OrganizationID:    wo.OrganizationID,
		ReferenceID:       wo.ReferenceID,
		ItemName:          wo.ItemName,
		Brand:             wo.Brand,
		Model:             wo.Model,
		Status:            string(wo.Status),
		PaymentStatus:     string(wo.PaymentStatus),
		AgreedAmountMinor: wo.AgreedAmountMinor,
		PaidAmountMinor:   wo.PaidAmountMinor,
		BalanceDueMinor:   wo.BalanceDueMinor(),
		CurrencyCode:      wo.CurrencyCode,
		CustomerPhone:     customerPhone,
		CreatedAt:         wo.CreatedAt,
		UpdatedAt:         wo.UpdatedAt,
		Timeline:          milestones,
		ActiveQuotation:   activeQ,
	}, nil
}

func (a trackingWorkOrderAdapter) DecideFromCustomerPortal(
	ctx context.Context,
	organizationID, workOrderID, quotationID string,
	expectedVersion int,
	decision, reason, idempotencyKey string,
) (trackapp.QuotationDecisionResult, error) {
	if a.wo == nil {
		return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
	}
	// Verify the quotation belongs to the exact work order bound to the tracking token.
	q, err := a.wo.GetQuotationByID(ctx, organizationID, quotationID)
	if err != nil {
		return trackapp.QuotationDecisionResult{}, err
	}
	if q == nil || q.WorkOrderID != workOrderID {
		return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
	}

	rec, err := a.wo.RecordQuotationResponse(ctx, organizationID, quotationID, woapp.RecordQuotationResponseInput{
		Decision:        decision,
		Source:          wodomain.DecisionSourceCustomerPortal,
		ExpectedVersion: expectedVersion,
		Reason:          reason,
		ActorType:       wodomain.ActorTypeCustomerPortal,
		IdempotencyKey:  idempotencyKey,
	})
	if err != nil {
		if errors.Is(err, wodomain.ErrQuotationNotDecidable) || errors.Is(err, wodomain.ErrInvalidTransition) || errors.Is(err, wodomain.ErrVersionConflict) {
			return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
		}
		if errors.Is(err, wodomain.ErrQuotationNotFound) || errors.Is(err, wodomain.ErrWorkOrderNotFound) {
			return trackapp.QuotationDecisionResult{}, trackdomain.ErrQuotationConflict
		}
		if errors.Is(err, wodomain.ErrInvalidQuotation) {
			return trackapp.QuotationDecisionResult{}, trackdomain.ErrInvalidDecision
		}
		return trackapp.QuotationDecisionResult{}, err
	}
	return trackapp.QuotationDecisionResult{
		RecordID:    rec.ID,
		QuotationID: rec.QuotationID,
		WorkOrderID: rec.WorkOrderID,
		Decision:    string(rec.Decision),
		Source:      string(rec.Source),
		RespondedAt: rec.RespondedAt,
	}, nil
}

type trackingOrgBrandingAdapter struct {
	org *orgapp.Service
}

func (a trackingOrgBrandingAdapter) GetPublicBranding(ctx context.Context, organizationID string) (trackdomain.PublicOrgBranding, error) {
	if a.org == nil {
		return trackdomain.PublicOrgBranding{}, nil
	}
	org, err := a.org.GetOrganization(ctx, organizationID)
	if err != nil {
		return trackdomain.PublicOrgBranding{}, err
	}
	return trackdomain.PublicOrgBranding{
		BusinessName:   org.BusinessName,
		PrimaryColor:   org.Branding.PrimaryColor,
		SecondaryColor: org.Branding.SecondaryColor,
		AccentColor:    org.Branding.AccentColor,
		LogoURL:        org.Branding.LogoURL,
	}, nil
}

// requireActiveOrganization enforces on every protected tenant HTTP request that the active
// organization is neither SUSPENDED nor ARCHIVED — even if the JWT access token has not expired yet.
func requireActiveOrganization(orgSvc *orgapp.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if orgSvc == nil {
				next.ServeHTTP(w, r)
				return
			}
			id, ok := authtransport.IdentityFromContext(r.Context())
			if !ok || strings.TrimSpace(id.ActiveOrganizationID) == "" {
				next.ServeHTTP(w, r)
				return
			}
			status, err := orgSvc.GetOrganizationStatus(r.Context(), id.ActiveOrganizationID)
			if err == nil {
				switch strings.ToUpper(strings.TrimSpace(status)) {
				case string(orgdomain.OrgStatusSuspended):
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusForbidden)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error": map[string]any{
							"code":       "ORGANIZATION_SUSPENDED",
							"message":    "Organization is suspended.",
							"request_id": r.Header.Get("X-Request-ID"),
						},
					})
					return
				case string(orgdomain.OrgStatusArchived):
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusForbidden)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error": map[string]any{
							"code":       "ORGANIZATION_ARCHIVED",
							"message":    "Organization is archived.",
							"request_id": r.Header.Get("X-Request-ID"),
						},
					})
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

type httpSessionRevokerAdapter struct {
	auth *authapp.Service
}

func (a httpSessionRevokerAdapter) RevokeOrganizationSessions(ctx context.Context, organizationID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.RevokeOrganizationSessions(ctx, organizationID)
}

func (a httpSessionRevokerAdapter) RevokeUserOrganizationSessions(ctx context.Context, userID, organizationID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.RevokeUserOrganizationSessions(ctx, userID, organizationID)
}

func (a httpSessionRevokerAdapter) RevokeAllUserSessions(ctx context.Context, userID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.LogoutAll(ctx, userID)
}

// InMemoryStaffDirectory adapts *authapp.InMemoryUserRepository to orgapp.StaffDirectory
// for local dev and unit tests.
type InMemoryStaffDirectory struct {
	users *authapp.InMemoryUserRepository
}

// NewInMemoryStaffDirectory creates an in-memory StaffDirectory backed by InMemoryUserRepository.
func NewInMemoryStaffDirectory(users *authapp.InMemoryUserRepository) *InMemoryStaffDirectory {
	return &InMemoryStaffDirectory{users: users}
}

func (d *InMemoryStaffDirectory) ListOrganizationStaff(ctx context.Context, organizationID string) ([]orgdomain.StaffMember, error) {
	mems, usersMap := d.users.ListMembershipsByOrganization(ctx, organizationID)
	out := make([]orgdomain.StaffMember, 0, len(mems))
	for _, m := range mems {
		u := usersMap[m.UserID]
		out = append(out, orgdomain.StaffMember{
			UserID:             m.UserID,
			Email:              u.Email,
			FullName:           u.FullName,
			Phone:              u.PhoneE164,
			RoleKey:            string(m.RoleKey),
			Status:             string(m.Status),
			IsActive:           u.IsActive,
			MustChangePassword: u.MustChangePassword,
			CreatedAt:          m.CreatedAt,
			UpdatedAt:          m.UpdatedAt,
		})
	}
	return out, nil
}

func (d *InMemoryStaffDirectory) GetOrganizationStaffMember(ctx context.Context, organizationID, userID string) (*orgdomain.StaffMember, error) {
	list, err := d.ListOrganizationStaff(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		if m.UserID == userID {
			cp := m
			return &cp, nil
		}
	}
	return nil, nil
}

func (d *InMemoryStaffDirectory) CreateOrLinkStaffMember(ctx context.Context, in orgapp.CreateStaffRecordInput) (orgdomain.StaffMember, error) {
	now := time.Now().UTC()
	u, err := d.users.FindByEmail(ctx, in.Email)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if u == nil {
		uid, err := newAdapterUUIDv4()
		if err != nil {
			return orgdomain.StaffMember{}, err
		}
		newUser := authdomain.User{
			ID:                 uid,
			Email:              strings.ToLower(strings.TrimSpace(in.Email)),
			PasswordHash:       in.PasswordHash,
			FullName:           strings.TrimSpace(in.FullName),
			PhoneE164:          strings.TrimSpace(in.Phone),
			IsActive:           true,
			MustChangePassword: in.MustChangePassword,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		d.users.AddUser(newUser)
		u = &newUser
	}
	memID, _ := newAdapterUUIDv4()
	d.users.UpsertMembership(authdomain.Membership{
		ID:             memID,
		UserID:         u.ID,
		OrganizationID: in.OrganizationID,
		RoleKey:        authdomain.RoleKey(strings.ToUpper(strings.TrimSpace(in.RoleKey))),
		Status:         authdomain.MembershipActive,
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	m, err := d.GetOrganizationStaffMember(ctx, in.OrganizationID, u.ID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if m == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	return *m, nil
}

func (d *InMemoryStaffDirectory) UpdateStaffMember(ctx context.Context, organizationID, userID string, in orgapp.UpdateStaffRecordInput) (orgdomain.StaffMember, error) {
	now := time.Now().UTC()
	existing, err := d.GetOrganizationStaffMember(ctx, organizationID, userID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if existing == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	if in.FullName != nil {
		_ = d.users.UpdateFullName(ctx, userID, *in.FullName, now)
	}
	if in.RoleKey != nil {
		d.users.UpsertMembership(authdomain.Membership{
			UserID:         userID,
			OrganizationID: organizationID,
			RoleKey:        authdomain.RoleKey(strings.ToUpper(strings.TrimSpace(*in.RoleKey))),
			Status:         authdomain.MembershipStatus(existing.Status),
			UpdatedAt:      now,
		})
	}
	m, err := d.GetOrganizationStaffMember(ctx, organizationID, userID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if m == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	return *m, nil
}

func (d *InMemoryStaffDirectory) SetStaffMembershipStatus(ctx context.Context, organizationID, userID, status string) (orgdomain.StaffMember, error) {
	now := time.Now().UTC()
	existing, err := d.GetOrganizationStaffMember(ctx, organizationID, userID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if existing == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	d.users.UpsertMembership(authdomain.Membership{
		UserID:         userID,
		OrganizationID: organizationID,
		RoleKey:        authdomain.RoleKey(existing.RoleKey),
		Status:         authdomain.MembershipStatus(strings.ToUpper(strings.TrimSpace(status))),
		UpdatedAt:      now,
	})
	m, err := d.GetOrganizationStaffMember(ctx, organizationID, userID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if m == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	return *m, nil
}

func (d *InMemoryStaffDirectory) UpdateUserPasswordHash(ctx context.Context, userID, passwordHash string, mustChange bool) error {
	return d.users.UpdatePassword(ctx, userID, passwordHash, mustChange, time.Now().UTC())
}

func newAdapterUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// ---------------------------------------------------------------------------
// Phase C Adapters: Email Recovery & Media Storage
// ---------------------------------------------------------------------------

type authEmailAdapter struct {
	sender email.EmailSender
}

// NewAuthEmailAdapter adapts an email.EmailSender to auth/application.EmailSender.
func NewAuthEmailAdapter(sender email.EmailSender) authapp.EmailSender {
	if sender == nil {
		sender = email.NoopEmailSender{}
	}
	return authEmailAdapter{sender: sender}
}

func (a authEmailAdapter) Enabled() bool {
	return a.sender != nil && a.sender.Enabled()
}

func (a authEmailAdapter) SendPasswordReset(ctx context.Context, toEmail, fullName, resetURL string, expiresIn time.Duration) error {
	if a.sender == nil || !a.sender.Enabled() {
		return email.ErrEmailUnavailable
	}
	greeting := strings.TrimSpace(fullName)
	if greeting == "" {
		greeting = "Hello"
	} else {
		greeting = "Hello " + greeting
	}
	mins := int(expiresIn.Minutes())
	if mins <= 0 {
		mins = 15
	}
	body := fmt.Sprintf(
		"%s,\n\nWe received a request to reset your Tevvit password.\n\nReset your password using this single-use link (valid for %d minutes):\n%s\n\nIf you did not request this change, you can safely ignore this message.\n",
		greeting,
		mins,
		resetURL,
	)
	return a.sender.Send(ctx, email.Message{
		To:       toEmail,
		Subject:  "Reset your Tevvit password",
		TextBody: body,
	})
}

// BuildMediaStorage constructs the configured MediaStorage adapter ("mock" or "cloudinary").
func BuildMediaStorage(provider string, cfg media.CloudinaryConfig) media.MediaStorage {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "cloudinary":
		return media.NewCloudinaryStorage(cfg, nil)
	default:
		return media.NewMockMediaStorage()
	}
}

type mediaStorageAdapter struct {
	storage media.MediaStorage
	policy  media.UploadPolicy
}

// NewMediaStorageAdapter adapts media.MediaStorage to workorders/application.MediaStoragePort.
func NewMediaStorageAdapter(storage media.MediaStorage) woapp.MediaStoragePort {
	return mediaStorageAdapter{
		storage: storage,
		policy:  media.DefaultUploadPolicy(),
	}
}

func (a mediaStorageAdapter) GenerateSignedUpload(ctx context.Context, organizationID, purpose, assetID, mimeType string, bytesSize int64) (woapp.SignedUploadGrant, error) {
	if a.storage == nil {
		return woapp.SignedUploadGrant{}, wodomain.ErrMediaStorageUnavailable
	}
	grant, err := a.storage.GenerateSignedUpload(ctx, media.SignedUploadRequest{
		OrganizationID: organizationID,
		Purpose:        media.AssetPurpose(strings.ToUpper(strings.TrimSpace(purpose))),
		AssetID:        assetID,
		MIMEType:       mimeType,
		SizeBytes:      bytesSize,
		ExpiresIn:      media.DefaultUploadGrantTTL,
	})
	if err != nil {
		return woapp.SignedUploadGrant{}, mapMediaErr(err)
	}
	return woapp.SignedUploadGrant{
		Provider:     grant.Provider,
		UploadURL:    grant.UploadURL,
		Timestamp:    grant.Timestamp,
		Signature:    grant.Signature,
		PublicID:     grant.PublicID,
		Folder:       grant.Folder,
		APIKey:       grant.APIKey,
		DeliveryType: grant.DeliveryType,
		IsPublic:     grant.IsPublic,
		ExpiresAt:    grant.ExpiresAt,
		Parameters:   grant.Parameters,
	}, nil
}

func (a mediaStorageAdapter) ValidateConfirmMetadata(organizationID, purpose, publicID, mimeType string, bytesSize int64) (string, string, error) {
	p := media.AssetPurpose(strings.ToUpper(strings.TrimSpace(purpose)))
	if !p.IsValid() || p.IsPublic() {
		return "", "", fmt.Errorf("%w: unsupported work-order attachment purpose %q", wodomain.ErrInvalidMediaAsset, purpose)
	}
	if err := a.policy.Validate(mimeType, bytesSize); err != nil {
		return "", "", mapMediaErr(err)
	}
	folder, err := media.BuildAssetFolder(organizationID, p)
	if err != nil {
		return "", "", mapMediaErr(err)
	}
	expectedPrefix := folder + "/"
	cleanPublicID := strings.TrimSpace(publicID)
	if !strings.HasPrefix(cleanPublicID, expectedPrefix) || len(cleanPublicID) <= len(expectedPrefix) || strings.Contains(cleanPublicID, "..") {
		return "", "", fmt.Errorf("%w: public_id does not belong to organization media namespace", wodomain.ErrInvalidMediaAsset)
	}
	return string(p), strings.ToLower(strings.TrimSpace(mimeType)), nil
}

func (a mediaStorageAdapter) VerifyUpload(ctx context.Context, publicID string, version int64, signature string) error {
	if a.storage == nil {
		return wodomain.ErrMediaStorageUnavailable
	}
	return mapMediaErr(a.storage.VerifyUploadResponse(ctx, publicID, version, signature))
}

func (a mediaStorageAdapter) BuildURLs(ctx context.Context, asset wodomain.MediaAsset) (string, string, error) {
	if a.storage == nil {
		return "", "", wodomain.ErrMediaStorageUnavailable
	}
	meta := media.AssetMetadata{
		Provider:        strings.ToLower(strings.TrimSpace(asset.Provider)),
		ProviderAssetID: asset.ProviderAssetID,
		PublicID:        asset.PublicID,
		Purpose:         media.AssetPurpose(strings.ToUpper(strings.TrimSpace(asset.Purpose))),
		MIMEType:        asset.MIMEType,
		SizeBytes:       asset.BytesSize,
		IsPublic:        false, // Work-order attachments are always authenticated/private.
	}
	thumb, err := a.storage.BuildThumbnailURL(ctx, meta, media.DeliveryURLOptions{ExpiresIn: media.DefaultSignedURLTTL})
	if err != nil {
		return "", "", mapMediaErr(err)
	}
	delivery, err := a.storage.BuildDeliveryURL(ctx, meta, media.DeliveryURLOptions{ExpiresIn: media.DefaultSignedURLTTL})
	if err != nil {
		return "", "", mapMediaErr(err)
	}
	return thumb, delivery, nil
}

func (a mediaStorageAdapter) DeleteAsset(ctx context.Context, asset wodomain.MediaAsset) error {
	if a.storage == nil {
		return wodomain.ErrMediaStorageUnavailable
	}
	err := a.storage.DeleteAsset(ctx, media.AssetMetadata{
		Provider:        strings.ToLower(strings.TrimSpace(asset.Provider)),
		ProviderAssetID: asset.ProviderAssetID,
		PublicID:        asset.PublicID,
		Purpose:         media.AssetPurpose(strings.ToUpper(strings.TrimSpace(asset.Purpose))),
		MIMEType:        asset.MIMEType,
		SizeBytes:       asset.BytesSize,
		IsPublic:        false,
	})
	return mapMediaErr(err)
}

func mapMediaErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, media.ErrStorageUnavailable) {
		return wodomain.ErrMediaStorageUnavailable
	}
	return fmt.Errorf("%w: %v", wodomain.ErrInvalidMediaAsset, err)
}

// StaffAlertNotifier words work order alerts for staff phones.
type StaffAlertNotifier struct {
	Push *notifapp.StaffPush
}

// NotifyStaff implements woapp.StaffNotifier.
func (n StaffAlertNotifier) NotifyStaff(ctx context.Context, organizationID string, a woapp.StaffAlert) {
	what := strings.TrimSpace(a.ReferenceID + " " + a.ItemName)
	price := notifapp.FormatMinorAmount(a.AmountMinor, a.Currency)
	var title, body string
	switch a.Kind {
	case woapp.StaffAlertPriceApproved:
		title, body = "Price approved", what+": the customer approved "+price+"."
	case woapp.StaffAlertPriceDeclined:
		title, body = "Price declined", what+": the customer declined "+price+"."
	case woapp.StaffAlertWantsToDecline:
		title, body = "Please call the customer", what+": they approved "+price+" but now tapped Decline."
	case woapp.StaffAlertWantsToApprove:
		title, body = "Please call the customer", what+": they declined "+price+" but now tapped Approve."
	case woapp.StaffAlertCancelRequested:
		title, body = "Customer wants to cancel", what+": confirm or keep the order."
	default:
		return
	}
	n.Push.NotifyShop(ctx, organizationID, notifapp.PushMessage{
		Title: title, Body: body, Tag: "order-" + a.WorkOrderID, OrderID: a.WorkOrderID,
	})
}

// WorkOrderMessageNotifier turns work order milestones into customer messages.
type WorkOrderMessageNotifier struct {
	Messages *notifapp.Service
}

// NotifyWorkOrderEvent implements woapp.WorkOrderEventNotifier.
func (n WorkOrderMessageNotifier) NotifyWorkOrderEvent(ctx context.Context, organizationID string, ev woapp.WorkOrderEvent) {
	if n.Messages == nil {
		return
	}
	n.Messages.NotifyWorkOrderEvent(ctx, organizationID, notifapp.MessageEventInput{
		Event: ev.Event, WorkOrderID: ev.WorkOrderID, ReferenceID: ev.ReferenceID, CustomerID: ev.CustomerID,
		ItemName: ev.ItemName, ActorUserID: ev.ActorUserID, QuotationID: ev.QuotationID,
		QuotationVersion: ev.QuotationVersion, QuoteTotalMinor: ev.QuoteTotalMinor, Currency: ev.Currency,
		WhatsAppMode: ev.WhatsAppMode, ExtraCharge: ev.ExtraCharge,
	})
}
