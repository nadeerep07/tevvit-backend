package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tevvit/tevvit-backend/internal/platform/platformops"
	"log/slog"
	"net/http"
	"strings"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	authtransport "github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	billingapp "github.com/tevvit/tevvit-backend/internal/modules/billing/application"
	billingtransport "github.com/tevvit/tevvit-backend/internal/modules/billing/transport"
	custapp "github.com/tevvit/tevvit-backend/internal/modules/customers/application"
	custdomain "github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
	custtransport "github.com/tevvit/tevvit-backend/internal/modules/customers/transport"
	"github.com/tevvit/tevvit-backend/internal/modules/health"
	notifapp "github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	notiftransport "github.com/tevvit/tevvit-backend/internal/modules/notifications/transport"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	orgtransport "github.com/tevvit/tevvit-backend/internal/modules/organizations/transport"
	payapp "github.com/tevvit/tevvit-backend/internal/modules/payments/application"
	paytransport "github.com/tevvit/tevvit-backend/internal/modules/payments/transport"
	producttourapp "github.com/tevvit/tevvit-backend/internal/modules/producttour/application"
	producttourtransport "github.com/tevvit/tevvit-backend/internal/modules/producttour/transport"
	reportsapp "github.com/tevvit/tevvit-backend/internal/modules/reports/application"
	reportstransport "github.com/tevvit/tevvit-backend/internal/modules/reports/transport"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
	subtransport "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/transport"
	trackapp "github.com/tevvit/tevvit-backend/internal/modules/tracking/application"
	tracktransport "github.com/tevvit/tevvit-backend/internal/modules/tracking/transport"
	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	wotransport "github.com/tevvit/tevvit-backend/internal/modules/workorders/transport"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// Dependencies holds explicit constructor-injected collaborators for the HTTP router.
type Dependencies struct {
	Logger           *slog.Logger
	Checker          health.ReadinessChecker
	AuthService      *authapp.Service
	TokenVerifier    authtransport.TokenVerifier
	CookieSecure     bool
	RefreshTTL       time.Duration
	ProductTourRepo  producttourapp.Repository
	OrgService       *orgapp.Service
	SubService       *subapp.Service
	BillingService   *billingapp.Service
	CustomerService  *custapp.Service
	WorkOrderService *woapp.Service
	PaymentService   *payapp.Service
	// ReportsService serves the owner's sales and needs-attention reports; nil answers 503.
	ReportsService      *reportsapp.Service
	TrackingService     *trackapp.Service
	NotificationService *notifapp.Service
	// StaffPush sends phone alerts to staff; nil turns them off.
	StaffPush          *notifapp.StaffPush
	MediaStorage       media.MediaStorage
	CORSAllowedOrigins []string
	TrustedProxies     []string
	LoginRateLimiter   *authtransport.AuthRateLimiter
	RefreshRateLimiter *authtransport.AuthRateLimiter
	// LoginLockout locks an email or IP after repeated failed logins; nil uses the defaults.
	LoginLockout    *authtransport.LoginLockout
	WhatsAppWebhook whatsapp.WebhookHandler
	// PlatformAuditLogs serves the HQ global audit log; nil answers 503.
	PlatformAuditLogs PlatformAuditLogReader
	// PlatformOps serves the HQ overview, cross-shop invoices, health and announcements; nil answers 503.
	PlatformOps platformops.Store
	// PlatformAuditWriter records HQ announcement actions; nil skips auditing.
	PlatformAuditWriter PlatformAuditWriter
	// System describes this deployment on the HQ health page.
	System SystemInfo
}

// NewRouter builds the core HTTP handler with safe local defaults while preserving backward compatibility.
func NewRouter(logger *slog.Logger, checker health.ReadinessChecker) http.Handler {
	return NewRouterWithDeps(Dependencies{
		Logger:  logger,
		Checker: checker,
	})
}

