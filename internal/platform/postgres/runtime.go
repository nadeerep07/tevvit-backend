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
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	billingapp "github.com/tevvit/tevvit-backend/internal/modules/billing/application"
	custapp "github.com/tevvit/tevvit-backend/internal/modules/customers/application"
	custdomain "github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
	notifapp "github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	payapp "github.com/tevvit/tevvit-backend/internal/modules/payments/application"
	paydomain "github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
	reportsapp "github.com/tevvit/tevvit-backend/internal/modules/reports/application"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
	trackapp "github.com/tevvit/tevvit-backend/internal/modules/tracking/application"
	trackdomain "github.com/tevvit/tevvit-backend/internal/modules/tracking/domain"
	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/httpserver"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/email"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/webpush"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// RuntimeConfig configures the production PostgreSQL-backed API runtime.
type RuntimeConfig struct {
	JWTSecret             string
	AccessTokenTTL        time.Duration
	RefreshTokenTTL       time.Duration
	SessionPolicies       authdomain.SessionPolicies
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
	WhatsAppConfig        whatsapp.Config
	// MFAEncryptionKey (64 hex chars) enables HQ two-step sign-in; RequirePlatformMFA forces
	// every HQ admin to use it (staging and production).
	MFAEncryptionKey   string
	RequirePlatformMFA bool
	// WhatsAppAutoSend is true when the worker sends through Meta (provider meta with token and
	// phone number ID). Until then "automatic" messages wait for staff like "ask first".
	WhatsAppAutoSend bool
	// WebPushPrivateKey (base64url, 32 bytes) turns on phone alerts for staff; empty keeps them off.
	WebPushPrivateKey string
	// WebPushClient replaces the HTTP client for push services in tests.
	WebPushClient *http.Client
	// System describes this deployment on the HQ health page.
	System            httpserver.SystemInfo
	ProvisionerConfig tenant.ProvisionerConfig
	Argon2Params      *security.Argon2Params
}

