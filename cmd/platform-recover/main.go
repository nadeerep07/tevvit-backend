package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"os"
	"strings"
	"time"

	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

var (
	errMissingDatabase = errors.New("DATABASE_URL is required")
	errInvalidEmail    = errors.New("valid platform admin email is required (--email or TEVVIT_RECOVER_ADMIN_EMAIL)")
	errAdminNotFound   = errors.New("active platform administrator account not found")
	errAdminInactive   = errors.New("platform administrator account is inactive")
)

type recoverConfig struct {
	DatabaseURL string
	Email       string
	Password    string
	Interactive bool
}

func validateRecoverConfig(cfg *recoverConfig, stdin io.Reader, stdout io.Writer) (generated bool, err error) {
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return false, errMissingDatabase
	}
	email := strings.ToLower(strings.TrimSpace(cfg.Email))
	at := strings.IndexByte(email, '@')
	if email == "" || at <= 0 || at >= len(email)-1 || strings.ContainsAny(email, " \t\r\n") {
		return false, errInvalidEmail
	}
	cfg.Email = email

	pw := strings.TrimSpace(cfg.Password)
	if pw == "" && cfg.Interactive && stdin != nil {
		if stdout != nil {
			_, _ = fmt.Fprint(stdout, "Enter new temporary password (leave empty to auto-generate): ")
		}
		reader := bufio.NewReader(stdin)
		line, readErr := reader.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return false, fmt.Errorf("read password input: %w", readErr)
		}
		pw = strings.TrimSpace(line)
	}

	if pw == "" {
		pw, err = generateStrongTempPassword(16)
		if err != nil {
			return false, err
		}
		generated = true
	} else if err := authdomain.ValidatePasswordStrength(pw); err != nil {
		return false, err
	}
	cfg.Password = pw
	return generated, nil
}