// NewRouterWithDeps builds the HTTP router with standard security headers, request recovery,
// health/readiness probes, auth endpoints, and authenticated /api/v1 module routes.
func NewRouterWithDeps(deps Dependencies) http.Handler {
	mux := http.NewServeMux()

	healthHandler := health.Handler{
		ServiceName: "tevvit-api",
		Version:     "0.1.0",
		Checker:     deps.Checker,
	}

	mux.HandleFunc("GET /healthz", healthHandler.Healthz)
	mux.HandleFunc("GET /readyz", healthHandler.Readyz)
	mux.HandleFunc("GET /api/v1/app-config", handleAppConfig)

	authSvc := deps.AuthService
	tokenVerifier := deps.TokenVerifier
	refreshTTL := deps.RefreshTTL
	if refreshTTL <= 0 {
		refreshTTL = 7 * 24 * time.Hour
	}

	var defaultUsers *authapp.InMemoryUserRepository
	if authSvc == nil {
		signer, _ := security.NewJWTSigner("tevvit-local-dev-jwt-secret-change-in-production-32b", 15*time.Minute)
		hasher := security.NewArgon2Hasher(security.DefaultArgon2Params())
		defaultUsers = authapp.NewInMemoryUserRepository()
		authSvc = authapp.NewService(
			defaultUsers,
			authapp.NewInMemorySessionRepository(),
			hasher,
			signer,
			refreshTTL,
		)
		if tokenVerifier == nil {
			tokenVerifier = signer
		}
	}

	subSvc := deps.SubService
	if subSvc == nil {
		subSvc = subapp.NewService(subapp.NewInMemorySubscriptionRepository())
	}

	orgSvc := deps.OrgService
	if orgSvc == nil {
		var orgOpts []orgapp.Option
		orgOpts = append(orgOpts, orgapp.WithSubscriptionService(subSvc))
		orgOpts = append(orgOpts, orgapp.WithSessionRevoker(httpSessionRevokerAdapter{auth: authSvc}))
		if defaultUsers != nil {
			orgOpts = append(orgOpts, orgapp.WithStaffDirectory(NewInMemoryStaffDirectory(defaultUsers)))
		}
		orgSvc = orgapp.NewService(
			orgapp.NewInMemoryOrganizationRepository(),
			orgOpts...,
		)
	}
	authSvc.WithOrganizationStatusChecker(orgSvc)

	custSvc := deps.CustomerService
	if custSvc == nil {
		custSvc = custapp.NewService(
			custapp.NewInMemoryCustomerRepository(),
			custapp.WithEntitlementsChecker(customerEntitlementsAdapter{sub: subSvc}),
		)
	}

	woSvc := deps.WorkOrderService
	if woSvc == nil {
		storage := deps.MediaStorage
		if storage == nil {
			storage = media.NewMockMediaStorage()
		}
		woSvc = woapp.NewService(
			woapp.NewInMemoryServiceCategoryRepository(),
			woapp.NewInMemoryWorkOrderRepository(),
			woapp.WithEntitlementsChecker(workOrderEntitlementsAdapter{sub: subSvc}),
			woapp.WithOrganizationConfigReader(orgConfigAdapter{org: orgSvc}),
			woapp.WithCustomerReader(customerSummaryAdapter{customers: custSvc}),
			woapp.WithMediaStorage(NewMediaStorageAdapter(storage)),
		)
	}

	notifSvc := deps.NotificationService
	if notifSvc == nil {
		// Database-free mode: messages are kept in memory and links open WhatsApp on the device.
		notifSvc = notifapp.NewService(notifapp.NewInMemoryNotificationRepository()).
			WithMessages(notifapp.NewInMemoryMessageStore(), notifapp.MessageDeps{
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
				Logger: deps.Logger,
			})
		if deps.WorkOrderService == nil {
			woSvc.SetEventNotifier(WorkOrderMessageNotifier{Messages: notifSvc})
		}
	}

	paySvc := deps.PaymentService
	if paySvc == nil {
		paySvc = payapp.NewService(
			payapp.NewInMemoryPaymentRepository(),
			payapp.WithEntitlementsChecker(paymentEntitlementsAdapter{sub: subSvc}),
			payapp.WithWorkOrderPort(workOrderPaymentPortAdapter{wo: woSvc}),
		)
	}
	woSvc.SetPaymentReader(paymentSummaryReaderAdapter{payments: paySvc})

	trackSvc := deps.TrackingService
	if trackSvc == nil {
		woTrackAdapter := trackingWorkOrderAdapter{wo: woSvc}
		trackSvc = trackapp.NewService(
			trackapp.NewInMemoryTrackingRepository(),
			woTrackAdapter,
			trackingOrgBrandingAdapter{org: orgSvc},
			woTrackAdapter,
		)
	}

	authHandler := authtransport.Handler{
		Service:      authSvc,
		CookieSecure: deps.CookieSecure,
		RefreshTTL:   refreshTTL,
	}
	orgHandler := orgtransport.Handler{
		Service: orgSvc,
	}
	subHandler := subtransport.Handler{
		Service:   subSvc,
		OrgExists: orgSvc.Exists,
		Billing:   deps.BillingService,
	}
	billingHandler := billingtransport.Handler{Service: deps.BillingService, Subscriptions: subSvc}
	custHandler := custtransport.Handler{
		Service: custSvc,
	}
	woHandler := wotransport.Handler{
		Service: woSvc,
	}
	payHandler := paytransport.Handler{
		Service: paySvc,
	}
	trackHandler := tracktransport.Handler{
		Service: trackSvc,
	}
	notifHandler := notiftransport.Handler{
		Service: notifSvc,
	}
	publicTrackLimiter := tracktransport.NewPublicRateLimiter(120, time.Minute, deps.TrustedProxies...)
	loginLimiter := deps.LoginRateLimiter
	if loginLimiter == nil {
		loginLimiter = authtransport.NewAuthRateLimiter(60, 30, time.Minute, deps.TrustedProxies)
	}
	loginLockout := deps.LoginLockout
	if loginLockout == nil {
		loginLockout = authtransport.NewLoginLockout(authtransport.LoginLockoutConfig{TrustedProxies: deps.TrustedProxies})
	}
	refreshLimiter := deps.RefreshRateLimiter
	if refreshLimiter == nil {
		refreshLimiter = authtransport.NewAuthRateLimiter(120, 0, time.Minute, deps.TrustedProxies)
	}

	authenticate := authtransport.Authenticate(tokenVerifier, authSvc)
	requirePasswordChanged := authtransport.RequirePasswordChanged(authSvc)
	requireCSRF := authtransport.RequireCSRF()
	requireShop := authtransport.RequireAudience(authdomain.AudienceShop)
	requireActiveOrg := requireActiveOrganization(orgSvc)
	requireShopActive := func(next http.Handler) http.Handler {
		return requirePasswordChanged(requireShop(requireActiveOrg(next)))
	}
	requirePlatformAdmin := authtransport.RequireAudience(authdomain.AudiencePlatformAdmin)
	requirePlatformProtected := func(next http.Handler) http.Handler {
		return requirePasswordChanged(requirePlatformAdmin(next))
	}
	requireBrandingWrite := authtransport.RequirePermission(authdomain.PermBrandingManage)
	requireCustomersRead := authtransport.RequirePermission(authdomain.PermCustomersRead)
	requireCustomersCreate := authtransport.RequirePermission(authdomain.PermCustomersCreate)
	requireCustomersUpdate := authtransport.RequirePermission(authdomain.PermCustomersUpdate)
	requireCategoriesManage := authtransport.RequirePermission(authdomain.PermCategoriesManage)
	requireWorkOrdersRead := authtransport.RequirePermission(authdomain.PermWorkOrdersReadAll)
	requireWorkOrdersCreate := authtransport.RequirePermission(authdomain.PermWorkOrdersCreate)
	requireWorkOrdersInspect := authtransport.RequirePermission(authdomain.PermWorkOrdersInspect)
	requireQuotationsCreate := authtransport.RequirePermission(authdomain.PermQuotationsCreate)
	requireQuotationsManualDecision := authtransport.RequirePermission(authdomain.PermQuotationsRecordManualDecision)
	requirePaymentsRecord := authtransport.RequirePermission(authdomain.PermPaymentsRecord)
	requirePaymentsRead := authtransport.RequirePermission(authdomain.PermPaymentsRead)
	requireFinancialView := authtransport.RequirePermission(authdomain.PermDashboardViewFinancial)
	requireHandoversConfirm := authtransport.RequirePermission(authdomain.PermHandoversConfirm)
	requirePlatformOrgManage := authtransport.RequirePermission(authdomain.PermPlatformOrganizationsManage)
	requirePlatformSubManage := authtransport.RequirePermission(authdomain.PermPlatformSubscriptionsManage)

	// Public authentication & recovery endpoints (rate-limited per IP and email)
	mux.Handle("POST /api/v1/auth/login", loginLimiter.Middleware(loginLockout.Middleware(http.HandlerFunc(authHandler.Login))))
	// HQ two-step sign-in (SEC-T401-01): same per-IP limits and lockout as password login.
	mfaGuard := func(h http.HandlerFunc) http.Handler { return loginLimiter.Middleware(loginLockout.Middleware(h)) }
	mux.Handle("POST /api/v1/auth/mfa/verify", mfaGuard(authHandler.MFAVerify))
	mux.Handle("POST /api/v1/auth/mfa/totp/enroll", mfaGuard(authHandler.MFAEnroll))
	mux.Handle("POST /api/v1/auth/mfa/totp/confirm", mfaGuard(authHandler.MFAConfirm))
	mux.Handle("POST /api/v1/auth/refresh", refreshLimiter.Middleware(http.HandlerFunc(authHandler.Refresh)))
	mux.Handle("GET /api/v1/auth/recovery-config", http.HandlerFunc(authHandler.RecoveryConfig))
	mux.Handle("POST /api/v1/auth/forgot-password", loginLimiter.Middleware(http.HandlerFunc(authHandler.ForgotPassword)))
	mux.Handle("POST /api/v1/auth/reset-password", loginLimiter.Middleware(http.HandlerFunc(authHandler.ResetPassword)))

	// Authenticated session & identity endpoints (exempt from RequirePasswordChanged)
	mux.Handle("POST /api/v1/auth/change-password", authenticate(requireCSRF(http.HandlerFunc(authHandler.ChangePassword))))
	mux.Handle("POST /api/v1/auth/logout", authenticate(requireCSRF(http.HandlerFunc(authHandler.Logout))))
	mux.Handle("POST /api/v1/auth/logout-all", authenticate(requireCSRF(http.HandlerFunc(authHandler.LogoutAll))))
	mux.Handle("POST /api/v1/auth/logout-other", authenticate(requireCSRF(http.HandlerFunc(authHandler.LogoutOther))))
	mux.Handle("GET /api/v1/me", authenticate(http.HandlerFunc(handleMe(authSvc, orgSvc))))

	// Authenticated Shop Organizations, Branding, Entitlements, Staff & Notifications endpoints
	mux.Handle("GET /api/v1/organizations", authenticate(requirePasswordChanged(requireShop(http.HandlerFunc(orgHandler.ListUserOrganizations)))))
	mux.Handle("GET /api/v1/organization", authenticate(requireShopActive(http.HandlerFunc(orgHandler.GetOrganization))))
	mux.Handle("PATCH /api/v1/organization", authenticate(requireCSRF(requireShopActive(requireBrandingWrite(http.HandlerFunc(orgHandler.UpdateOrganizationBranding))))))
	logoStorage := deps.MediaStorage
	if logoStorage == nil {
		logoStorage = media.NewMockMediaStorage()
	}
	logoHandler := logoUploadHandler{storage: logoStorage}
	mux.Handle("POST /api/v1/organization/logo/presign", authenticate(requireCSRF(requireShopActive(requireBrandingWrite(http.HandlerFunc(logoHandler.Presign))))))
	mux.Handle("POST /api/v1/organization/logo/confirm", authenticate(requireCSRF(requireShopActive(requireBrandingWrite(http.HandlerFunc(logoHandler.Confirm))))))
	mux.Handle("GET /api/v1/organization/entitlements", authenticate(requireShopActive(http.HandlerFunc(subHandler.GetOrganizationEntitlements))))
	requireBillingView := authtransport.RequirePermission(authdomain.PermSubscriptionView)
	mux.Handle("GET /api/v1/organization/billing/invoices", authenticate(requireShopActive(requireBillingView(http.HandlerFunc(billingHandler.ListOrganizationInvoices)))))
	mux.Handle("GET /api/v1/organization/billing/payment-instructions", authenticate(requireShopActive(requireBillingView(http.HandlerFunc(billingHandler.GetOrganizationPaymentInstructions)))))
	mux.Handle("GET /api/v1/organization/billing/invoices/{invoice_id}/pdf", authenticate(requireShopActive(requireBillingView(http.HandlerFunc(billingHandler.GetOrganizationInvoicePDF)))))
	mux.Handle("POST /api/v1/organization/billing/invoices/{invoice_id}/payment-reports", authenticate(requireCSRF(requireShopActive(requireBillingView(http.HandlerFunc(billingHandler.ReportOrganizationPayment))))))
	mux.Handle("GET /api/v1/organization/staff", authenticate(requireShopActive(http.HandlerFunc(orgHandler.ListOrganizationStaff))))
	mux.Handle("POST /api/v1/organization/staff", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(orgHandler.CreateOrganizationStaff)))))
	mux.Handle("PATCH /api/v1/organization/staff/{user_id}", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(orgHandler.UpdateOrganizationStaff)))))
	mux.Handle("POST /api/v1/organization/staff/{user_id}/deactivate", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(orgHandler.DeactivateOrganizationStaff)))))
	mux.Handle("POST /api/v1/organization/staff/{user_id}/reactivate", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(orgHandler.ReactivateOrganizationStaff)))))
	mux.Handle("POST /api/v1/organization/staff/{user_id}/reset-password", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(orgHandler.ResetOrganizationStaffPassword)))))
	// Customer WhatsApp messages: owners/managers choose AUTO/ASK/OFF per event; staff send or skip.
	requireMessageSettings := requireBrandingWrite
	msgRead := func(h http.HandlerFunc) http.Handler {
		return authenticate(requireShopActive(requireWorkOrdersRead(h)))
	}
	msgWrite := func(h http.HandlerFunc) http.Handler {
		return authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(h))))
	}
	mux.Handle("GET /api/v1/organization/message-settings", msgRead(notifHandler.GetMessageSettings))
	mux.Handle("PUT /api/v1/organization/message-settings", authenticate(requireCSRF(requireShopActive(requireMessageSettings(http.HandlerFunc(notifHandler.SaveMessageSettings))))))
	mux.Handle("GET /api/v1/organization/messages", msgRead(notifHandler.ListMessages))
	mux.Handle("POST /api/v1/organization/messages/{id}/prepare", msgWrite(notifHandler.PrepareMessage))
	mux.Handle("POST /api/v1/organization/messages/{id}/send", msgWrite(notifHandler.SendMessage))
	mux.Handle("POST /api/v1/organization/messages/{id}/skip", msgWrite(notifHandler.SkipMessage))
	mux.Handle("GET /api/v1/organization/notifications", authenticate(requireShopActive(http.HandlerFunc(notifHandler.ListNotifications))))
	mux.Handle("POST /api/v1/organization/notifications/dismiss-failed", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(notifHandler.DismissFailedNotifications)))))
	mux.Handle("POST /api/v1/organization/notifications/{id}/dismiss", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(notifHandler.DismissNotification)))))
	mux.Handle("POST /api/v1/organization/notifications/{id}/retry", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(notifHandler.RetryNotification)))))

	pushHandler := notiftransport.PushHandler{Push: deps.StaffPush}
	mux.Handle("GET /api/v1/organization/push", authenticate(requireShopActive(http.HandlerFunc(pushHandler.Config))))
	mux.Handle("POST /api/v1/organization/push-subscriptions", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(pushHandler.Subscribe))))))
	mux.Handle("POST /api/v1/organization/push-subscriptions/remove", authenticate(requireCSRF(requireShopActive(http.HandlerFunc(pushHandler.Unsubscribe)))))

	// Authenticated Shop Service Categories endpoints
	reportsHandler := reportstransport.Handler{Service: deps.ReportsService}
	mux.Handle("GET /api/v1/organization/reports/sales", authenticate(requireShopActive(requireFinancialView(http.HandlerFunc(reportsHandler.Sales)))))
	mux.Handle("GET /api/v1/organization/reports/needs-attention", authenticate(requireShopActive(requirePaymentsRead(http.HandlerFunc(reportsHandler.NeedsAttention)))))
	mux.Handle("GET /api/v1/organization/service-categories", authenticate(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ListServiceCategories)))))
	mux.Handle("POST /api/v1/organization/service-categories", authenticate(requireCSRF(requireShopActive(requireCategoriesManage(http.HandlerFunc(woHandler.CreateServiceCategory))))))
	mux.Handle("PATCH /api/v1/organization/service-categories/{id}", authenticate(requireCSRF(requireShopActive(requireCategoriesManage(http.HandlerFunc(woHandler.UpdateServiceCategory))))))

	// Authenticated Shop Customers endpoints
	mux.Handle("GET /api/v1/customers", authenticate(requireShopActive(requireCustomersRead(http.HandlerFunc(custHandler.ListCustomers)))))
	mux.Handle("POST /api/v1/customers", authenticate(requireCSRF(requireShopActive(requireCustomersCreate(http.HandlerFunc(custHandler.CreateCustomer))))))
	mux.Handle("GET /api/v1/customers/{id}", authenticate(requireShopActive(requireCustomersRead(http.HandlerFunc(custHandler.GetCustomer)))))
	mux.Handle("PATCH /api/v1/customers/{id}", authenticate(requireCSRF(requireShopActive(requireCustomersUpdate(http.HandlerFunc(custHandler.UpdateCustomer))))))

	// Authenticated Shop Work Orders, Inspections, Quotations, Payments, Handover, Attachments & Tracking Link endpoints
	mux.Handle("GET /api/v1/work-orders", authenticate(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ListWorkOrders)))))
	mux.Handle("POST /api/v1/work-orders", authenticate(requireCSRF(requireShopActive(requireWorkOrdersCreate(http.HandlerFunc(woHandler.CreateWorkOrder))))))
	mux.Handle("GET /api/v1/work-orders/cancel-requests", authenticate(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ListCancelRequests)))))
	mux.Handle("GET /api/v1/work-orders/late-answers", authenticate(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ListLateAnswers)))))
	mux.Handle("POST /api/v1/work-orders/{id}/late-answer/resolve", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ResolveLateAnswer))))))
	mux.Handle("GET /api/v1/work-orders/{id}", authenticate(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.GetWorkOrder)))))
	mux.Handle("GET /api/v1/work-orders/{id}/cancel-request", authenticate(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.GetCancelRequest)))))
	mux.Handle("POST /api/v1/work-orders/{id}/cancel-request/resolve", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ResolveCancelRequest))))))
	mux.Handle("POST /api/v1/work-orders/{id}/transitions", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.TransitionWorkOrder))))))
	mux.Handle("PUT /api/v1/work-orders/{id}/promised-date", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.SetPromisedDate))))))
	mux.Handle("POST /api/v1/work-orders/{id}/inspections", authenticate(requireCSRF(requireShopActive(requireWorkOrdersInspect(http.HandlerFunc(woHandler.CreateInspection))))))
	mux.Handle("POST /api/v1/work-orders/{id}/quotations", authenticate(requireCSRF(requireShopActive(requireQuotationsCreate(http.HandlerFunc(woHandler.CreateQuotation))))))
	mux.Handle("POST /api/v1/quotations/{id}/responses", authenticate(requireCSRF(requireShopActive(requireQuotationsManualDecision(http.HandlerFunc(woHandler.RecordQuotationResponse))))))
	mux.Handle("POST /api/v1/work-orders/{id}/payments", authenticate(requireCSRF(requireShopActive(requirePaymentsRecord(http.HandlerFunc(payHandler.RecordPayment))))))
	mux.Handle("POST /api/v1/work-orders/{id}/handover", authenticate(requireCSRF(requireShopActive(requireHandoversConfirm(http.HandlerFunc(woHandler.RecordHandover))))))
	mux.Handle("POST /api/v1/work-orders/{id}/attachments/presign", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.PresignAttachment))))))
	mux.Handle("POST /api/v1/work-orders/{id}/attachments/confirm", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ConfirmAttachment))))))
	mux.Handle("GET /api/v1/work-orders/{id}/attachments", authenticate(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.ListAttachments)))))
	mux.Handle("DELETE /api/v1/work-orders/{id}/attachments/{asset_id}", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(woHandler.DeleteAttachment))))))
	mux.Handle("POST /api/v1/work-orders/{id}/tracking-link", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(trackHandler.CreateOrRotateTrackingLink))))))
	mux.Handle("DELETE /api/v1/work-orders/{id}/tracking-link", authenticate(requireCSRF(requireShopActive(requireWorkOrdersRead(http.HandlerFunc(trackHandler.RevokeTrackingLink))))))

	// Public unauthenticated Customer Tracking Portal endpoints (strictly rate-limited, POST-only approval)
	mux.Handle("GET /api/v1/public/track/{token}", publicTrackLimiter.Middleware(http.HandlerFunc(trackHandler.GetPublicTracking)))
	mux.Handle("POST /api/v1/public/track/{token}/quotations/{quotationId}/decision", publicTrackLimiter.Middleware(http.HandlerFunc(trackHandler.SubmitPublicQuotationDecision)))

	// Meta WhatsApp webhook (authenticated by verify token / X-Hub-Signature-256, not by session)
	mux.Handle("GET /api/v1/webhooks/whatsapp", http.HandlerFunc(deps.WhatsAppWebhook.Verify))
	mux.Handle("POST /api/v1/webhooks/whatsapp", http.HandlerFunc(deps.WhatsAppWebhook.Receive))

	// Authenticated Tevvit Super Admin Platform Control Plane endpoints (separate platform_admin audience)
	// HQ administration: admin roster (never below one active admin) and the global audit log.
	requirePlatformAdminsManage := authtransport.RequirePermission(authdomain.PermPlatformAdminsManage)
	requirePlatformAuditRead := authtransport.RequirePermission(authdomain.PermPlatformAuditLogsRead)
	adminHandler := platformAdminHandler{auth: authSvc, audit: deps.PlatformAuditLogs}
	adminRead := func(perm func(http.Handler) http.Handler, h http.HandlerFunc) http.Handler {
		return authenticate(requirePlatformProtected(perm(h)))
	}
	adminWrite := func(h http.HandlerFunc) http.Handler {
		return authenticate(requireCSRF(requirePlatformProtected(requirePlatformAdminsManage(h))))
	}
	mux.Handle("GET /api/v1/platform/admins", adminRead(requirePlatformAdminsManage, adminHandler.List))
	mux.Handle("POST /api/v1/platform/admins", adminWrite(adminHandler.Invite))
	mux.Handle("POST /api/v1/platform/admins/{user_id}/deactivate", adminWrite(adminHandler.setActive(false)))
	mux.Handle("POST /api/v1/platform/admins/{user_id}/reactivate", adminWrite(adminHandler.setActive(true)))
	mux.Handle("POST /api/v1/platform/admins/{user_id}/reset-mfa", adminWrite(adminHandler.ResetMFA))
	mux.Handle("GET /api/v1/platform/audit-logs", adminRead(requirePlatformAuditRead, adminHandler.AuditLogs))
	mux.Handle("GET /api/v1/platform/audit-logs/actions", adminRead(requirePlatformAuditRead, adminHandler.AuditActions))

	// HQ operations: overview, all invoices, system health and announcements to shops.
	opsHandler := platformOpsHandler{store: deps.PlatformOps, audit: deps.PlatformAuditWriter, system: deps.System}
	opsRead := func(perm func(http.Handler) http.Handler, h http.HandlerFunc) http.Handler {
		return authenticate(requirePlatformProtected(perm(h)))
	}
	opsWrite := func(h http.HandlerFunc) http.Handler {
		return authenticate(requireCSRF(requirePlatformProtected(requirePlatformOrgManage(h))))
	}
	mux.Handle("GET /api/v1/platform/overview", opsRead(requirePlatformOrgManage, opsHandler.Overview))
	mux.Handle("GET /api/v1/platform/invoices", opsRead(requirePlatformSubManage, opsHandler.Invoices))
	mux.Handle("GET /api/v1/platform/system-health", opsRead(requirePlatformOrgManage, opsHandler.Health))
	mux.Handle("GET /api/v1/platform/announcements", opsRead(requirePlatformOrgManage, opsHandler.ListAnnouncements))
	mux.Handle("POST /api/v1/platform/announcements", opsWrite(opsHandler.CreateAnnouncement))
	mux.Handle("POST /api/v1/platform/announcements/{id}/end", opsWrite(opsHandler.EndAnnouncement))
	mux.Handle("GET /api/v1/announcements", authenticate(http.HandlerFunc(opsHandler.ShopAnnouncements)))

	mux.Handle("GET /api/v1/platform/organizations", authenticate(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.ListPlatformOrganizations)))))
	mux.Handle("POST /api/v1/platform/organizations", authenticate(requireCSRF(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.OnboardPlatformOrganization))))))
	mux.Handle("GET /api/v1/platform/organizations/{id}", authenticate(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.GetPlatformOrganizationDetail)))))
	mux.Handle("PATCH /api/v1/platform/organizations/{id}", authenticate(requireCSRF(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.UpdatePlatformOrganization))))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/suspend", authenticate(requireCSRF(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.SuspendPlatformOrganization))))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/reactivate", authenticate(requireCSRF(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.ReactivatePlatformOrganization))))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/retry-provisioning", authenticate(requireCSRF(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.RetryPlatformOrganizationProvisioning))))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/reset-owner-password", authenticate(requireCSRF(requirePlatformProtected(requirePlatformOrgManage(http.HandlerFunc(orgHandler.ResetPlatformOrganizationOwnerPassword))))))
	mux.Handle("GET /api/v1/platform/organizations/{id}/subscriptions", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(subHandler.ListPlatformOrganizationSubscriptions)))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/subscriptions", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(subHandler.CreatePlatformOrganizationSubscription))))))
	mux.Handle("GET /api/v1/platform/organizations/{id}/invoices", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.ListPlatformInvoices)))))
	mux.Handle("GET /api/v1/platform/organizations/{id}/billing-records", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.ListLegacyBillingRecords)))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/billing-records", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.CreateLegacyBillingRecord))))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/invoices", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.CreatePlatformInvoice))))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/invoices/{invoice_id}/payments", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.RecordPlatformPayment))))))
	mux.Handle("POST /api/v1/platform/organizations/{id}/invoices/{invoice_id}/credit-notes", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.CreateCreditNote))))))
	mux.Handle("GET /api/v1/platform/invoices/{invoice_id}/pdf", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.PlatformInvoicePDF)))))
	mux.Handle("GET /api/v1/platform/payment-submissions", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.ListPaymentSubmissions)))))
	mux.Handle("POST /api/v1/platform/payment-submissions/{submission_id}/verify", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.VerifyPaymentSubmission))))))
	mux.Handle("POST /api/v1/platform/payment-submissions/{submission_id}/reject", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.RejectPaymentSubmission))))))
	mux.Handle("GET /api/v1/platform/billing/issuer-profile", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.GetIssuerProfile)))))
	mux.Handle("PUT /api/v1/platform/billing/issuer-profile", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.UpdateIssuerProfile))))))
	mux.Handle("GET /api/v1/platform/billing/payment-instructions", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.ListPlatformPaymentInstructions)))))
	mux.Handle("POST /api/v1/platform/billing/payment-instructions", authenticate(requireCSRF(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.SavePlatformPaymentInstructions))))))
	mux.Handle("GET /api/v1/platform/billing/summary", authenticate(requirePlatformProtected(requirePlatformSubManage(http.HandlerFunc(billingHandler.Summary)))))

	// Authenticated Product Tour endpoints wired to JWT/session identity
	tourRepo := deps.ProductTourRepo
	if tourRepo == nil {
		tourRepo = producttourapp.NewInMemoryRepository()
	}
	tourHandler := producttourtransport.Handler{
		Service: producttourapp.NewService(tourRepo),
		ResolveIdentity: func(r *http.Request) (string, string, bool) {
			id, ok := authtransport.IdentityFromContext(r.Context())
			if !ok {
				return "", "", false
			}
			return id.ActiveOrganizationID, id.UserID, true
		},
	}
	mux.Handle("GET /api/v1/product-tours/progress", authenticate(requirePasswordChanged(http.HandlerFunc(tourHandler.GetProgress))))
	mux.Handle("PUT /api/v1/product-tours/{tourId}/progress", authenticate(requirePasswordChanged(requireCSRF(http.HandlerFunc(tourHandler.PutProgress)))))

	return withRequestID(withSecurityHeaders(withCORS(deps.CORSAllowedOrigins, withRecovery(deps.Logger, mux))))
}

