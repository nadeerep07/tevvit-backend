package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tevvit/tevvit-backend/internal/config"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/outbox"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

type mockCloudAPIDispatcher struct {
	sender integrations.MockWhatsAppSender
}

func (d mockCloudAPIDispatcher) Dispatch(ctx context.Context, req integrations.NotificationRequest) (integrations.NotificationDispatchResult, error) {
	msgID, err := d.sender.SendTemplate(ctx, integrations.WhatsAppTemplateRequest{
		OrganizationID: req.OrganizationID,
		RecipientE164:  req.Recipient,
		TemplateName:   req.TemplateName,
		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		return integrations.NotificationDispatchResult{}, err
	}
	return integrations.NotificationDispatchResult{
		Channel:           integrations.ChannelWhatsAppCloudAPI,
		Status:            integrations.DeliveryStatusSent,
		ProviderMessageID: msgID,
		PreparedAt:        time.Now().UTC(),
	}, nil
}

type metaCloudAPIDispatcher struct {
	client *whatsapp.CloudAPIClient
}

func (d metaCloudAPIDispatcher) Dispatch(ctx context.Context, req integrations.NotificationRequest) (integrations.NotificationDispatchResult, error) {
	// Customer updates use a Meta-approved template, so they reach customers who have not
	// written to the shop in the last 24 hours.
	if send, ok, err := whatsapp.TemplateSendFor(req); ok {
		if err != nil {
			return integrations.NotificationDispatchResult{}, err
		}
		res, err := d.client.SendCatalogueTemplate(ctx, send)
		if err != nil {
			return integrations.NotificationDispatchResult{}, err
		}
		return integrations.NotificationDispatchResult{
			Channel:           integrations.ChannelWhatsAppCloudAPI,
			Status:            integrations.DeliveryStatusSent,
			ProviderMessageID: res.MessageID,
			PreparedAt:        time.Now().UTC(),
		}, nil
	}
	if req.Event == integrations.EventQuotationReady && req.QuotationID != "" && req.QuotationVersion > 0 {
		res, err := d.client.SendQuotationQuickReply(ctx, whatsapp.QuotationQuickReplyRequest{
			OrganizationID:   req.OrganizationID,
			QuotationID:      req.QuotationID,
			QuotationVersion: req.QuotationVersion,
			WorkOrderRef:     req.WorkOrderRef,
			RecipientE164:    req.Recipient,
			CustomerName:     req.Parameters["customer_name"],
			AmountFormatted:  req.Parameters["amount_formatted"],
			Summary:          req.MessageSummary,
			TemplateName:     req.TemplateName,
			LanguageCode:     req.Parameters["language_code"],
		})
		if err != nil {
			return integrations.NotificationDispatchResult{}, err
		}
		return integrations.NotificationDispatchResult{
			Channel:           integrations.ChannelWhatsAppCloudAPI,
			Status:            integrations.DeliveryStatusSent,
			ProviderMessageID: res.MessageID,
			PreparedAt:        time.Now().UTC(),
		}, nil
	}

	body := req.MessageSummary
	if body == "" {
		body = fmt.Sprintf("Tevvit update for %s (%s)", req.WorkOrderRef, req.Event)
	}
	res, err := d.client.SendTextTestMessage(ctx, req.Recipient, body)
	if err != nil {
		return integrations.NotificationDispatchResult{}, err
	}
	return integrations.NotificationDispatchResult{
		Channel:           integrations.ChannelWhatsAppCloudAPI,
		Status:            integrations.DeliveryStatusSent,
		ProviderMessageID: res.MessageID,
		PreparedAt:        time.Now().UTC(),
	}, nil
}

func buildDispatcherRouter(cfg config.Config, logger *slog.Logger) *integrations.ChannelRouterDispatcher {
	adapters := map[integrations.NotificationChannel]integrations.NotificationDispatcher{
		integrations.ChannelWhatsAppManualShare: integrations.ManualWhatsAppShareBuilder{},
	}

	switch cfg.WhatsAppProvider {
	case "meta":
		waCfg := whatsapp.LoadConfigFromEnv()
		client, err := whatsapp.NewCloudAPIClient(waCfg, nil)
		if err != nil {
			logger.Warn("meta whatsapp provider selected but credentials incomplete; channel disabled until configured",
				"config", waCfg.String(),
				"error", err,
			)
		} else {
			adapters[integrations.ChannelWhatsAppCloudAPI] = metaCloudAPIDispatcher{client: client}
		}
	default:
		adapters[integrations.ChannelWhatsAppCloudAPI] = mockCloudAPIDispatcher{
			sender: integrations.MockWhatsAppSender{Logger: logger},
		}
	}

	return integrations.NewChannelRouterDispatcher(adapters)
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("worker configuration validation failed", "error", err)
		os.Exit(1)
	}

	var (
		store           outbox.OutboxStore
		persistenceMode string
	)

	if strings.TrimSpace(cfg.DatabaseURL) != "" {
		startupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		db, err := tenant.OpenPostgresPool(startupCtx, cfg.DatabaseURL)
		if err != nil {
			cancel()
			logger.Error("failed to open postgresql pool for worker", "error", err)
			os.Exit(1)
		}
		if err := db.PingContext(startupCtx); err != nil {
			cancel()
			_ = db.Close()
			logger.Error("failed to ping postgresql database for worker", "error", err)
			os.Exit(1)
		}
		cancel()
		defer func() {
			_ = db.Close()
		}()

		starter, err := postgres.NewTxStarter(db)
		if err != nil {
			logger.Error("failed to initialize tenant tx starter for worker", "error", err)
			os.Exit(1)
		}
		resolver, err := postgres.NewSchemaResolver(db)
		if err != nil {
			logger.Error("failed to initialize tenant schema resolver for worker", "error", err)
			os.Exit(1)
		}
		store = postgres.NewOutboxRepo(starter, resolver.ResolveSchema)
		persistenceMode = "postgres"
	} else {
		if cfg.AppEnv != "local" {
			logger.Error("DATABASE_URL is required in non-local environments; refusing in-memory outbox fallback", "env", cfg.AppEnv)
			os.Exit(1)
		}
		logger.Warn("DATABASE_URL is not set; starting local worker with ephemeral in-memory outbox store (not suitable for staging or production)", "env", cfg.AppEnv)
		store = outbox.NewInMemoryOutboxStore()
		persistenceMode = "in_memory"
	}

	router := buildDispatcherRouter(cfg, logger)

	worker, err := outbox.NewWorker(store, router, outbox.WorkerConfig{
		Logger: logger,
	})
	if err != nil {
		logger.Error("outbox worker initialization failed", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger.Info("tevvit durable notification worker started",
		"env", cfg.AppEnv,
		"persistence", persistenceMode,
		"whatsapp_provider", cfg.WhatsAppProvider,
		"email_provider", cfg.EmailProvider,
		"storage_provider", cfg.StorageProvider,
	)

	if err := worker.Run(ctx); err != nil {
		logger.Error("tevvit background worker exited with error", "error", err)
		os.Exit(1)
	}

	logger.Info("tevvit durable notification worker stopped cleanly")
}
