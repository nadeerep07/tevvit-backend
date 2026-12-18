package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

// PlatformAdminRepo stores the HQ administrator roster (platform.platform_admins + platform.users).
type PlatformAdminRepo struct {
	db *sql.DB
}

// NewPlatformAdminRepo constructs a PlatformAdminRepo.
func NewPlatformAdminRepo(db *sql.DB) (*PlatformAdminRepo, error) {
	if db == nil {
		return nil, errors.New("postgres platform admin repo requires non-nil *sql.DB")
	}
	return &PlatformAdminRepo{db: db}, nil
}

var _ authapp.PlatformAdminStore = (*PlatformAdminRepo)(nil)

const platformAdminSelect = `
SELECT u.id::text, u.email, u.full_name, pa.admin_role, pa.is_active, u.mfa_enabled,
       u.must_change_password,
       (SELECT MAX(s.created_at) FROM platform.sessions s
         WHERE s.user_id = u.id AND s.audience = 'platform_admin'),
       pa.created_at
FROM platform.platform_admins pa
JOIN platform.users u ON u.id = pa.user_id`

func scanPlatformAdmin(row rowScanner) (authapp.PlatformAdminSummary, error) {
	var (
		a        authapp.PlatformAdminSummary
		lastSign sql.NullTime
	)
	if err := row.Scan(&a.UserID, &a.Email, &a.FullName, &a.AdminRole, &a.IsActive, &a.MFAEnabled,
		&a.MustChangePassword, &lastSign, &a.CreatedAt); err != nil {
		return a, err
	}
	if lastSign.Valid {
		t := lastSign.Time.UTC()
		a.LastSignInAt = &t
	}
	a.CreatedAt = a.CreatedAt.UTC()
	return a, nil
}

// ListPlatformAdmins returns active administrators first, then by email.
func (r *PlatformAdminRepo) ListPlatformAdmins(ctx context.Context) ([]authapp.PlatformAdminSummary, error) {
	rows, err := r.db.QueryContext(ctx, platformAdminSelect+` ORDER BY pa.is_active DESC, u.email`)
	if err != nil {
		return nil, fmt.Errorf("list platform admins: %w", err)
	}
	defer rows.Close()
	out := []authapp.PlatformAdminSummary{}
	for rows.Next() {
		a, err := scanPlatformAdmin(rows)
		if err != nil {
			return nil, fmt.Errorf("scan platform admin: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *PlatformAdminRepo) get(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID string) (authapp.PlatformAdminSummary, error) {
	a, err := scanPlatformAdmin(q.QueryRowContext(ctx, platformAdminSelect+` WHERE u.id = $1::uuid`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return a, authdomain.ErrPlatformAdminNotFound
	}
	return a, err
}

// CreatePlatformAdmin inserts a new user (temporary password, must change it) and its admin row.
func (r *PlatformAdminRepo) CreatePlatformAdmin(ctx context.Context, in authapp.NewPlatformAdmin) (authapp.PlatformAdminSummary, error) {
	userID, err := platformNewUUIDv7(in.CreatedAt)
	if err != nil {
		return authapp.PlatformAdminSummary{}, err
	}
	adminID, err := platformNewUUIDv7(in.CreatedAt)
	if err != nil {
		return authapp.PlatformAdminSummary{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return authapp.PlatformAdminSummary{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.users (id, email, password_hash, full_name, is_active, mfa_enabled,
                            must_change_password, created_at, updated_at)
VALUES ($1, $2, $3, $4, TRUE, FALSE, TRUE, $5, $5)`,
		userID, strings.ToLower(strings.TrimSpace(in.Email)), in.PasswordHash, in.FullName, in.CreatedAt.UTC(),
	); err != nil {
		if platformIsPgCode(err, platformPgCodeUniqueViolation) {
			return authapp.PlatformAdminSummary{}, authdomain.ErrEmailInUse
		}
		return authapp.PlatformAdminSummary{}, fmt.Errorf("insert platform admin user: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.platform_admins (id, user_id, admin_role, is_active, created_at, updated_at)
VALUES ($1, $2, 'super_admin', TRUE, $3, $3)`, adminID, userID, in.CreatedAt.UTC()); err != nil {
		return authapp.PlatformAdminSummary{}, fmt.Errorf("insert platform admin: %w", err)
	}
	a, err := r.get(ctx, tx, userID)
	if err != nil {
		return a, err
	}
	return a, tx.Commit()
}

// SetPlatformAdminActive flips an administrator's access. All active admin rows are locked first,
// so two admins deactivating each other at the same moment cannot leave zero active admins.
func (r *PlatformAdminRepo) SetPlatformAdminActive(ctx context.Context, userID string, active bool, now time.Time) (authapp.PlatformAdminSummary, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return authapp.PlatformAdminSummary{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT user_id::text FROM platform.platform_admins WHERE is_active ORDER BY id FOR UPDATE`)
	if err != nil {
		return authapp.PlatformAdminSummary{}, fmt.Errorf("lock platform admins: %w", err)
	}
	activeIDs := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return authapp.PlatformAdminSummary{}, err
		}
		activeIDs[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return authapp.PlatformAdminSummary{}, err
	}

	if !active && activeIDs[userID] && len(activeIDs) <= 1 {
		return authapp.PlatformAdminSummary{}, authdomain.ErrLastPlatformAdmin
	}
	res, err := tx.ExecContext(ctx, `
UPDATE platform.platform_admins SET is_active = $2, updated_at = $3 WHERE user_id = $1::uuid`,
		userID, active, now.UTC())
	if err != nil {
		return authapp.PlatformAdminSummary{}, fmt.Errorf("update platform admin: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return authapp.PlatformAdminSummary{}, authdomain.ErrPlatformAdminNotFound
	}
	a, err := r.get(ctx, tx, userID)
	if err != nil {
		return a, err
	}
	return a, tx.Commit()
}