// withCORS enforces an explicit, credential-safe CORS origin allowlist.
// Wildcard "*" is never accepted or echoed with Access-Control-Allow-Credentials: true.
func withCORS(allowedOrigins []string, next http.Handler) http.Handler {
	allowlist := make(map[string]struct{}, len(allowedOrigins))
	for _, raw := range allowedOrigins {
		origin := strings.TrimRight(strings.TrimSpace(raw), "/")
		if origin == "" || origin == "*" {
			continue
		}
		allowlist[origin] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")

		origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
		if origin != "" {
			if _, allowed := allowlist[origin]; allowed {
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CSRF-Token, Idempotency-Key, X-Request-ID, If-Match, X-Organization-Id, X-Tevvit-App, X-Tevvit-User-Activity")
				h.Set("Access-Control-Expose-Headers", "X-Request-ID")

				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
		}

		next.ServeHTTP(w, r)
	})
}

type meOrganizationBootstrap struct {
	OrganizationID     string  `json:"organization_id"`
	Slug               string  `json:"slug"`
	BusinessName       string  `json:"business_name"`
	PrimaryColor       string  `json:"primary_color"`
	SecondaryColor     string  `json:"secondary_color"`
	AccentColor        *string `json:"accent_color,omitempty"`
	LogoURL            *string `json:"logo_url,omitempty"`
	Currency           string  `json:"currency"`
	Timezone           string  `json:"timezone"`
	Locale             string  `json:"locale"`
	ConfigVersion      int     `json:"config_version"`
	SubscriptionStatus string  `json:"subscription_status,omitempty"`
	ReadOnlyMode       *bool   `json:"read_only_mode,omitempty"`
}

