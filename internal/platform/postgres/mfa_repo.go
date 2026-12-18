package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

// MFARepo implements auth/application.MFAStore on platform.user_mfa_totp and
// platform.user_mfa_recovery_codes (migration 00008).
type MFARepo struct {
	db *sql.DB
}

// NewMFARepo constructs an MFARepo.
func NewMFARepo(db *sql.DB) (*MFARepo, error) {
	if db == nil {
		return nil, errors.New("postgres mfa repo requires non-nil *sql.DB")
	}
	return &MFARepo{db: db}, nil
}

var _ authapp.MFAStore = (*MFARepo)(nil)

func (r *MFARepo) GetTOTP(ctx context.Context, userID string) (*authapp.TOTPRecord, error) {
	var (
		rec      authapp.TOTPRecord
		verified sql.NullTime
		lastStep sql.NullInt64
	)
	err := r.db.QueryRowContext(ctx, `
SELECT user_id, secret_ciphertext, secret_nonce, key_version, verified_at, last_used_step
FROM platform.user_mfa_totp WHERE user_id = $1`, userID).
		Scan(&rec.UserID, &rec.SecretCiphertext, &rec.SecretNonce, &rec.KeyVersion, &verified, &lastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get totp: %w", err)
	}
	if verified.Valid {
		t := verified.Time
		rec.VerifiedAt = &t
	}
	if lastStep.Valid {
		v := lastStep.Int64
		rec.LastUsedStep = &v
	}
	return &rec, nil
}

func (r *MFARepo) SavePendingTOTP(ctx context.Context, rec authapp.TOTPRecord, hashes []string, now time.Time) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
INSERT INTO platform.user_mfa_totp (user_id, secret_ciphertext, secret_nonce, key_version, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5)
ON CONFLICT (user_id) DO UPDATE SET
    secret_ciphertext = EXCLUDED.secret_ciphertext,
    secret_nonce = EXCLUDED.secret_nonce,
    key_version = EXCLUDED.key_version,
    last_used_step = NULL,
    updated_at = EXCLUDED.updated_at
WHERE platform.user_mfa_totp.verified_at IS NULL`,
			rec.UserID, rec.SecretCiphertext, rec.SecretNonce, rec.KeyVersion, now.UTC())
		if err != nil {
			return fmt.Errorf("save pending totp: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return authdomain.ErrMFAAlreadyEnabled
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM platform.user_mfa_recovery_codes WHERE user_id = $1`, rec.UserID); err != nil {
			return fmt.Errorf("clear recovery codes: %w", err)
		}
		for _, h := range hashes {
			id, err := security.NewUUIDv4()
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.user_mfa_recovery_codes (id, user_id, code_hash, created_at) VALUES ($1, $2, $3, $4)`,
				id, rec.UserID, h, now.UTC()); err != nil {
				return fmt.Errorf("insert recovery code: %w", err)
			}
		}
		return nil
	})
}

func (r *MFARepo) ConfirmTOTP(ctx context.Context, userID string, step int64, now time.Time) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
UPDATE platform.user_mfa_totp SET verified_at = $2, last_used_step = $3, updated_at = $2
WHERE user_id = $1 AND verified_at IS NULL`, userID, now.UTC(), step)
		if err != nil {
			return fmt.Errorf("confirm totp: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return authdomain.ErrMFAAlreadyEnabled
		}
		if _, err := tx.ExecContext(ctx, `UPDATE platform.users SET mfa_enabled = TRUE, updated_at = $2 WHERE id = $1`, userID, now.UTC()); err != nil {
			return fmt.Errorf("enable mfa flag: %w", err)
		}
		return nil
	})
}

func (r *MFARepo) UseTOTPStep(ctx context.Context, userID string, step int64, now time.Time) (bool, error) {
	res, err := r.db.ExecContext(ctx, `
UPDATE platform.user_mfa_totp SET last_used_step = $2, updated_at = $3
WHERE user_id = $1 AND verified_at IS NOT NULL AND (last_used_step IS NULL OR last_used_step < $2)`,
		userID, step, now.UTC())
	if err != nil {
		return false, fmt.Errorf("use totp step: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (r *MFARepo) UseRecoveryCode(ctx context.Context, userID, codeHash string, now time.Time) (bool, error) {
	res, err := r.db.ExecContext(ctx, `
UPDATE platform.user_mfa_recovery_codes SET used_at = $3
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`, userID, codeHash, now.UTC())
	if err != nil {
		return false, fmt.Errorf("use recovery code: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (r *MFARepo) CountUnusedRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM platform.user_mfa_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, userID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count recovery codes: %w", err)
	}
	return n, nil
}

func (r *MFARepo) ResetMFA(ctx context.Context, userID string, now time.Time) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM platform.user_mfa_recovery_codes WHERE user_id = $1`, userID); err != nil {
			return fmt.Errorf("delete recovery codes: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM platform.user_mfa_totp WHERE user_id = $1`, userID); err != nil {
			return fmt.Errorf("delete totp: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE platform.users SET mfa_enabled = FALSE, updated_at = $2 WHERE id = $1`, userID, now.UTC()); err != nil {
			return fmt.Errorf("clear mfa flag: %w", err)
		}
		return nil
	})
}

func (r *MFARepo) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
