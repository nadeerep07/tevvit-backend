package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/tevvit/tevvit-backend/internal/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("worker configuration validation failed", "error", err)
		os.Exit(1)
	}

	logger.Info("tevvit background worker initialized (River queue integration scheduled in Wave 2/3)",
		"env", cfg.AppEnv,
		"whatsapp_provider", cfg.WhatsAppProvider,
		"email_provider", cfg.EmailProvider,
	)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	logger.Info("tevvit background worker stopped")
}