func recoverPlatformAdmin(ctx context.Context, db *sql.DB, email, rawPassword string, logger *slog.Logger) (string, error) {
	if db == nil {
		return "", errors.New("database handle is required")
	}
	if err := authdomain.ValidatePasswordStrength(rawPassword); err != nil {
		return "", err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin platform recovery tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var (
		userID       string
		userActive   bool
		adminActive  bool
		mfaEnabled   bool
		adminRoleKey string
	)
	err = tx.QueryRowContext(ctx, `
SELECT u.id::text, u.is_active, pa.is_active, u.mfa_enabled, pa.admin_role
FROM platform.users u
JOIN platform.platform_admins pa ON pa.user_id = u.id
WHERE LOWER(u.email) = $1
FOR UPDATE OF u, pa`,
		strings.ToLower(strings.TrimSpace(email)),
	).Scan(&userID, &userActive, &adminActive, &mfaEnabled, &adminRoleKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", errAdminNotFound
		}
		return "", fmt.Errorf("lookup platform admin: %w", err)
	}
	if !userActive || !adminActive {
		return "", errAdminInactive
	}

	hasher := security.NewArgon2Hasher(security.DefaultArgon2Params())
	pwHash, err := hasher.Hash(rawPassword)
	if err != nil {
		return "", fmt.Errorf("hash recovery password: %w", err)
	}

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
UPDATE platform.users
SET password_hash = $1,
    must_change_password = TRUE,
    password_changed_at = $2,
    updated_at = $2
WHERE id = $3`,
		pwHash,
		now,
		userID,
	); err != nil {
		return "", fmt.Errorf("update platform admin password: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE platform.sessions
SET revoked_at = $2
WHERE user_id = $1 AND revoked_at IS NULL`,
		userID,
		now,
	); err != nil {
		return "", fmt.Errorf("revoke platform admin sessions: %w", err)
	}

	auditID, err := security.NewUUIDv4()
	if err != nil {
		return "", err
	}
	afterJSON, _ := json.Marshal(map[string]any{
		"user_id":              userID,
		"email":                email,
		"admin_role":           adminRoleKey,
		"mfa_enabled":          mfaEnabled,
		"must_change_password": true,
		"sessions_revoked":     true,
		"recovery_channel":     "cli_platform_recover",
	})

	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.audit_logs (
	id, actor_user_id, actor_email, actor_audience, action,
	target_resource_type, target_resource_id, reason,
	after_json, result, created_at
) VALUES ($1, $2, $3, 'platform_admin', 'PLATFORM_ADMIN_RECOVERY', 'user', $4, 'Controlled CLI solo-founder password recovery', $5::jsonb, 'SUCCESS', $6)`,
		auditID,
		userID,
		email,
		userID,
		string(afterJSON),
		now,
	); err != nil {
		return "", fmt.Errorf("record platform recovery audit log: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit platform recovery tx: %w", err)
	}
	committed = true

	if logger != nil {
		logger.Info("platform admin recovery completed",
			"user_id", userID,
			"email", email,
			"must_change_password", true,
			"mfa_enabled", mfaEnabled,
			"sessions_revoked", true,
		)
	}
	return userID, nil
}

func run(ctx context.Context, cfg recoverConfig, stdin io.Reader, stdout io.Writer, logger *slog.Logger) error {
	generated, err := validateRecoverConfig(&cfg, stdin, stdout)
	if err != nil {
		return err
	}

	db, err := tenant.OpenPostgresPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open postgresql pool: %w", err)
	}
	defer func() {
		_ = db.Close()
	}()

	userID, err := recoverPlatformAdmin(ctx, db, cfg.Email, cfg.Password, logger)
	if err != nil {
		return err
	}

	if stdout != nil {
		_, _ = fmt.Fprintf(stdout, "Recovered platform_admin account %s (%s).\n", cfg.Email, userID)
		_, _ = fmt.Fprintln(stdout, "All existing sessions have been revoked and must_change_password=true has been enforced.")
		if generated {
			_, _ = fmt.Fprintf(stdout, "Temporary password (shown once, change immediately upon login): %s\n", cfg.Password)
		}
	}
	return nil
}

func generateStrongTempPassword(length int) (string, error) {
	if length < 12 {
		length = 16
	}
	const (
		upper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
		lower   = "abcdefghijkmnopqrstuvwxyz"
		digits  = "23456789"
		symbols = "!@#$%^&*"
		all     = upper + lower + digits + symbols
	)
	out := make([]byte, length)
	required := []string{upper, lower, digits, symbols}
	for i, set := range required {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return "", fmt.Errorf("generate temporary password: %w", err)
		}
		out[i] = set[n.Int64()]
	}
	for i := len(required); i < length; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(all))))
		if err != nil {
			return "", fmt.Errorf("generate temporary password: %w", err)
		}
		out[i] = all[n.Int64()]
	}
	for i := len(out) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", fmt.Errorf("shuffle temporary password: %w", err)
		}
		j := int(n.Int64())
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	emailFlag := flag.String("email", "", "Platform admin email (overrides TEVVIT_RECOVER_ADMIN_EMAIL)")
	passwordFlag := flag.String("password", "", "Temporary password (overrides TEVVIT_RECOVER_ADMIN_PASSWORD; auto-generated if omitted)")
	interactiveFlag := flag.Bool("interactive", false, "Prompt for temporary password on stdin if not provided")
	flag.Parse()

	email := strings.TrimSpace(*emailFlag)
	if email == "" {
		email = strings.TrimSpace(os.Getenv("TEVVIT_RECOVER_ADMIN_EMAIL"))
	}
	password := *passwordFlag
	if password == "" {
		password = os.Getenv("TEVVIT_RECOVER_ADMIN_PASSWORD")
	}

	cfg := recoverConfig{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		Email:       email,
		Password:    password,
		Interactive: *interactiveFlag,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := run(ctx, cfg, os.Stdin, os.Stdout, logger); err != nil {
		logger.Error("platform-recover failed", "error", err)
		os.Exit(1)
	}
}
