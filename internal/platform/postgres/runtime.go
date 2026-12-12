package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	custapp "github.com/tevvit/tevvit-backend/internal/modules/customers/application"
	custdomain "github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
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
	"github.com/tevvit/tevvit-backend/internal/platform/httpserver"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/email"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// RuntimeConfig configures the production PostgreSQL-backed API runtime.
type RuntimeConfig struct {
	JWTSecret             string
	AccessTokenTTL        time.Duration
	RefreshTokenTTL       time.Duration
	AuthResetTokenTTL     time.Duration
	AppPublicWebURL       string
	EmailProvider         string
	SMTPHost              string
	SMTPPort              string
	SMTPFrom              string
	SMTPUsername          string
	SMTPPassword          string
	StorageProvider       string
	CloudinaryConfig      media.CloudinaryConfig
	CookieSecure          bool
	CORSAllowedOrigins    []string
	TrustedProxies        []string
	PlatformAdminEmails   []string
	AllowEnvAdminFallback bool
	TrackingBaseURL       string
	ApprovalNonceSecret   string
	ProvisionerConfig     tenant.ProvisionerConfig
	Argon2Params          *security.Argon2Params
}

// Runtime bundles the fully wired PostgreSQL-backed HTTP router and core runtime collaborators.
type Runtime struct {
	Router        http.Handler
	Users         *UserRepo
	Orgs          *OrganizationRepo
	Subs          *SubscriptionRepo
	Outbox        *OutboxRepo
	Notifications *notifapp.Service
	EmailSender   email.EmailSender
	MediaStorage  media.MediaStorage
	Readiness     *ReadinessChecker
	Resolver      *SchemaResolver
	Starter       *tenant.SQLTxStarter
}