// Runtime bundles the fully wired PostgreSQL-backed HTTP router and core runtime collaborators.
type Runtime struct {
	Router        http.Handler
	Users         *UserRepo
	Orgs          *OrganizationRepo
	Subs          *SubscriptionRepo
	Outbox        *OutboxRepo
	Notifications *notifapp.Service
	Billing       *billingapp.Service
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
	sessionPolicies := cfg.SessionPolicies
	if sessionPolicies == nil {
		sessionPolicies = authdomain.DefaultSessionPolicies()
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
	billingRepo, err := NewBillingRepo(db)
	if err != nil {
		return nil, err
	}
	billingSvc, err := billingapp.NewService(billingRepo)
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
		WithSessionPolicies(sessionPolicies).
		WithPasswordResetTokens(resetTokenRepo).
		WithEmailSender(httpserver.NewAuthEmailAdapter(emailSender)).
		WithAuthAuditLogger(rtAuthAuditAdapter{audit: auditRepo}).
		WithResetConfig(cfg.AppPublicWebURL, cfg.AuthResetTokenTTL)
	if strings.TrimSpace(cfg.MFAEncryptionKey) != "" {
		mfaCipher, err := security.NewMFACipher(cfg.MFAEncryptionKey)
		if err != nil {
			return nil, err
		}
		mfaRepo, err := NewMFARepo(db)
		if err != nil {
			return nil, err
		}
		authSvc.WithPlatformMFA(mfaRepo, mfaCipher, cfg.RequirePlatformMFA)
	} else if cfg.RequirePlatformMFA {
		return nil, errors.New("RequirePlatformMFA needs MFA_ENCRYPTION_KEY")
	}
	adminRepo, err := NewPlatformAdminRepo(db)
	if err != nil {
		return nil, err
	}
	authSvc.WithPlatformAdminStore(adminRepo)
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
		woapp.WithCancelRequestStore(NewCancelRequestRepo(starter, resolver.ResolveSchema)),
		woapp.WithLateAnswerStore(NewLateAnswerRepo(starter, resolver.ResolveSchema)),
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

	notifSvc.WithMessages(NewMessageRepo(starter, resolver.ResolveSchema), notifapp.MessageDeps{
		Customer: func(ctx context.Context, orgID, customerID string) (*notifapp.MessageCustomer, error) {
			c, err := custSvc.GetCustomer(ctx, orgID, customerID)
			if err != nil {
				return nil, err
			}
			return &notifapp.MessageCustomer{FullName: c.FullName, PhoneE164: c.PhoneE164, WhatsAppConsent: c.WhatsAppConsent}, nil
		},
		ShopName: func(ctx context.Context, orgID string) string {
			if org, err := orgSvc.GetOrganization(ctx, orgID); err == nil {
				return org.BusinessName
			}
			return ""
		},
		TrackingLink: func(ctx context.Context, orgID, workOrderID, actorUserID string) (string, error) {
			link, err := trackSvc.AddTrackingLink(ctx, orgID, workOrderID, actorUserID)
			return link.TrackURL, err
		},
		AutoSendAvailable: cfg.WhatsAppAutoSend,
		RenderTemplate:    whatsapp.RenderForEvent,
		TemplatePreviews:  func() any { return whatsapp.PreviewsByKind() },
		Logger:            logger,
	})
	woSvc.SetEventNotifier(httpserver.WorkOrderMessageNotifier{Messages: notifSvc})

	var staffPush *notifapp.StaffPush
	if strings.TrimSpace(cfg.WebPushPrivateKey) != "" {
		sender, err := webpush.NewSender(cfg.WebPushPrivateKey, "https://tevvit.com", cfg.WebPushClient)
		if err != nil {
			return nil, err
		}
		staffPush = notifapp.NewStaffPush(NewPushRepo(db), sender, logger)
		woSvc.SetStaffNotifier(httpserver.StaffAlertNotifier{Push: staffPush})
	}

	reportsSvc := reportsapp.NewService(NewReportsRepo(starter, resolver.ResolveSchema), func(ctx context.Context, orgID string) (reportsapp.ShopSettings, error) {
		org, err := orgSvc.GetOrganization(ctx, orgID)
		if err != nil {
			return reportsapp.ShopSettings{}, err
		}
		return reportsapp.ShopSettings{Timezone: org.Timezone, Currency: org.CurrencyCode}, nil
	}, nil)

	opsRepo, err := NewPlatformOpsRepo(db)
	if err != nil {
		return nil, err
	}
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
		BillingService:      billingSvc,
		CustomerService:     custSvc,
		WorkOrderService:    woSvc,
		PaymentService:      paySvc,
		ReportsService:      reportsSvc,
		TrackingService:     trackSvc,
		NotificationService: notifSvc,
		StaffPush:           staffPush,
		MediaStorage:        mediaStorage,
		CORSAllowedOrigins:  cfg.CORSAllowedOrigins,
		TrustedProxies:      cfg.TrustedProxies,
		PlatformAuditLogs:   auditRepo,
		PlatformOps:         opsRepo,
		PlatformAuditWriter: auditRepo,
		System:              cfg.System,
		WhatsAppWebhook: whatsapp.WebhookHandler{
			Config:         cfg.WhatsAppConfig,
			Deliveries:     outboxRepo,
			Replies:        rtWhatsAppReplyAdapter{wo: woSvc},
			CancelRequests: rtWhatsAppReplyAdapter{wo: woSvc},
			Responder:      whatsAppResponder(cfg, logger),
			Directory:      NewWhatsAppAnswersRepo(starter),
			Logger:         logger,
		},
	})

	return &Runtime{
		Router:        router,
		Users:         userRepo,
		Orgs:          orgRepo,
		Subs:          subRepo,
		Outbox:        outboxRepo,
		Notifications: notifSvc,
		Billing:       billingSvc,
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

// InOrderTx keeps the order locked while a payment is recorded.
func (a rtWorkOrderPaymentPortAdapter) InOrderTx(ctx context.Context, organizationID, workOrderID string, fn func(ctx context.Context) error) error {
	err := a.wo.InOrderTx(ctx, organizationID, workOrderID, fn)
	if errors.Is(err, wodomain.ErrWorkOrderNotFound) {
		return paydomain.ErrWorkOrderNotFound
	}
	return err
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
		Result:             auditResult(entry.Result),
		CreatedAt:          time.Now().UTC(),
	})
}

func auditResult(r string) string {
	if r == "FAILURE" {
		return "FAILURE"
	}
	return "SUCCESS"
}

// whatsAppResponder returns the client used to answer customers, or nil (no answers) when
// WhatsApp Business sending is not configured.
func whatsAppResponder(cfg RuntimeConfig, logger *slog.Logger) whatsapp.Responder {
	if !cfg.WhatsAppAutoSend {
		return nil
	}
	client, err := whatsapp.NewCloudAPIClient(cfg.WhatsAppConfig, nil)
	if err != nil {
		logger.Warn("whatsapp answers disabled: outbound configuration incomplete", "error", err)
		return nil
	}
	return client
}
