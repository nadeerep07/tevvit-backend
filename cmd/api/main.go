package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tevvit/tevvit-backend/internal/config"
	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	custapp "github.com/tevvit/tevvit-backend/internal/modules/customers/application"
	custdomain "github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	producttourapp "github.com/tevvit/tevvit-backend/internal/modules/producttour/application"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/httpserver"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/email"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/media"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

type authMembershipAdapter struct {
	users *authapp.InMemoryUserRepository
}

func (a authMembershipAdapter) ListActiveMemberships(ctx context.Context, userID string) ([]orgapp.UserMembership, error) {
	mems, err := a.users.ListActiveMemberships(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]orgapp.UserMembership, 0, len(mems))
	for _, m := range mems {
		out = append(out, orgapp.UserMembership{
			OrganizationID: m.OrganizationID,
			RoleKey:        string(m.RoleKey),
		})
	}
	return out, nil
}

type customerEntitlementsAdapter struct {
	sub *subapp.Service
}

func (a customerEntitlementsAdapter) CheckWriteAllowed(ctx context.Context, organizationID string) error {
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

func parseCSVEnv(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

type localSessionRevokerAdapter struct {
	auth *authapp.Service
}

func (a localSessionRevokerAdapter) RevokeOrganizationSessions(ctx context.Context, organizationID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.RevokeOrganizationSessions(ctx, organizationID)
}

func (a localSessionRevokerAdapter) RevokeUserOrganizationSessions(ctx context.Context, userID, organizationID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.RevokeUserOrganizationSessions(ctx, userID, organizationID)
}

func (a localSessionRevokerAdapter) RevokeAllUserSessions(ctx context.Context, userID string) error {
	if a.auth == nil {
		return nil
	}
	return a.auth.LogoutAll(ctx, userID)
}

func buildLocalInMemoryRouter(cfg config.Config, logger *slog.Logger) (http.Handler, error) {
	jwtSigner, err := security.NewJWTSigner(cfg.JWTSecret, cfg.AccessTokenTTL)
	if err != nil {
		return nil, err
	}

	hasher := security.NewArgon2Hasher(security.DefaultArgon2Params())
	userRepo := authapp.NewInMemoryUserRepository()
	sessionRepo := authapp.NewInMemorySessionRepository()
	emailSender := email.NewSenderFromConfig(cfg.EmailProvider, email.SMTPConfig{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		From:     cfg.SMTPFrom,
		Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword,
	})
	mediaStorage := httpserver.BuildMediaStorage(cfg.StorageProvider, cloudinaryConfigFromApp(cfg))

	authSvc := authapp.NewService(userRepo, sessionRepo, hasher, jwtSigner, cfg.RefreshTokenTTL).
		WithEmailSender(httpserver.NewAuthEmailAdapter(emailSender)).
		WithResetConfig(cfg.AppPublicWebURL, cfg.AuthResetTokenTTL)

	subSvc := subapp.NewService(subapp.NewInMemorySubscriptionRepository())
	orgSvc := orgapp.NewService(
		orgapp.NewInMemoryOrganizationRepository(),
		orgapp.WithSubscriptionService(subSvc),
		orgapp.WithMembershipDirectory(authMembershipAdapter{users: userRepo}),
		orgapp.WithStaffDirectory(httpserver.NewInMemoryStaffDirectory(userRepo)),
		orgapp.WithSessionRevoker(localSessionRevokerAdapter{auth: authSvc}),
		orgapp.WithPasswordHasher(hasher),
	)
	authSvc.WithOrganizationStatusChecker(orgSvc)
	custSvc := custapp.NewService(
		custapp.NewInMemoryCustomerRepository(),
		custapp.WithEntitlementsChecker(customerEntitlementsAdapter{sub: subSvc}),
	)
	woSvc := woapp.NewService(
		woapp.NewInMemoryServiceCategoryRepository(),
		woapp.NewInMemoryWorkOrderRepository(),
		woapp.WithEntitlementsChecker(workOrderEntitlementsAdapter{sub: subSvc}),
		woapp.WithOrganizationConfigReader(orgConfigAdapter{org: orgSvc}),
		woapp.WithCustomerReader(customerSummaryAdapter{customers: custSvc}),
		woapp.WithMediaStorage(httpserver.NewMediaStorageAdapter(mediaStorage)),
	)

	return httpserver.NewRouterWithDeps(httpserver.Dependencies{
		Logger:             logger,
		Checker:            nil,
		AuthService:        authSvc,
		TokenVerifier:      jwtSigner,
		CookieSecure:       cfg.CookieSecure,
		RefreshTTL:         cfg.RefreshTokenTTL,
		ProductTourRepo:    producttourapp.NewInMemoryRepository(),
		OrgService:         orgSvc,
		SubService:         subSvc,
		CustomerService:    custSvc,
		WorkOrderService:   woSvc,
		MediaStorage:       mediaStorage,
		CORSAllowedOrigins: cfg.CORSAllowedOrigins,
		TrustedProxies:     cfg.TrustedProxies,
	}), nil
}

func cloudinaryConfigFromApp(cfg config.Config) media.CloudinaryConfig {
	c := media.LoadCloudinaryConfigFromEnv()
	if cfg.CloudinaryCloudName != "" {
		c.CloudName = cfg.CloudinaryCloudName
	}
	if cfg.CloudinaryAPIKey != "" {
		c.APIKey = cfg.CloudinaryAPIKey
	}
	if cfg.CloudinaryAPISecret != "" {
		c.APISecret = cfg.CloudinaryAPISecret
	}
	if cfg.CloudinaryUploadBaseURL != "" {
		c.UploadBaseURL = cfg.CloudinaryUploadBaseURL
	}
	if cfg.CloudinaryDeliveryBaseURL != "" {
		c.DeliveryBaseURL = cfg.CloudinaryDeliveryBaseURL
	}
	if cfg.CloudinarySignatureAlgorithm != "" {
		c.SignatureAlgorithm = cfg.CloudinarySignatureAlgorithm
	}
	if cfg.CloudinaryUploadPreset != "" {
		c.UploadPreset = cfg.CloudinaryUploadPreset
	}
	return c
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuration validation failed", "error", err)
		os.Exit(1)
	}

	var (
		router          http.Handler
		persistenceMode string
	)

	if strings.TrimSpace(cfg.DatabaseURL) != "" {
		startupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		db, err := tenant.OpenPostgresPool(startupCtx, cfg.DatabaseURL)
		if err != nil {
			cancel()
			logger.Error("failed to open postgresql pool", "error", err)
			os.Exit(1)
		}
		if err := db.PingContext(startupCtx); err != nil {
			cancel()
			_ = db.Close()
			logger.Error("failed to ping postgresql database", "error", err)
			os.Exit(1)
		}
		cancel()
		defer func() {
			_ = db.Close()
		}()

		waCfg := whatsapp.LoadConfigFromEnv()
		if err := waCfg.ValidateWebhook(); err != nil {
			logger.Warn("whatsapp webhook disabled until configured", "error", err)
		}

		rt, err := postgres.BuildAPIRuntime(db, postgres.RuntimeConfig{
			JWTSecret:             cfg.JWTSecret,
			AccessTokenTTL:        cfg.AccessTokenTTL,
			RefreshTokenTTL:       cfg.RefreshTokenTTL,
			SessionPolicies:       cfg.SessionPolicies,
			AuthResetTokenTTL:     cfg.AuthResetTokenTTL,
			AppPublicWebURL:       cfg.AppPublicWebURL,
			EmailProvider:         cfg.EmailProvider,
			SMTPHost:              cfg.SMTPHost,
			SMTPPort:              cfg.SMTPPort,
			SMTPFrom:              cfg.SMTPFrom,
			SMTPUsername:          cfg.SMTPUsername,
			SMTPPassword:          cfg.SMTPPassword,
			StorageProvider:       cfg.StorageProvider,
			CloudinaryConfig:      cloudinaryConfigFromApp(cfg),
			CookieSecure:          cfg.CookieSecure,
			CORSAllowedOrigins:    cfg.CORSAllowedOrigins,
			TrustedProxies:        cfg.TrustedProxies,
			PlatformAdminEmails:   parseCSVEnv("PLATFORM_ADMIN_EMAILS"),
			AllowEnvAdminFallback: cfg.AppEnv == "local",
			TrackingBaseURL:       strings.TrimSpace(os.Getenv("TRACKING_BASE_URL")),
			ApprovalNonceSecret:   strings.TrimSpace(os.Getenv("APPROVAL_NONCE_SECRET")),
			WhatsAppConfig:        waCfg,
			WebPushPrivateKey:     strings.TrimSpace(os.Getenv("WEB_PUSH_PRIVATE_KEY")),
			MFAEncryptionKey:      cfg.MFAEncryptionKey,
			RequirePlatformMFA:    cfg.RequirePlatformMFA(),
			WhatsAppAutoSend: cfg.WhatsAppProvider == "meta" && strings.TrimSpace(waCfg.AccessToken) != "" &&
				strings.TrimSpace(waCfg.PhoneNumberID) != "",
			System: httpserver.SystemInfo{
				Version:          strings.TrimSpace(os.Getenv("TEVVIT_RELEASE")),
				Environment:      cfg.AppEnv,
				WhatsAppProvider: cfg.WhatsAppProvider,
				WhatsAppAutoSend: cfg.WhatsAppProvider == "meta" && strings.TrimSpace(waCfg.AccessToken) != "" &&
					strings.TrimSpace(waCfg.PhoneNumberID) != "",
				EmailProvider:   cfg.EmailProvider,
				StorageProvider: cfg.StorageProvider,
				StartedAt:       time.Now().UTC(),
			},
		}, logger)
		if err != nil {
			logger.Error("failed to build postgresql api runtime", "error", err)
			os.Exit(1)
		}
		router = rt.Router
		persistenceMode = "postgres"
	} else {
		if cfg.AppEnv != "local" {
			logger.Error("DATABASE_URL is required in non-local environments; refusing in-memory fallback", "env", cfg.AppEnv)
			os.Exit(1)
		}
		logger.Warn("DATABASE_URL is not set; starting local api server with ephemeral in-memory repositories (not suitable for staging or production)", "env", cfg.AppEnv)
		router, err = buildLocalInMemoryRouter(cfg, logger)
		if err != nil {
			logger.Error("failed to initialize local in-memory router", "error", err)
			os.Exit(1)
		}
		persistenceMode = "in_memory"
	}

	srv := &http.Server{
		Addr:         cfg.ListenAddr(),
		Handler:      router,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
	}

	go func() {
		logger.Info("starting tevvit api server",
			"addr", cfg.ListenAddr(),
			"env", cfg.AppEnv,
			"persistence", persistenceMode,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	logger.Info("shutting down tevvit api server")
	_ = srv.Shutdown(ctx)
}
