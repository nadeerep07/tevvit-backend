package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/tevvit/tevvit-backend/internal/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if _, err := config.Load(); err != nil {
		logger.Error("migrator configuration validation failed", "error", err)
		os.Exit(1)
	}

	cmd := "status"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	fmt.Printf("Tevvit Migrator CLI scaffold (command=%q). Full Goose + pgx fleet tenant migrator scheduled in Task T-201.\n", cmd)
}