// BuildAPIRuntime wires all 14 PostgreSQL repository adapters (platform + tenant schemas + outbox)
// into the Tevvit HTTP router with zero in-memory repositories.
func BuildAPIRuntime(db *sql.DB, cfg RuntimeConfig, logger *slog.Logger) (*Runtime, error) {
	if db == nil {
		return nil, errors.New("postgres runtime requires non-nil *sql.DB")
	}
	if logger == nil {
		logger = slog.Default()
	}

	accessTTL := cfg.AccessTokenTTL
	if accessTTL <= 0 {
		accessTTL = 15 * time.Minute
	}
	refreshTTL := cfg.RefreshTokenTTL
	if refreshTTL <= 0 {
		refreshTTL = 7 * 24 * time.Hour
	}

	jwtSigner, err := security.NewJWTSigner(cfg.JWTSecret, accessTTL)
	if err != nil {
		return nil, fmt.Errorf("initialize jwt signer: %w", err)
	}

	argonParams := security.DefaultArgon2Params()
	if cfg.Argon2Params != nil {
		argonParams = *cfg.Argon2Params
	}
	hasher := security.NewArgon2Hasher(argonParams)

	resolver, err := NewSchemaResolver(db)
	if err != nil {
		return nil, err
	}
	readiness, err := NewReadinessChecker(db)
	if err != nil {
		return nil, err
	}
	starter, err := NewTxStarter(db)
	if err != nil {
		return nil, err
	}

	userRepo, err := NewUserRepo(
		db,
		WithPlatformAdminEmails(cfg.PlatformAdminEmails...),
		WithAllowEnvAdminFallback(cfg.AllowEnvAdminFallback),
	)
	if err != nil {
		return nil, err
	}
	sessionRepo, err := NewSessionRepo(db)
	if err != nil {
		return nil, err
	}
	orgRepo, err := NewOrganizationRepo(db)
	if err != nil {
		return nil, err
	}

	provCfg := cfg.ProvisionerConfig
	if provCfg.Logger == nil {
		provCfg.Logger = logger
	}
	provisionerAdapter, err := NewTenantProvisionerAdapter(db, provCfg)
	if err != nil {
		return nil, err
	}

	subRepo, err := NewSubscriptionRepo(db)
	if err != nil {
		return nil, err
	}
	auditRepo, err := NewAuditLogRepo(db)
	if err != nil {
		return nil, err
	}
	resetTokenRepo, err := NewPasswordResetTokenRepo(db)
	if err != nil {
		return nil, err
	}
	tourRepo, err := NewProductTourRepo(db, starter, resolver)
	if err != nil {
		return nil, err
	}

	// Tenant-schema PostgreSQL repositories
	customerRepo := NewCustomerRepo(starter, resolver.ResolveSchema)
	categoryRepo := NewServiceCategoryRepo(starter, resolver.ResolveSchema)
	woRepo := NewWorkOrderRepo(starter, resolver.ResolveSchema)
	inspectionRepo := NewInspectionRepo(starter, resolver.ResolveSchema)
	quotationRepo := NewQuotationRepo(starter, resolver.ResolveSchema)
	handoverRepo := NewHandoverRepo(starter, resolver.ResolveSchema)
	mediaAssetRepo := NewMediaAssetRepo(starter, resolver.ResolveSchema)
	paymentRepo := NewPaymentRepo(starter, resolver.ResolveSchema)
	trackingRepo := NewTrackingRepo(starter, resolver.ResolveSchema)
	outboxRepo := NewOutboxRepo(starter, resolver.ResolveSchema)

	emailSender := email.NewSenderFromConfig(cfg.EmailProvider, email.SMTPConfig{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		From:     cfg.SMTPFrom,
		Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword,
	})
	mediaStorage := httpserver.BuildMediaStorage(cfg.StorageProvider, cfg.CloudinaryConfig)

	// Application services wired exclusively to PostgreSQL repositories
	authSvc := authapp.NewService(userRepo, sessionRepo, hasher, jwtSigner, refreshTTL).
		WithPasswordResetTokens(resetTokenRepo).
		WithEmailSender(httpserver.NewAuthEmailAdapter(emailSender)).
		WithAuthAuditLogger(rtAuthAuditAdapter{audit: auditRepo}).
		WithResetConfig(cfg.AppPublicWebURL, cfg.AuthResetTokenTTL)
	subSvc := subapp.NewService(subRepo)
	orgSvc := orgapp.NewService(
		orgRepo,
		orgapp.WithProvisioner(provisionerAdapter),
		orgapp.WithSubscriptionService(subSvc),
		orgapp.WithMembershipDirectory(userRepo.AsMembershipDirectory()),
		orgapp.WithOwnerProvisioner(userRepo),
		orgapp.WithSessionRevoker(rtSessionRevokerAdapter{auth: authSvc}),
		orgapp.WithStaffDirectory(userRepo),
		orgapp.WithAuditLogRepository(auditRepo),
		orgapp.WithPasswordHasher(hasher),
	)
	authSvc.WithOrganizationStatusChecker(orgSvc)
	custSvc := custapp.NewService(
		customerRepo,
		custapp.WithEntitlementsChecker(rtCustomerEntitlementsAdapter{sub: subSvc}),
	)
	woSvc := woapp.NewService(
		categoryRepo,
		woRepo,
		woapp.WithInspectionRepository(inspectionRepo),
		woapp.WithQuotationRepository(quotationRepo),
		woapp.WithHandoverRepository(handoverRepo),
		woapp.WithMediaAssetRepository(mediaAssetRepo),
		woapp.WithMediaStorage(httpserver.NewMediaStorageAdapter(mediaStorage)),
		woapp.WithEntitlementsChecker(rtWorkOrderEntitlementsAdapter{sub: subSvc}),
		woapp.WithOrganizationConfigReader(rtOrgConfigAdapter{org: orgSvc}),
		woapp.WithCustomerReader(rtCustomerSummaryAdapter{customers: custSvc}),
	)
	paySvc := payapp.NewService(
		paymentRepo,
		payapp.WithEntitlementsChecker(rtPaymentEntitlementsAdapter{sub: subSvc}),
		payapp.WithWorkOrderPort(rtWorkOrderPaymentPortAdapter{wo: woSvc}),
	)
	woSvc.SetPaymentReader(rtPaymentSummaryReaderAdapter{payments: paySvc})
	notifSvc := notifapp.NewService(outboxRepo)

	woTrackAdapter := rtTrackingWorkOrderAdapter{wo: woSvc}
	var trackOpts []trackapp.Option
	if strings.TrimSpace(cfg.TrackingBaseURL) != "" {
		trackOpts = append(trackOpts, trackapp.WithTrackBaseURL(cfg.TrackingBaseURL))
	}
	trackSvc := trackapp.NewService(
		trackingRepo,
		woTrackAdapter,
		rtTrackingOrgBrandingAdapter{org: orgSvc},
		woTrackAdapter,
		trackOpts...,
	)

	router := httpserver.NewRouterWithDeps(httpserver.Dependencies{
		Logger:              logger,
		Checker:             readiness,
		AuthService:         authSvc,
		TokenVerifier:       jwtSigner,
		CookieSecure:        cfg.CookieSecure,
		RefreshTTL:          refreshTTL,
		ProductTourRepo:     tourRepo,
		OrgService:          orgSvc,
		SubService:          subSvc,
		CustomerService:     custSvc,
		WorkOrderService:    woSvc,
		PaymentService:      paySvc,
		TrackingService:     trackSvc,
		NotificationService: notifSvc,
		MediaStorage:        mediaStorage,
		CORSAllowedOrigins:  cfg.CORSAllowedOrigins,
		TrustedProxies:      cfg.TrustedProxies,
	})

	return &Runtime{
		Router:        router,
		Users:         userRepo,
		Orgs:          orgRepo,
		Subs:          subRepo,
		Outbox:        outboxRepo,
		Notifications: notifSvc,
		EmailSender:   emailSender,
		MediaStorage:  mediaStorage,
		Readiness:     readiness,
		Resolver:      resolver,
		Starter:       starter,
	}, nil
}

