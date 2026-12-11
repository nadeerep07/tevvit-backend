package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/platform/postgres"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

const (
	defaultAdminName = "Tevvit Local Admin"
	minPasswordLen   = 12
)

var (
	errNonLocalEnv     = errors.New("bootstrap-admin is strictly dev-only and refuses to run unless APP_ENV=local")
	errMissingDatabase = errors.New("DATABASE_URL is required")
	errInvalidEmail    = errors.New("valid admin email is required (--email or TEVVIT_BOOTSTRAP_ADMIN_EMAIL)")
	errWeakPassword    = errors.New("admin password must be at least 12 characters (--password or TEVVIT_BOOTSTRAP_ADMIN_PASSWORD)")
)

type bootstrapConfig struct {
	AppEnv      string
	DatabaseURL string
	Email       string
	Password    string
	FullName    string
}

func validateBootstrapConfig(cfg *bootstrapConfig) error {
	if strings.TrimSpace(cfg.AppEnv) != "local" {
		return fmt.Errorf("%w (got APP_ENV=%q)", errNonLocalEnv, cfg.AppEnv)
	}
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return errMissingDatabase
	}
	email := strings.ToLower(strings.TrimSpace(cfg.Email))
	at := strings.IndexByte(email, '@')
	if email == "" || at <= 0 || at >= len(email)-1 || strings.ContainsAny(email, " \t\r\n") {
		return errInvalidEmail
	}
	cfg.Email = email

	if len(cfg.Password) < minPasswordLen {
		return errWeakPassword
	}
	cfg.FullName = strings.TrimSpace(cfg.FullName)
	if cfg.FullName == "" {
		cfg.FullName = defaultAdminName
	}
	return nil
}

func hashAdminPassword(password string) (string, error) {
	if len(password) < minPasswordLen {
		return "", errWeakPassword
	}
	hasher := security.NewArgon2Hasher(security.DefaultArgon2Params())
	return hasher.Hash(password)
}

func run(ctx context.Context, cfg bootstrapConfig, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	if err := validateBootstrapConfig(&cfg); err != nil {
		return err
	}

	db, err := tenant.OpenPostgresPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open postgresql pool: %w", err)
	}
	defer func() {
		_ = db.Close()
	}()

	starter, err := tenant.NewSQLTxStarter(db)
	if err != nil {
		return fmt.Errorf("initialize tx starter: %w", err)
	}

	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{
		Logger: logger,
	})
	if err != nil {
		return fmt.Errorf("initialize platform migrator: %w", err)
	}
	if _, err := migrator.MigratePlatform(ctx, false); err != nil {
		return fmt.Errorf("apply platform migrations: %w", err)
	}

	pwHash, err := hashAdminPassword(cfg.Password)
	if err != nil {
		return fmt.Errorf("hash admin password: %w", err)
	}

	userRepo, err := postgres.NewUserRepo(db, postgres.WithPlatformAdminEmails(cfg.Email))
	if err != nil {
		return fmt.Errorf("initialize user repository: %w", err)
	}

	if err := userRepo.CreateUser(ctx, authdomain.User{
		Email:           cfg.Email,
		PasswordHash:    pwHash,
		FullName:        cfg.FullName,
		IsActive:        true,
		IsPlatformAdmin: true,
	}); err != nil {
		return fmt.Errorf("upsert platform admin user: %w", err)
	}

	logger.Info("bootstrapped local platform super admin user",
		"email", cfg.Email,
		"full_name", cfg.FullName,
		"is_platform_admin", true,
		"note", "ensure PLATFORM_ADMIN_EMAILS includes this email when running cmd/api so audience=platform_admin login is authorized",
	)
	return nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	emailFlag := flag.String("email", "", "Platform admin email (overrides TEVVIT_BOOTSTRAP_ADMIN_EMAIL)")
	passwordFlag := flag.String("password", "", "Platform admin password, min 12 chars (overrides TEVVIT_BOOTSTRAP_ADMIN_PASSWORD)")
	nameFlag := flag.String("name", "", "Platform admin full name (overrides TEVVIT_BOOTSTRAP_ADMIN_NAME)")
	flag.Parse()

	email := strings.TrimSpace(*emailFlag)
	if email == "" {
		email = strings.TrimSpace(os.Getenv("TEVVIT_BOOTSTRAP_ADMIN_EMAIL"))
	}
	password := *passwordFlag
	if password == "" {
		password = os.Getenv("TEVVIT_BOOTSTRAP_ADMIN_PASSWORD")
	}
	fullName := strings.TrimSpace(*nameFlag)
	if fullName == "" {
		fullName = strings.TrimSpace(os.Getenv("TEVVIT_BOOTSTRAP_ADMIN_NAME"))
	}

	cfg := bootstrapConfig{
		AppEnv:      os.Getenv("APP_ENV"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		Email:       email,
		Password:    password,
		FullName:    fullName,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("bootstrap-admin failed", "error", err)
		os.Exit(1)
	}
}