type meBootstrapResponse struct {
	authapp.MeProfile
	Organization *meOrganizationBootstrap `json:"organization,omitempty"`
}

// handleMe serves GET /api/v1/me, preserving all existing MeProfile fields and attaching an
// optional organization branding/entitlements summary when the user has an active organization.
func handleMe(authSvc *authapp.Service, orgSvc *orgapp.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := authtransport.IdentityFromContext(r.Context())
		if !ok {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"code":       "UNAUTHORIZED",
					"message":    "Authentication required.",
					"request_id": r.Header.Get("X-Request-ID"),
				},
			})
			return
		}

		profile, err := authSvc.Me(r.Context(), id)
		if err != nil {
			status := http.StatusInternalServerError
			code := "INTERNAL_ERROR"
			msg := "Unable to resolve authenticated identity."
			switch {
			case errors.Is(err, authdomain.ErrInvalidToken):
				status = http.StatusUnauthorized
				code = "INVALID_TOKEN"
				msg = "Authentication token is invalid."
			case errors.Is(err, authdomain.ErrAccountInactive):
				status = http.StatusForbidden
				code = "ACCOUNT_INACTIVE"
				msg = "Account is inactive."
			case errors.Is(err, authdomain.ErrOrganizationSuspended):
				status = http.StatusForbidden
				code = "ORGANIZATION_SUSPENDED"
				msg = "Organization is suspended."
			case errors.Is(err, authdomain.ErrOrganizationArchived):
				status = http.StatusForbidden
				code = "ORGANIZATION_ARCHIVED"
				msg = "Organization is archived."
			case errors.Is(err, authdomain.ErrForbidden):
				status = http.StatusForbidden
				code = "FORBIDDEN"
				msg = "Access denied."
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"code":       code,
					"message":    msg,
					"request_id": r.Header.Get("X-Request-ID"),
				},
			})
			return
		}

		resp := meBootstrapResponse{MeProfile: profile}
		if orgSvc != nil && strings.TrimSpace(id.ActiveOrganizationID) != "" {
			if boot, err := orgSvc.GetOrganizationBootstrap(r.Context(), id.ActiveOrganizationID); err == nil {
				summary := &meOrganizationBootstrap{
					OrganizationID: boot.Organization.ID,
					Slug:           boot.Organization.Slug,
					BusinessName:   boot.Organization.BusinessName,
					PrimaryColor:   boot.Organization.Branding.PrimaryColor,
					SecondaryColor: boot.Organization.Branding.SecondaryColor,
					Currency:       boot.Organization.CurrencyCode,
					Timezone:       boot.Organization.Timezone,
					Locale:         boot.Organization.Locale,
					ConfigVersion:  boot.Organization.Branding.BrandingVersion,
				}
				if boot.Organization.Branding.AccentColor != "" {
					v := boot.Organization.Branding.AccentColor
					summary.AccentColor = &v
				}
				if boot.Organization.Branding.LogoURL != "" {
					v := boot.Organization.Branding.LogoURL
					summary.LogoURL = &v
				}
				if boot.Entitlements != nil {
					summary.SubscriptionStatus = string(boot.Entitlements.Status)
					ro := boot.Entitlements.ReadOnlyMode
					summary.ReadOnlyMode = &ro
				}
				resp.Organization = summary
			}
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
	}
}

