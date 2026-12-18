package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
)

const (
	defaultPOCOrgID      = "org_poc_001"
	defaultPOCQuoteID    = "QT-POC-001"
	defaultPOCWorkOrder  = "WO-POC-001"
	defaultPOCVersion    = 1
	maxWebhookBodyBytes  = 1 << 20 // 1 MiB
	defaultWebhookListen = ":8090"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(os.Args[1:], logger, os.Stdout); err != nil {
		logger.Error("whatsapp-poc command failed", "error", err)
		os.Exit(1)
	}
}

func run(args []string, logger *slog.Logger, out io.Writer) error {
	if len(args) == 0 {
		printUsage(out)
		return errors.New("subcommand is required: send-test, send-quote, or serve-webhook")
	}

	switch args[0] {
	case "send-test":
		return runSendTest(args[1:], logger, out)
	case "send-quote":
		return runSendQuote(args[1:], logger, out)
	case "serve-webhook":
		return runServeWebhook(args[1:], logger)
	case "-h", "--help", "help":
		printUsage(out)
		return nil
	default:
		printUsage(out)
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func printUsage(out io.Writer) {
	fmt.Fprintln(out, `Tevvit WhatsApp Cloud API Isolated PoC CLI

Usage:
  whatsapp-poc send-test     [--mock] [--to +9715XXXXXXX] [--template hello_world] [--lang en_US]
  whatsapp-poc send-quote    [--mock] [--to +9715XXXXXXX] [--org-id org_poc_001] [--quote-id QT-POC-001] [--version 1] [--work-order WO-POC-001] [--amount "AED 350.00"] [--template ""]
  whatsapp-poc serve-webhook [--addr :8090] [--org-id org_poc_001] [--quote-id QT-POC-001] [--version 1] [--customer-phone ""]

Environment Variables:
  WHATSAPP_ACCESS_TOKEN         Meta System User / Temporary Cloud API token (never commit)
  WHATSAPP_PHONE_NUMBER_ID      Meta WhatsApp Cloud API Phone Number ID
  WHATSAPP_API_VERSION          Meta Graph API version (default: v27.0)
  WHATSAPP_TEST_RECIPIENT       Allowlisted test recipient E.164 phone number
  WHATSAPP_APP_SECRET           Meta App Secret for X-Hub-Signature-256 HMAC validation
  WHATSAPP_WEBHOOK_VERIFY_TOKEN Secret token for GET /webhook verification handshake`)
}

func runSendTest(args []string, logger *slog.Logger, out io.Writer) error {
	fs := flag.NewFlagSet("send-test", flag.ContinueOnError)
	fs.SetOutput(out)
	mockMode := fs.Bool("mock", false, "Run in local mock mode without calling Meta Graph API")
	to := fs.String("to", strings.TrimSpace(os.Getenv("WHATSAPP_TEST_RECIPIENT")), "Recipient E.164 phone number")
	message := fs.String("message", "Tevvit WhatsApp Cloud API PoC test message. No action required.", "Test text message body")
	templateName := fs.String("template", "hello_world", "Approved Meta template name; set empty to send text inside an open service window")
	lang := fs.String("lang", "en_US", "Meta template language code")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*to) == "" {
		return errors.New("recipient phone number is required (--to or WHATSAPP_TEST_RECIPIENT)")
	}

	if *mockMode {
		digits, err := whatsapp.NormalizeE164Digits(*to)
		if err != nil {
			return err
		}
		mock := integrations.MockWhatsAppSender{Logger: logger}
		msgID, err := mock.SendTemplate(context.Background(), integrations.WhatsAppTemplateRequest{
			OrganizationID: defaultPOCOrgID,
			RecipientE164:  "+" + digits,
			TemplateName:   "poc_test_message",
			IdempotencyKey: fmt.Sprintf("poc-test-%d", time.Now().UTC().Unix()),
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "MOCK send-test succeeded: provider_message_id=%s recipient=%s\n", msgID, digits)
		return nil
	}

	cfg := whatsapp.LoadConfigFromEnv()
	client, err := whatsapp.NewCloudAPIClient(cfg, nil)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var res whatsapp.SendResult
	if strings.TrimSpace(*templateName) != "" {
		res, err = client.SendTemplateMessage(ctx, *to, *templateName, *lang)
	} else {
		res, err = client.SendTextTestMessage(ctx, *to, *message)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Meta Cloud API send-test succeeded: wamid=%s wa_id=%s http_status=%d\n",
		res.MessageID, res.RecipientWAID, res.StatusCode)
	return nil
}

func runSendQuote(args []string, logger *slog.Logger, out io.Writer) error {
	fs := flag.NewFlagSet("send-quote", flag.ContinueOnError)
	fs.SetOutput(out)
	mockMode := fs.Bool("mock", false, "Run in local mock mode without calling Meta Graph API")
	to := fs.String("to", strings.TrimSpace(os.Getenv("WHATSAPP_TEST_RECIPIENT")), "Recipient E.164 phone number")
	orgID := fs.String("org-id", defaultPOCOrgID, "Sample organization ID")
	quoteID := fs.String("quote-id", defaultPOCQuoteID, "Sample quotation ID")
	version := fs.Int("version", defaultPOCVersion, "Quotation version")
	workOrder := fs.String("work-order", defaultPOCWorkOrder, "Sample work order reference")
	amount := fs.String("amount", "AED 350.00", "Formatted quotation total")
	customerName := fs.String("customer", "Valued Customer", "Customer display name")
	templateName := fs.String("template", "", "Optional approved Meta Utility template name (empty = interactive quick-reply)")
	lang := fs.String("lang", "en", "Meta template language code")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*to) == "" {
		return errors.New("recipient phone number is required (--to or WHATSAPP_TEST_RECIPIENT)")
	}

	approvePayload, err := whatsapp.EncodeButtonPayload(whatsapp.ActionQuoteApprove, *orgID, *quoteID, *version)
	if err != nil {
		return err
	}
	declinePayload, err := whatsapp.EncodeButtonPayload(whatsapp.ActionQuoteDecline, *orgID, *quoteID, *version)
	if err != nil {
		return err
	}

	if *mockMode {
		digits, err := whatsapp.NormalizeE164Digits(*to)
		if err != nil {
			return err
		}
		mock := integrations.MockWhatsAppSender{Logger: logger}
		msgID, err := mock.SendTemplate(context.Background(), integrations.WhatsAppTemplateRequest{
			OrganizationID:  *orgID,
			RecipientE164:   "+" + digits,
			TemplateName:    "poc_quotation_quick_reply",
			IdempotencyKey:  fmt.Sprintf("%s-v%d", *quoteID, *version),
			ButtonPayloadID: approvePayload,
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "MOCK send-quote succeeded: provider_message_id=%s approve_payload=%s decline_payload=%s\n",
			msgID, approvePayload, declinePayload)
		return nil
	}

	cfg := whatsapp.LoadConfigFromEnv()
	client, err := whatsapp.NewCloudAPIClient(cfg, nil)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	res, err := client.SendQuotationQuickReply(ctx, whatsapp.QuotationQuickReplyRequest{
		OrganizationID:   *orgID,
		QuotationID:      *quoteID,
		QuotationVersion: *version,
		WorkOrderRef:     *workOrder,
		RecipientE164:    *to,
		CustomerName:     *customerName,
		AmountFormatted:  *amount,
		Summary:          "Display replacement and diagnostics.",
		TemplateName:     *templateName,
		LanguageCode:     *lang,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Meta Cloud API send-quote succeeded: wamid=%s wa_id=%s approve_payload=%s decline_payload=%s\n",
		res.MessageID, res.RecipientWAID, approvePayload, declinePayload)
	return nil
}

func runServeWebhook(args []string, logger *slog.Logger) error {
	fs := flag.NewFlagSet("serve-webhook", flag.ContinueOnError)
	addr := fs.String("addr", defaultWebhookListen, "HTTP listen address")
	orgID := fs.String("org-id", defaultPOCOrgID, "Pre-registered sample organization ID")
	quoteID := fs.String("quote-id", defaultPOCQuoteID, "Pre-registered sample quotation ID")
	version := fs.Int("version", defaultPOCVersion, "Pre-registered sample quotation active version")
	customerPhone := fs.String("customer-phone", strings.TrimSpace(os.Getenv("WHATSAPP_TEST_RECIPIENT")), "Optional expected customer E.164 phone number")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := whatsapp.LoadConfigFromEnv()
	if err := cfg.ValidateWebhook(); err != nil {
		return err
	}

	processor := whatsapp.NewIdempotentWebhookProcessor(time.Now)
	processor.RegisterQuotation(whatsapp.QuotationState{
		OrganizationID:      *orgID,
		QuotationID:         *quoteID,
		WorkOrderRef:        defaultPOCWorkOrder,
		ActiveVersion:       *version,
		CustomerPhoneDigits: *customerPhone,
		Status:              whatsapp.QuotationStatusSent,
		ExpiresAt:           time.Now().UTC().Add(24 * time.Hour),
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newWebhookMux(cfg, processor, logger),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting whatsapp-poc webhook server",
			"addr", *addr,
			"sample_org_id", *orgID,
			"sample_quote_id", *quoteID,
			"sample_version", *version,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		return err
	case sig := <-sigCh:
		logger.Info("shutting down whatsapp-poc webhook server", "signal", sig.String())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}

func newWebhookMux(cfg whatsapp.Config, processor *whatsapp.IdempotentWebhookProcessor, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/webhook", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			challenge, err := whatsapp.VerifyWebhookChallenge(
				q.Get("hub.mode"),
				q.Get("hub.verify_token"),
				q.Get("hub.challenge"),
				cfg.WebhookVerifyToken,
			)
			if err != nil {
				logger.Warn("whatsapp webhook verification failed", "reason", err.Error())
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, challenge)

		case http.MethodPost:
			rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes+1))
			if err != nil {
				http.Error(w, "failed to read body", http.StatusBadRequest)
				return
			}
			if len(rawBody) > maxWebhookBodyBytes {
				http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
				return
			}

			sigHeader := r.Header.Get("X-Hub-Signature-256")
			if err := whatsapp.VerifySignature256(rawBody, sigHeader, cfg.AppSecret); err != nil {
				logger.Warn("whatsapp webhook signature verification failed", "reason", err.Error())
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}

			events, err := whatsapp.ParseWebhookPayload(rawBody)
			if err != nil {
				logger.Warn("whatsapp webhook payload parse failed", "reason", err.Error())
				http.Error(w, "invalid payload", http.StatusBadRequest)
				return
			}

			report := processor.Process(events)
			logger.Info("whatsapp webhook processed",
				"processed_button_replies", report.ProcessedButtonReplies,
				"duplicate_events", report.DuplicateEvents,
				"rejected_replies", len(report.RejectedReplies),
				"updated_deliveries", report.UpdatedDeliveries,
				"discarded_messages", report.DiscardedMessages,
			)

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(report)

		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/poc/state", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		state := struct {
			Quotations []whatsapp.QuotationState `json:"quotations"`
			Deliveries []whatsapp.DeliveryRecord `json:"deliveries"`
		}{
			Quotations: processor.ListQuotations(),
			Deliveries: processor.ListDeliveries(),
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(state)
	})

	return mux
}
