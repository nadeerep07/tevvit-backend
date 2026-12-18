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
	errNonLocalEnv     = errors.New("bootstrap-admin refuses to run outside APP_ENV=local unless --first-admin is set")
	errAdminExists     = errors.New("--first-admin refused: an active platform administrator already exists (use platform-recover to reset a password)")
	errEmailInUse      = errors.New("--first-admin refused: a user with this email already exists")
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
	// FirstAdmin allows any APP_ENV but only creates the very first platform administrator:
	// it refuses when an active admin exists or the email already belongs to a user.
	FirstAdmin bool
}

func validateBootstrapConfig(cfg *bootstrapConfig) error {
	if strings.TrimSpace(cfg.AppEnv) != "local" && !cfg.FirstAdmin {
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

	if cfg.FirstAdmin {
		var adminExists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM platform.platform_admins WHERE is_active)`).Scan(&adminExists); err != nil {
			return fmt.Errorf("check existing platform admins: %w", err)
		}
		if adminExists {
			return errAdminExists
		}
		var emailInUse bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM platform.users WHERE lower(email) = $1)`, cfg.Email).Scan(&emailInUse); err != nil {
			return fmt.Errorf("check existing user email: %w", err)
		}
		if emailInUse {
			return errEmailInUse
		}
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

	// Explicitly ensure authoritative DB governance row in platform.platform_admins is active.
	adminUser, err := userRepo.FindByEmail(ctx, cfg.Email)
	if err != nil || adminUser == nil {
		return fmt.Errorf("verify bootstrapped platform admin user: %w", err)
	}
	adminRowID, err := security.NewUUIDv4()
	if err != nil {
		return fmt.Errorf("generate platform admin row id: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO platform.platform_admins (id, user_id, admin_role, is_active, created_at, updated_at)
VALUES ($1, $2, 'super_admin', TRUE, NOW(), NOW())
ON CONFLICT (user_id) DO UPDATE SET
	admin_role = EXCLUDED.admin_role,
	is_active = TRUE,
	updated_at = NOW()`,
		adminRowID,
		adminUser.ID,
	); err != nil {
		return fmt.Errorf("upsert platform.platform_admins row: %w", err)
	}

	logger.Info("bootstrapped platform super admin user",
		"user_id", adminUser.ID,
		"email", cfg.Email,
		"full_name", cfg.FullName,
		"is_platform_admin", true,
		"platform_admins_table", "active",
	)
	return nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	emailFlag := flag.String("email", "", "Platform admin email (overrides TEVVIT_BOOTSTRAP_ADMIN_EMAIL)")
	passwordFlag := flag.String("password", "", "Platform admin password, min 12 chars (overrides TEVVIT_BOOTSTRAP_ADMIN_PASSWORD)")
	nameFlag := flag.String("name", "", "Platform admin full name (overrides TEVVIT_BOOTSTRAP_ADMIN_NAME)")
	firstAdminFlag := flag.Bool("first-admin", false, "Allow non-local environments, but only to create the first platform admin (pass the password via TEVVIT_BOOTSTRAP_ADMIN_PASSWORD)")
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
		FirstAdmin:  *firstAdminFlag,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("bootstrap-admin failed", "error", err)
		os.Exit(1)
	}
}