func handleAppConfig(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	if platform != "android" && platform != "ios" && platform != "web" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":       "INVALID_PLATFORM",
				"message":    "Query parameter 'platform' must be one of: android, ios, web.",
				"request_id": r.Header.Get("X-Request-ID"),
			},
		})
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"platform":                  platform,
		"latest_version":            "1.0.0+1",
		"minimum_supported_version": "1.0.0+1",
		"recommended_update":        false,
		"force_update":              false,
		"maintenance_mode":          false,
		"update_message":            "",
		"store_url":                 "https://tevvit.com",
		"checked_at":                time.Now().UTC().Format(time.RFC3339),
	})
}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if reqID == "" {
			var b [8]byte
			_, _ = rand.Read(b[:])
			reqID = fmt.Sprintf("req_%x", b[:])
			r.Header.Set("X-Request-ID", reqID)
		}
		w.Header().Set("X-Request-ID", reqID)
		next.ServeHTTP(w, r)
	})
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func withRecovery(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if logger != nil {
					logger.Error("panic recovered in http handler", "panic", rec, "path", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"code":       "INTERNAL_ERROR",
						"message":    "An unexpected server error occurred.",
						"request_id": r.Header.Get("X-Request-ID"),
					},
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type customerEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a customerEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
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
		return custdomain.ErrSubscriptionReadOnly
	}
	return nil
}

type workOrderEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a workOrderEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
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
		return wodomain.ErrSubscriptionReadOnly
	}
	return nil
}

type orgConfigAdapter struct {
	org *orgapp.Service
}

func (a orgConfigAdapter) GetReferenceConfig(ctx context.Context, organizationID string) (woapp.ReferenceConfig, error) {
	if a.org == nil {
		return woapp.ReferenceConfig{}, nil
	}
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

type customerSummaryAdapter struct {
	customers *custapp.Service
}

func (a customerSummaryAdapter) GetCustomerSummary(ctx context.Context, organizationID, customerID string) (*woapp.CustomerSummary, error) {
	if a.customers == nil {
		return nil, nil
	}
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