// ---------------------------------------------------------------------------
// Cross-module service adapters (zero in-memory dependencies)
// ---------------------------------------------------------------------------

type rtSessionRevokerAdapter struct {
	auth *authapp.Service
}

func (a rtSessionRevokerAdapter) RevokeOrganizationSessions(ctx context.Context, organizationID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.RevokeOrganizationSessions(ctx, organizationID)
}

func (a rtSessionRevokerAdapter) RevokeUserOrganizationSessions(ctx context.Context, userID, organizationID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.RevokeUserOrganizationSessions(ctx, userID, organizationID)
}

func (a rtSessionRevokerAdapter) RevokeAllUserSessions(ctx context.Context, userID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.LogoutAll(ctx, userID)
}

type rtCustomerEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a rtCustomerEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
	ent, err := a.sub.ResolveEntitlements(ctx, organizationID)
	if err != nil {
		if errors.Is(err, subdomain.ErrAgreementNotFound) {
			return nil
		}
		return err
	}
	if !ent.CanWriteOperations() {
		return custdomain.ErrSubscriptionReadOnly
	}
	return nil
}

type rtWorkOrderEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a rtWorkOrderEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
	ent, err := a.sub.ResolveEntitlements(ctx, organizationID)
	if err != nil {
		if errors.Is(err, subdomain.ErrAgreementNotFound) {
			return nil
		}
		return err
	}
	if !ent.CanWriteOperations() {
		return wodomain.ErrSubscriptionReadOnly
	}
	return nil
}

type rtOrgConfigAdapter struct {
	org *orgapp.Service
}

func (a rtOrgConfigAdapter) GetReferenceConfig(ctx context.Context, organizationID string) (woapp.ReferenceConfig, error) {
	org, err := a.org.GetOrganization(ctx, organizationID)
	if err != nil {
		return woapp.ReferenceConfig{}, err
	}
	return woapp.ReferenceConfig{
		Format: tenant.ReferenceFormat{
			Prefix:      org.RefPrefix,
			Padding:     org.RefPadding,
			IncludeYear: org.RefIncludeYear,
		},
		CurrencyCode: org.CurrencyCode,
	}, nil
}

type rtCustomerSummaryAdapter struct {
	customers *custapp.Service
}

func (a rtCustomerSummaryAdapter) GetCustomerSummary(ctx context.Context, organizationID, customerID string) (*woapp.CustomerSummary, error) {
	c, err := a.customers.GetCustomer(ctx, organizationID, customerID)
	if err != nil {
		if errors.Is(err, custdomain.ErrCustomerNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &woapp.CustomerSummary{
		ID:              c.ID,
		FullName:        c.FullName,
		Phone:           c.PhoneE164,
		WhatsAppConsent: c.WhatsAppConsent,
	}, nil
}

type rtPaymentEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a rtPaymentEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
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

type rtWorkOrderPaymentPortAdapter struct {
	wo *woapp.Service
}

func (a rtWorkOrderPaymentPortAdapter) GetWorkOrderPaymentTarget(ctx context.Context, organizationID, workOrderID string) (*payapp.WorkOrderPaymentTarget, error) {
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

func (a rtWorkOrderPaymentPortAdapter) UpdateWorkOrderPaymentTotals(ctx context.Context, organizationID, workOrderID string, totalPaidMinor int64, paymentStatus paydomain.PaymentStatus) error {
	err := a.wo.UpdatePaymentTotals(ctx, organizationID, workOrderID, totalPaidMinor, wodomain.PaymentStatus(paymentStatus))
	if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
		return paydomain.ErrWorkOrderNotFound
	}
	return err
}

type rtPaymentSummaryReaderAdapter struct {
	payments *payapp.Service
}

func (a rtPaymentSummaryReaderAdapter) ListPaymentsByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]woapp.PaymentSummary, error) {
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

type rtTrackingWorkOrderAdapter struct {
	wo *woapp.Service
}

func (a rtTrackingWorkOrderAdapter) GetTrackingSnapshot(ctx context.Context, organizationID, workOrderID string) (*trackapp.WorkOrderSnapshot, error) {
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
				ID:           q.ID,
				WorkOrderID:  q.WorkOrderID,
				Version:      q.Version,
				Status:       string(q.Status),
				TotalMinor:   q.TotalMinor,
				CurrencyCode: q.CurrencyCode,
				Diagnosis:    q.Diagnosis,
				ExpiresAt:    q.ExpiresAt,
				CanDecide:    q.CanDecide(now),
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

func (a rtTrackingWorkOrderAdapter) DecideFromCustomerPortal(
	ctx context.Context,
	organizationID, workOrderID, quotationID string,
	expectedVersion int,
	decision, reason, idempotencyKey string,
) (trackapp.QuotationDecisionResult, error) {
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

type rtTrackingOrgBrandingAdapter struct {
	org *orgapp.Service
}

func (a rtTrackingOrgBrandingAdapter) GetPublicBranding(ctx context.Context, organizationID string) (trackdomain.PublicOrgBranding, error) {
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

type rtAuthAuditAdapter struct {
	audit *AuditLogRepo
}

func (a rtAuthAuditAdapter) RecordAuthAudit(ctx context.Context, entry authapp.AuthAuditEntry) error {
	if a.audit == nil {
		return nil
	}
	id, err := security.NewUUIDv4()
	if err != nil {
		return err
	}
	return a.audit.Record(ctx, orgdomain.PlatformAuditLog{
		ID:                 id,
		ActorUserID:        entry.ActorUserID,
		ActorEmail:         entry.ActorEmail,
		ActorAudience:      entry.ActorAudience,
		Action:             entry.Action,
		TargetResourceType: entry.ResourceType,
		TargetResourceID:   entry.ResourceID,
		AfterJSON:          entry.AfterJSON,
		RequestID:          entry.RequestID,
		Result:             "SUCCESS",
		CreatedAt:          time.Now().UTC(),
	})
}
