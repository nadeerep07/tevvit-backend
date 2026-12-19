package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
	orgapp "github.com/tevvit/tevvit-backend/internal/modules/organizations/application"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	producttourapp "github.com/tevvit/tevvit-backend/internal/modules/producttour/application"
	tourdomain "github.com/tevvit/tevvit-backend/internal/modules/producttour/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
	"github.com/tevvit/tevvit-backend/migrations"
)

// Compile-time interface conformance assertions.
var (
	_ authapp.UserRepository               = (*UserRepo)(nil)
	_ orgapp.OwnerProvisioner              = (*UserRepo)(nil)
	_ orgapp.StaffDirectory                = (*UserRepo)(nil)
	_ orgapp.MembershipDirectory           = (*MembershipDirectory)(nil)
	_ authapp.SessionRepository            = (*SessionRepo)(nil)
	_ orgapp.OrganizationRepository        = (*OrganizationRepo)(nil)
	_ orgapp.TenantProvisioningPort        = (*TenantProvisionerAdapter)(nil)
	_ orgapp.AuditLogRepository            = (*AuditLogRepo)(nil)
	_ subapp.SubscriptionRepository        = (*SubscriptionRepo)(nil)
	_ producttourapp.Repository            = (*ProductTourRepo)(nil)
	_ authapp.PasswordResetTokenRepository = (*PasswordResetTokenRepo)(nil)
)

const (
	platformPgCodeUniqueViolation = "23505"
	platformPgCodeUndefinedTable  = "42P01"

	// uninitializedPasswordHash is stored for newly provisioned owners until they set a password
	// via invitation acceptance or password reset. It is intentionally invalid for Argon2id verification.
	uninitializedPasswordHash = "!uninitialized"
)

// ---------------------------------------------------------------------------
// UserRepo & MembershipDirectory
// ---------------------------------------------------------------------------

// UserRepoOption configures optional behavior on UserRepo.
type UserRepoOption func(*UserRepo)

// WithPlatformAdminEmails registers emails recognized as platform administrators ONLY when
// WithAllowEnvAdminFallback(true) is enabled (APP_ENV=local) and no row exists in platform.platform_admins.
func WithPlatformAdminEmails(emails ...string) UserRepoOption {
	return func(r *UserRepo) {
		for _, e := range emails {
			norm := strings.ToLower(strings.TrimSpace(e))
			if norm != "" {
				r.platformAdminEmails[norm] = true
			}
		}
	}
}

// WithAllowEnvAdminFallback controls whether PLATFORM_ADMIN_EMAILS may be used as a fallback
// when no row exists in platform.platform_admins. Must be true ONLY in local dev (APP_ENV=local)
// and strictly false in staging and production.
func WithAllowEnvAdminFallback(allow bool) UserRepoOption {
	return func(r *UserRepo) {
		r.allowEnvAdminFallback = allow
	}
}

// UserRepo implements auth/application.UserRepository and organizations/application.OwnerProvisioner
// against platform.users and platform.organization_memberships.
type UserRepo struct {
	db                    *sql.DB
	mu                    sync.RWMutex
	platformAdminEmails   map[string]bool
	allowEnvAdminFallback bool
}

// NewUserRepo constructs a PostgreSQL-backed UserRepo.
func NewUserRepo(db *sql.DB, opts ...UserRepoOption) (*UserRepo, error) {
	if db == nil {
		return nil, errors.New("postgres user repo requires non-nil *sql.DB")
	}
	r := &UserRepo{
		db:                  db,
		platformAdminEmails: make(map[string]bool),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r, nil
}

// AsMembershipDirectory returns an adapter implementing organizations/application.MembershipDirectory.
func (r *UserRepo) AsMembershipDirectory() *MembershipDirectory {
	return NewMembershipDirectory(r)
}

// CreateUser inserts or updates a platform.users record (useful for bootstrapping/seeding).
// If user.IsPlatformAdmin is true, it records admin eligibility in platform.platform_admins when available
// and tracks the normalized email in-process as fallback.
func (r *UserRepo) CreateUser(ctx context.Context, user authdomain.User) error {
	email := strings.ToLower(strings.TrimSpace(user.Email))
	if email == "" {
		return errors.New("user email is required")
	}
	id := strings.TrimSpace(user.ID)
	if id == "" {
		var err error
		id, err = platformNewUUIDv7(time.Now().UTC())
		if err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	createdAt := user.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	updatedAt := user.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = now
	}

	var persistedID string
	err := r.db.QueryRowContext(ctx, `
INSERT INTO platform.users (
	id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled,
	must_change_password, password_changed_at, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (email) DO UPDATE SET
	password_hash = EXCLUDED.password_hash,
	full_name = EXCLUDED.full_name,
	phone_e164 = EXCLUDED.phone_e164,
	is_active = EXCLUDED.is_active,
	-- mfa_enabled is owned by MFARepo (enroll/reset); a stale in-memory copy must never clear it.
	mfa_enabled = platform.users.mfa_enabled,
	must_change_password = EXCLUDED.must_change_password,
	password_changed_at = COALESCE(EXCLUDED.password_changed_at, platform.users.password_changed_at),
	updated_at = EXCLUDED.updated_at
RETURNING id::text`,
		id,
		email,
		user.PasswordHash,
		strings.TrimSpace(user.FullName),
		platformNullIfEmpty(user.PhoneE164),
		user.IsActive,
		user.MFAEnabled,
		user.MustChangePassword,
		platformNullTime(user.PasswordChangedAt),
		createdAt.UTC(),
		updatedAt.UTC(),
	).Scan(&persistedID)
	if err != nil {
		return fmt.Errorf("create platform user: %w", err)
	}

	if user.IsPlatformAdmin {
		r.mu.Lock()
		r.platformAdminEmails[email] = true
		r.mu.Unlock()

		adminID, _ := platformNewUUIDv7(now)
		_, adminErr := r.db.ExecContext(ctx, `
INSERT INTO platform.platform_admins (id, user_id, admin_role, is_active, created_at, updated_at)
VALUES ($1, $2, 'super_admin', TRUE, NOW(), NOW())
ON CONFLICT (user_id) DO NOTHING`, // never re-activate: deactivation is owned by PlatformAdminRepo
			adminID,
			persistedID,
		)
		if adminErr != nil && !platformIsPgCode(adminErr, platformPgCodeUndefinedTable) {
			return fmt.Errorf("record platform admin: %w", adminErr)
		}
	}
	return nil
}

// AddMembership inserts or updates a platform.organization_memberships record.
func (r *UserRepo) AddMembership(ctx context.Context, m authdomain.Membership) error {
	id := strings.TrimSpace(m.ID)
	if id == "" {
		var err error
		id, err = platformNewUUIDv7(time.Now().UTC())
		if err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	createdAt := m.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	updatedAt := m.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = now
	}
	status := m.Status
	if status == "" {
		status = authdomain.MembershipActive
	}

	_, err := r.db.ExecContext(ctx, `
INSERT INTO platform.organization_memberships (
	id, user_id, organization_id, role_key, status, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, organization_id) DO UPDATE SET
	role_key = EXCLUDED.role_key,
	status = EXCLUDED.status,
	updated_at = EXCLUDED.updated_at`,
		id,
		strings.TrimSpace(m.UserID),
		strings.TrimSpace(m.OrganizationID),
		string(m.RoleKey),
		string(status),
		createdAt.UTC(),
		updatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("upsert organization membership: %w", err)
	}
	return nil
}

// FindByEmail retrieves a platform user by normalized email, returning (nil, nil) if not found.
func (r *UserRepo) FindByEmail(ctx context.Context, email string) (*authdomain.User, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	if norm == "" {
		return nil, nil
	}

	var (
		u                 authdomain.User
		phone             sql.NullString
		passwordChangedAt sql.NullTime
	)
	err := r.db.QueryRowContext(ctx, `
SELECT id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled,
       must_change_password, password_changed_at, created_at, updated_at
FROM platform.users
WHERE LOWER(email) = $1`,
		norm,
	).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&phone,
		&u.IsActive,
		&u.MFAEnabled,
		&u.MustChangePassword,
		&passwordChangedAt,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("find user by email: %w", err)
	}
	if phone.Valid {
		u.PhoneE164 = phone.String
	}
	if passwordChangedAt.Valid {
		t := passwordChangedAt.Time.UTC()
		u.PasswordChangedAt = &t
	}
	isAdmin, err := r.isPlatformAdmin(ctx, u.ID, u.Email)
	if err != nil {
		return nil, err
	}
	u.IsPlatformAdmin = isAdmin
	return &u, nil
}

// FindByID retrieves a platform user by ID, returning (nil, nil) if not found.
func (r *UserRepo) FindByID(ctx context.Context, userID string) (*authdomain.User, error) {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return nil, nil
	}

	var (
		u                 authdomain.User
		phone             sql.NullString
		passwordChangedAt sql.NullTime
	)
	err := r.db.QueryRowContext(ctx, `
SELECT id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled,
       must_change_password, password_changed_at, created_at, updated_at
FROM platform.users
WHERE id = $1`,
		uid,
	).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&phone,
		&u.IsActive,
		&u.MFAEnabled,
		&u.MustChangePassword,
		&passwordChangedAt,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("find user by id: %w", err)
	}
	if phone.Valid {
		u.PhoneE164 = phone.String
	}
	if passwordChangedAt.Valid {
		t := passwordChangedAt.Time.UTC()
		u.PasswordChangedAt = &t
	}
	isAdmin, err := r.isPlatformAdmin(ctx, u.ID, u.Email)
	if err != nil {
		return nil, err
	}
	u.IsPlatformAdmin = isAdmin
	return &u, nil
}

// UpdatePassword updates a user's Argon2id password hash, must_change_password flag, and password_changed_at.
func (r *UserRepo) UpdatePassword(ctx context.Context, userID, passwordHash string, mustChange bool, changedAt time.Time) error {
	res, err := r.db.ExecContext(ctx, `
UPDATE platform.users
SET password_hash = $1,
    must_change_password = $2,
    password_changed_at = $3,
    updated_at = $3
WHERE id = $4`,
		passwordHash,
		mustChange,
		changedAt.UTC(),
		strings.TrimSpace(userID),
	)
	if err != nil {
		return fmt.Errorf("update user password: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check updated user password rows: %w", err)
	}
	if affected == 0 {
		return authdomain.ErrInvalidToken
	}
	return nil
}

// ListActiveMemberships returns all ACTIVE organization memberships for the given user.
func (r *UserRepo) ListActiveMemberships(ctx context.Context, userID string) ([]authdomain.Membership, error) {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return []authdomain.Membership{}, nil
	}

	rows, err := r.db.QueryContext(ctx, `
SELECT id, user_id, organization_id, role_key, status, created_at, updated_at
FROM platform.organization_memberships
WHERE user_id = $1 AND status = 'ACTIVE'
ORDER BY created_at ASC`,
		uid,
	)
	if err != nil {
		return nil, fmt.Errorf("list active memberships: %w", err)
	}
	defer rows.Close()

	out := make([]authdomain.Membership, 0)
	for rows.Next() {
		var (
			m       authdomain.Membership
			roleKey string
			status  string
		)
		if err := rows.Scan(
			&m.ID,
			&m.UserID,
			&m.OrganizationID,
			&roleKey,
			&status,
			&m.CreatedAt,
			&m.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan active membership: %w", err)
		}
		m.RoleKey = authdomain.RoleKey(roleKey)
		m.Status = authdomain.MembershipStatus(status)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active memberships: %w", err)
	}
	return out, nil
}

// EnsureOwnerMembership creates or links the initial Shop Owner account and assigns an ACTIVE
// OWNER membership for orgID inside a single atomic transaction.
func (r *UserRepo) EnsureOwnerMembership(ctx context.Context, orgID, email, fullName, phone string) (string, error) {
	orgID = strings.TrimSpace(orgID)
	email = strings.ToLower(strings.TrimSpace(email))
	fullName = strings.TrimSpace(fullName)
	phone = strings.TrimSpace(phone)

	if orgID == "" || email == "" {
		return "", errors.New("organization_id and owner email are required")
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin ensure owner membership tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var userID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM platform.users WHERE LOWER(email) = $1`, email).Scan(&userID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("lookup owner user by email: %w", err)
		}
		userID, err = platformNewUUIDv7(time.Now().UTC())
		if err != nil {
			return "", err
		}
		if fullName == "" {
			fullName = email
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.users (
	id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, TRUE, FALSE, NOW(), NOW())`,
			userID,
			email,
			uninitializedPasswordHash,
			fullName,
			platformNullIfEmpty(phone),
		); err != nil {
			return "", fmt.Errorf("insert owner user: %w", err)
		}
	}

	membershipID, err := platformNewUUIDv7(time.Now().UTC())
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.organization_memberships (
	id, user_id, organization_id, role_key, status, created_at, updated_at
) VALUES ($1, $2, $3, 'OWNER', 'ACTIVE', NOW(), NOW())
ON CONFLICT (user_id, organization_id) DO UPDATE SET
	role_key = 'OWNER',
	status = 'ACTIVE',
	updated_at = NOW()`,
		membershipID,
		userID,
		orgID,
	); err != nil {
		return "", fmt.Errorf("upsert owner membership: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit ensure owner membership tx: %w", err)
	}
	committed = true
	return userID, nil
}

// EnsureOwnerMembershipWithPassword creates or links the initial Shop Owner user and hashes
// rawPassword with Argon2id when supplied so the owner can sign in immediately after onboarding.
func (r *UserRepo) EnsureOwnerMembershipWithPassword(ctx context.Context, orgID, email, fullName, phone, rawPassword string) (string, error) {
	if len(rawPassword) < 8 {
		return "", fmt.Errorf("owner password must be at least 8 characters")
	}
	hash, err := security.NewArgon2Hasher(security.DefaultArgon2Params()).Hash(rawPassword)
	if err != nil {
		return "", fmt.Errorf("hash owner password: %w", err)
	}
	userID, err := r.EnsureOwnerMembership(ctx, orgID, email, fullName, phone)
	if err != nil {
		return "", err
	}
	if _, err := r.db.ExecContext(ctx, `
UPDATE platform.users
SET password_hash = $1, must_change_password = TRUE, updated_at = NOW()
WHERE id = $2 AND password_hash = $3`,
		hash, userID, uninitializedPasswordHash,
	); err != nil {
		return "", fmt.Errorf("set owner password hash: %w", err)
	}
	return userID, nil
}

// ---------------------------------------------------------------------------
// UserRepo: organizations/application.StaffDirectory implementation
// ---------------------------------------------------------------------------

// ListOrganizationStaff lists all staff members and memberships for organizationID.
func (r *UserRepo) ListOrganizationStaff(ctx context.Context, organizationID string) ([]orgdomain.StaffMember, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT u.id::text, u.email, u.full_name, u.phone_e164, m.role_key, m.status,
       u.is_active, u.must_change_password, m.created_at, m.updated_at
FROM platform.organization_memberships m
JOIN platform.users u ON u.id = m.user_id
WHERE m.organization_id = $1
ORDER BY m.created_at ASC`,
		strings.TrimSpace(organizationID),
	)
	if err != nil {
		return nil, fmt.Errorf("list organization staff: %w", err)
	}
	defer rows.Close()

	out := make([]orgdomain.StaffMember, 0)
	for rows.Next() {
		var (
			s     orgdomain.StaffMember
			phone sql.NullString
		)
		if err := rows.Scan(
			&s.UserID,
			&s.Email,
			&s.FullName,
			&phone,
			&s.RoleKey,
			&s.Status,
			&s.IsActive,
			&s.MustChangePassword,
			&s.CreatedAt,
			&s.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan organization staff: %w", err)
		}
		if phone.Valid {
			s.Phone = phone.String
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organization staff: %w", err)
	}
	return out, nil
}

// GetOrganizationStaffMember retrieves a single staff member by (organizationID, userID), or nil if not found.
func (r *UserRepo) GetOrganizationStaffMember(ctx context.Context, organizationID, userID string) (*orgdomain.StaffMember, error) {
	var (
		s     orgdomain.StaffMember
		phone sql.NullString
	)
	err := r.db.QueryRowContext(ctx, `
SELECT u.id::text, u.email, u.full_name, u.phone_e164, m.role_key, m.status,
       u.is_active, u.must_change_password, m.created_at, m.updated_at
FROM platform.organization_memberships m
JOIN platform.users u ON u.id = m.user_id
WHERE m.organization_id = $1 AND m.user_id = $2`,
		strings.TrimSpace(organizationID),
		strings.TrimSpace(userID),
	).Scan(
		&s.UserID,
		&s.Email,
		&s.FullName,
		&phone,
		&s.RoleKey,
		&s.Status,
		&s.IsActive,
		&s.MustChangePassword,
		&s.CreatedAt,
		&s.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get organization staff member: %w", err)
	}
	if phone.Valid {
		s.Phone = phone.String
	}
	return &s, nil
}

// CreateOrLinkStaffMember creates a new platform.users row (or links an existing one by email)
// and upserts an ACTIVE membership in platform.organization_memberships.
func (r *UserRepo) CreateOrLinkStaffMember(ctx context.Context, in orgapp.CreateStaffRecordInput) (orgdomain.StaffMember, error) {
	orgID := strings.TrimSpace(in.OrganizationID)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	fullName := strings.TrimSpace(in.FullName)
	phone := strings.TrimSpace(in.Phone)
	roleKey := strings.ToUpper(strings.TrimSpace(in.RoleKey))

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return orgdomain.StaffMember{}, fmt.Errorf("begin create staff tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var userID string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM platform.users WHERE LOWER(email) = $1`, email).Scan(&userID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return orgdomain.StaffMember{}, fmt.Errorf("lookup staff user by email: %w", err)
		}
		userID, err = platformNewUUIDv7(time.Now().UTC())
		if err != nil {
			return orgdomain.StaffMember{}, err
		}
		pwHash := in.PasswordHash
		if pwHash == "" {
			pwHash = uninitializedPasswordHash
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.users (
	id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled,
	must_change_password, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, TRUE, FALSE, $6, NOW(), NOW())`,
			userID,
			email,
			pwHash,
			fullName,
			platformNullIfEmpty(phone),
			in.MustChangePassword,
		); err != nil {
			return orgdomain.StaffMember{}, fmt.Errorf("insert staff user: %w", err)
		}
	}

	memID, err := platformNewUUIDv7(time.Now().UTC())
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.organization_memberships (
	id, user_id, organization_id, role_key, status, created_at, updated_at
) VALUES ($1, $2, $3, $4, 'ACTIVE', NOW(), NOW())
ON CONFLICT (user_id, organization_id) DO UPDATE SET
	role_key = EXCLUDED.role_key,
	status = 'ACTIVE',
	updated_at = NOW()`,
		memID,
		userID,
		orgID,
		roleKey,
	); err != nil {
		return orgdomain.StaffMember{}, fmt.Errorf("upsert staff membership: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return orgdomain.StaffMember{}, fmt.Errorf("commit create staff tx: %w", err)
	}
	committed = true

	member, err := r.GetOrganizationStaffMember(ctx, orgID, userID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if member == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	return *member, nil
}

// UpdateStaffMember updates a staff member's full_name and/or role_key inside organizationID.
func (r *UserRepo) UpdateStaffMember(ctx context.Context, organizationID, userID string, in orgapp.UpdateStaffRecordInput) (orgdomain.StaffMember, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return orgdomain.StaffMember{}, fmt.Errorf("begin update staff tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if in.FullName != nil {
		if _, err := tx.ExecContext(ctx, `
UPDATE platform.users SET full_name = $1, updated_at = NOW() WHERE id = $2`,
			strings.TrimSpace(*in.FullName), strings.TrimSpace(userID),
		); err != nil {
			return orgdomain.StaffMember{}, fmt.Errorf("update staff full name: %w", err)
		}
	}
	if in.RoleKey != nil {
		res, err := tx.ExecContext(ctx, `
UPDATE platform.organization_memberships
SET role_key = $1, updated_at = NOW()
WHERE organization_id = $2 AND user_id = $3`,
			strings.ToUpper(strings.TrimSpace(*in.RoleKey)),
			strings.TrimSpace(organizationID),
			strings.TrimSpace(userID),
		)
		if err != nil {
			return orgdomain.StaffMember{}, fmt.Errorf("update staff role: %w", err)
		}
		if affected, _ := res.RowsAffected(); affected == 0 {
			return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
		}
	}

	if err := tx.Commit(); err != nil {
		return orgdomain.StaffMember{}, fmt.Errorf("commit update staff tx: %w", err)
	}
	committed = true

	member, err := r.GetOrganizationStaffMember(ctx, organizationID, userID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if member == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	return *member, nil
}

// SetStaffMembershipStatus updates a staff member's membership status (e.g., INACTIVE or ACTIVE).
func (r *UserRepo) SetStaffMembershipStatus(ctx context.Context, organizationID, userID, status string) (orgdomain.StaffMember, error) {
	res, err := r.db.ExecContext(ctx, `
UPDATE platform.organization_memberships
SET status = $1, updated_at = NOW()
WHERE organization_id = $2 AND user_id = $3`,
		strings.ToUpper(strings.TrimSpace(status)),
		strings.TrimSpace(organizationID),
		strings.TrimSpace(userID),
	)
	if err != nil {
		return orgdomain.StaffMember{}, fmt.Errorf("update staff membership status: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	member, err := r.GetOrganizationStaffMember(ctx, organizationID, userID)
	if err != nil {
		return orgdomain.StaffMember{}, err
	}
	if member == nil {
		return orgdomain.StaffMember{}, orgdomain.ErrStaffNotFound
	}
	return *member, nil
}

// UpdateUserPasswordHash updates a user's password hash and must_change_password flag.
func (r *UserRepo) UpdateUserPasswordHash(ctx context.Context, userID, passwordHash string, mustChange bool) error {
	return r.UpdatePassword(ctx, userID, passwordHash, mustChange, time.Now().UTC())
}

func (r *UserRepo) isPlatformAdmin(ctx context.Context, userID, email string) (bool, error) {
	// Authoritative DB governance: check platform.platform_admins FIRST.
	// If a row exists, its is_active flag is strictly authoritative (is_active=FALSE blocks auth
	// even if the email is configured in PLATFORM_ADMIN_EMAILS).
	var isActive bool
	err := r.db.QueryRowContext(ctx, `
SELECT is_active
FROM platform.platform_admins
WHERE user_id = $1`,
		strings.TrimSpace(userID),
	).Scan(&isActive)
	if err == nil {
		return isActive, nil
	}
	if !errors.Is(err, sql.ErrNoRows) && !platformIsPgCode(err, platformPgCodeUndefinedTable) {
		return false, fmt.Errorf("check platform admin status: %w", err)
	}

	// No row exists in platform.platform_admins: fall back to PLATFORM_ADMIN_EMAILS
	// ONLY when explicitly permitted (APP_ENV == "local").
	if !r.allowEnvAdminFallback {
		return false, nil
	}
	norm := strings.ToLower(strings.TrimSpace(email))
	r.mu.RLock()
	configured := r.platformAdminEmails[norm]
	r.mu.RUnlock()
	return configured, nil
}

// MembershipDirectory adapts *UserRepo to organizations/application.MembershipDirectory.
type MembershipDirectory struct {
	users *UserRepo
}

// NewMembershipDirectory wraps a *UserRepo to satisfy organizations/application.MembershipDirectory.
func NewMembershipDirectory(users *UserRepo) *MembershipDirectory {
	return &MembershipDirectory{users: users}
}

// ListActiveMemberships implements organizations/application.MembershipDirectory.
func (d *MembershipDirectory) ListActiveMemberships(ctx context.Context, userID string) ([]orgapp.UserMembership, error) {
	if d == nil || d.users == nil {
		return []orgapp.UserMembership{}, nil
	}
	mems, err := d.users.ListActiveMemberships(ctx, userID)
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

// ---------------------------------------------------------------------------
// SessionRepo
// ---------------------------------------------------------------------------

// SessionRepo implements auth/application.SessionRepository against platform.sessions.
type SessionRepo struct {
	db *sql.DB
}

// NewSessionRepo constructs a PostgreSQL-backed SessionRepo.
func NewSessionRepo(db *sql.DB) (*SessionRepo, error) {
	if db == nil {
		return nil, errors.New("postgres session repo requires non-nil *sql.DB")
	}
	return &SessionRepo{db: db}, nil
}

// Create inserts a new revocable refresh session into platform.sessions.
func (r *SessionRepo) Create(ctx context.Context, session authdomain.Session) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO platform.sessions (
	id, user_id, audience, active_organization_id, token_family_id,
	refresh_token_hash, rotated_at, revoked_at, expires_at, created_at,
	policy_key, absolute_expires_at, last_activity_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		session.ID,
		session.UserID,
		string(session.Audience),
		platformNullIfEmpty(session.ActiveOrganizationID),
		session.TokenFamilyID,
		session.RefreshTokenHash,
		platformNullTime(session.RotatedAt),
		platformNullTime(session.RevokedAt),
		session.ExpiresAt.UTC(),
		session.CreatedAt.UTC(),
		string(session.PolicyKey),
		session.AbsoluteExpiresAt.UTC(),
		session.LastActivityAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// FindByID retrieves a session by ID, returning (nil, nil) if not found.
func (r *SessionRepo) FindByID(ctx context.Context, sessionID string) (*authdomain.Session, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil, nil
	}
	row := r.db.QueryRowContext(ctx, `
SELECT id, user_id, audience, active_organization_id, token_family_id,
       refresh_token_hash, rotated_at, revoked_at, expires_at, created_at,
       policy_key, absolute_expires_at, last_activity_at, first_used_at
FROM platform.sessions
WHERE id = $1`,
		sid,
	)
	return scanSession(row)
}

// FindByRefreshTokenHash retrieves a session by hashed refresh token, returning (nil, nil) if not found.
func (r *SessionRepo) FindByRefreshTokenHash(ctx context.Context, hash string) (*authdomain.Session, error) {
	h := strings.TrimSpace(hash)
	if h == "" {
		return nil, nil
	}
	row := r.db.QueryRowContext(ctx, `
SELECT id, user_id, audience, active_organization_id, token_family_id,
       refresh_token_hash, rotated_at, revoked_at, expires_at, created_at,
       policy_key, absolute_expires_at, last_activity_at, first_used_at
FROM platform.sessions
WHERE refresh_token_hash = $1`,
		h,
	)
	return scanSession(row)
}

// Rotate atomically locks the previous session row with SELECT ... FOR UPDATE, checks for refresh
// token reuse, marks the old session rotated, and inserts newSession.
// If the old session was revoked, or rotated longer ago than newSession.RotationGrace, the entire token family is revoked atomically
// and authdomain.ErrRefreshTokenReused is returned.
func (r *SessionRepo) Rotate(ctx context.Context, oldSessionID string, rotatedAt time.Time, newSession authdomain.Session) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin session rotate tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var (
		familyID      string
		policyKey     string
		absoluteAt    time.Time
		lastActivity  time.Time
		refreshExpiry time.Time
		oldRotatedAt  sql.NullTime
		oldRevokedAt  sql.NullTime
	)
	err = tx.QueryRowContext(ctx, `
SELECT token_family_id, rotated_at, revoked_at, policy_key, absolute_expires_at, last_activity_at, expires_at
FROM platform.sessions
WHERE id = $1
FOR UPDATE`,
		oldSessionID,
	).Scan(&familyID, &oldRotatedAt, &oldRevokedAt, &policyKey, &absoluteAt, &lastActivity, &refreshExpiry)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return authdomain.ErrInvalidToken
		}
		return fmt.Errorf("lock session for rotation: %w", err)
	}

	ts := rotatedAt.UTC()
	old := authdomain.Session{}
	if oldRotatedAt.Valid {
		old.RotatedAt = &oldRotatedAt.Time
	}
	if oldRevokedAt.Valid {
		old.RevokedAt = &oldRevokedAt.Time
	}
	lost := false
	if newSession.RecoverLostRefresh && old.RevokedAt == nil && old.Reused(ts, newSession.RotationGrace) {
		// The answer to the earlier refresh may never have reached the phone. If nothing issued after
		// it was ever used, replace those sessions instead of treating the old token as stolen.
		if err := tx.QueryRowContext(ctx, `
SELECT NOT EXISTS (
	SELECT 1 FROM platform.sessions
	WHERE token_family_id = $1 AND id <> $2 AND created_at >= $3
	  AND (first_used_at IS NOT NULL OR rotated_at IS NOT NULL))`,
			familyID, oldSessionID, oldRotatedAt.Time,
		).Scan(&lost); err != nil {
			return fmt.Errorf("check unused successors: %w", err)
		}
		if lost {
			if _, err := tx.ExecContext(ctx, `
UPDATE platform.sessions SET revoked_at = COALESCE(revoked_at, $1)
WHERE token_family_id = $2 AND id <> $3 AND created_at >= $4`,
				ts, familyID, oldSessionID, oldRotatedAt.Time,
			); err != nil {
				return fmt.Errorf("replace unused successors: %w", err)
			}
		}
	}
	if !lost && old.Reused(ts, newSession.RotationGrace) {
		if _, err := tx.ExecContext(ctx, `
UPDATE platform.sessions
SET revoked_at = COALESCE(revoked_at, $1)
WHERE token_family_id = $2`,
			ts,
			familyID,
		); err != nil {
			return fmt.Errorf("revoke reused token family: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit reused token family revocation: %w", err)
		}
		committed = true
		return authdomain.ErrRefreshTokenReused
	}
	if !newSession.AbsoluteExpiresAt.Equal(absoluteAt.UTC()) || newSession.PolicyKey != authdomain.SessionPolicyKey(policyKey) || newSession.TokenFamilyID != familyID {
		return errors.New("rotated session must preserve family deadline and policy")
	}
	// A concurrent qualifying request may have advanced activity after the refresh
	// service loaded the row. Preserve the database's newer timestamp.
	newSession.LastActivityAt = lastActivity.UTC()
	if !ts.Before(absoluteAt.UTC()) {
		return authdomain.ErrSessionAbsoluteExpired
	}
	if !ts.Before(refreshExpiry.UTC()) {
		return authdomain.ErrTokenExpired
	}
	if newSession.PolicyIdleTimeout > 0 && !ts.Before(lastActivity.UTC().Add(newSession.PolicyIdleTimeout)) {
		return authdomain.ErrSessionIdleExpired
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE platform.sessions
SET rotated_at = COALESCE(rotated_at, $1)
WHERE id = $2`,
		ts,
		oldSessionID,
	); err != nil {
		return fmt.Errorf("mark session rotated: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.sessions (
	id, user_id, audience, active_organization_id, token_family_id,
	refresh_token_hash, rotated_at, revoked_at, expires_at, created_at,
	policy_key, absolute_expires_at, last_activity_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		newSession.ID,
		newSession.UserID,
		string(newSession.Audience),
		platformNullIfEmpty(newSession.ActiveOrganizationID),
		newSession.TokenFamilyID,
		newSession.RefreshTokenHash,
		platformNullTime(newSession.RotatedAt),
		platformNullTime(newSession.RevokedAt),
		newSession.ExpiresAt.UTC(),
		newSession.CreatedAt.UTC(),
		string(newSession.PolicyKey),
		newSession.AbsoluteExpiresAt.UTC(),
		newSession.LastActivityAt.UTC(),
	); err != nil {
		return fmt.Errorf("insert rotated session: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit session rotate tx: %w", err)
	}
	committed = true
	return nil
}

// MarkUsed records the first authenticated request of a session.
func (r *SessionRepo) MarkUsed(ctx context.Context, sessionID string, now time.Time) error {
	if _, err := r.db.ExecContext(ctx, `
UPDATE platform.sessions SET first_used_at = $2 WHERE id = $1 AND first_used_at IS NULL`, sessionID, now.UTC()); err != nil {
		return fmt.Errorf("mark session used: %w", err)
	}
	return nil
}

// TouchActivity updates server-observed activity only if the current session is
// still active and was inside the idle window at the time of this request.
func (r *SessionRepo) TouchActivity(ctx context.Context, sessionID string, now time.Time, idleTimeout time.Duration) (bool, error) {
	result, err := r.db.ExecContext(ctx, `
UPDATE platform.sessions
SET last_activity_at = GREATEST(last_activity_at, $2::timestamptz)
WHERE id = $1
  AND rotated_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > $2::timestamptz
  AND absolute_expires_at > $2::timestamptz
  AND last_activity_at > $2::timestamptz - ($3::double precision * INTERVAL '1 second')`,
		sessionID,
		now.UTC(),
		idleTimeout.Seconds(),
	)
	if err != nil {
		return false, fmt.Errorf("touch session activity: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read session activity update result: %w", err)
	}
	return rows == 1, nil
}

// RevokeByID revokes a single session by ID.
func (r *SessionRepo) RevokeByID(ctx context.Context, sessionID string, revokedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE platform.sessions
SET revoked_at = COALESCE(revoked_at, $1)
WHERE id = $2`,
		revokedAt.UTC(),
		sessionID,
	)
	if err != nil {
		return fmt.Errorf("revoke session by id: %w", err)
	}
	return nil
}

// RevokeByTokenFamily revokes every session belonging to a refresh token family.
func (r *SessionRepo) RevokeByTokenFamily(ctx context.Context, familyID string, revokedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE platform.sessions
SET revoked_at = COALESCE(revoked_at, $1)
WHERE token_family_id = $2`,
		revokedAt.UTC(),
		familyID,
	)
	if err != nil {
		return fmt.Errorf("revoke session family: %w", err)
	}
	return nil
}

// RevokeAllByUser revokes all active sessions for a user and stops phone alerts on their devices.
func (r *SessionRepo) RevokeAllByUser(ctx context.Context, userID string, revokedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
WITH alerts_off AS (DELETE FROM platform.push_subscriptions WHERE user_id = $2)
UPDATE platform.sessions
SET revoked_at = COALESCE(revoked_at, $1)
WHERE user_id = $2 AND revoked_at IS NULL`,
		revokedAt.UTC(),
		userID,
	)
	if err != nil {
		return fmt.Errorf("revoke all user sessions: %w", err)
	}
	return nil
}

// RevokeOtherByUser revokes all active sessions for a user except keepSessionID. Phone alerts stop on
// every device, because a device is not tied to a session; the web app turns its own back on.
func (r *SessionRepo) RevokeOtherByUser(ctx context.Context, userID, keepSessionID string, revokedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
WITH alerts_off AS (DELETE FROM platform.push_subscriptions WHERE user_id = $2)
UPDATE platform.sessions
SET revoked_at = COALESCE(revoked_at, $1)
WHERE user_id = $2 AND id <> $3 AND revoked_at IS NULL`,
		revokedAt.UTC(),
		userID,
		keepSessionID,
	)
	if err != nil {
		return fmt.Errorf("revoke other user sessions: %w", err)
	}
	return nil
}

// RevokeByOrganization revokes ONLY active sessions scoped to organizationID,
// preserving unrelated organization sessions for multi-org users.
func (r *SessionRepo) RevokeByOrganization(ctx context.Context, organizationID string, revokedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE platform.sessions
SET revoked_at = COALESCE(revoked_at, $1)
WHERE active_organization_id = $2 AND revoked_at IS NULL`,
		revokedAt.UTC(),
		strings.TrimSpace(organizationID),
	)
	if err != nil {
		return fmt.Errorf("revoke organization sessions: %w", err)
	}
	return nil
}

// RevokeByUserAndOrganization revokes all active sessions for userID scoped to organizationID.
func (r *SessionRepo) RevokeByUserAndOrganization(ctx context.Context, userID, organizationID string, revokedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE platform.sessions
SET revoked_at = COALESCE(revoked_at, $1)
WHERE user_id = $2 AND active_organization_id = $3 AND revoked_at IS NULL`,
		revokedAt.UTC(),
		strings.TrimSpace(userID),
		strings.TrimSpace(organizationID),
	)
	if err != nil {
		return fmt.Errorf("revoke user organization sessions: %w", err)
	}
	return nil
}

func scanSession(row *sql.Row) (*authdomain.Session, error) {
	var (
		s         authdomain.Session
		audience  string
		activeOrg sql.NullString
		rotatedAt sql.NullTime
		revokedAt sql.NullTime
		firstUsed sql.NullTime
		policyKey string
	)
	err := row.Scan(
		&s.ID,
		&s.UserID,
		&audience,
		&activeOrg,
		&s.TokenFamilyID,
		&s.RefreshTokenHash,
		&rotatedAt,
		&revokedAt,
		&s.ExpiresAt,
		&s.CreatedAt,
		&policyKey,
		&s.AbsoluteExpiresAt,
		&s.LastActivityAt,
		&firstUsed,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan session: %w", err)
	}
	s.Audience = authdomain.Audience(audience)
	s.PolicyKey = authdomain.SessionPolicyKey(policyKey)
	if activeOrg.Valid {
		s.ActiveOrganizationID = activeOrg.String
	}
	if firstUsed.Valid {
		t := firstUsed.Time.UTC()
		s.FirstUsedAt = &t
	}
	if rotatedAt.Valid {
		t := rotatedAt.Time.UTC()
		s.RotatedAt = &t
	}
	if revokedAt.Valid {
		t := revokedAt.Time.UTC()
		s.RevokedAt = &t
	}
	return &s, nil
}

// ---------------------------------------------------------------------------
// OrganizationRepo
// ---------------------------------------------------------------------------

// OrganizationRepo implements organizations/application.OrganizationRepository against platform.organizations.
type OrganizationRepo struct {
	db *sql.DB
}

// NewOrganizationRepo constructs a PostgreSQL-backed OrganizationRepo.
func NewOrganizationRepo(db *sql.DB) (*OrganizationRepo, error) {
	if db == nil {
		return nil, errors.New("postgres organization repo requires non-nil *sql.DB")
	}
	return &OrganizationRepo{db: db}, nil
}

const orgSelectColumns = `
	o.id, o.slug, o.schema_name, o.business_name, o.trade_name, o.business_category,
	o.contact_phone, o.contact_email,
	o.status, o.suspended_at, o.suspended_reason, o.archived_at,
	o.provisioning_status, o.schema_version,
	o.country_code, o.currency_code, o.timezone, o.locale,
	o.ref_prefix, o.ref_padding, o.ref_include_year,
	o.primary_color, o.secondary_color, o.accent_color, o.logo_s3_key, o.logo_url, o.branding_version,
	o.created_at, o.updated_at,
	owner_info.owner_user_id, owner_info.owner_email
FROM platform.organizations o
LEFT JOIN LATERAL (
	SELECT u.id AS owner_user_id, u.email AS owner_email
	FROM platform.organization_memberships m
	JOIN platform.users u ON u.id = m.user_id
	WHERE m.organization_id = o.id AND m.role_key = 'OWNER' AND m.status = 'ACTIVE'
	ORDER BY m.created_at ASC
	LIMIT 1
) owner_info ON TRUE`

// Create inserts a new organization into platform.organizations.
func (r *OrganizationRepo) Create(ctx context.Context, org orgdomain.Organization) error {
	category := strings.TrimSpace(org.BusinessCategory)
	if category == "" {
		category = "electronics_appliance_repair"
	}
	refPadding := org.RefPadding
	if refPadding < 4 || refPadding > 10 {
		refPadding = orgdomain.DefaultRefPadding
	}
	locale := strings.TrimSpace(org.Locale)
	if locale == "" {
		locale = orgdomain.DefaultLocale
	}
	timezone := strings.TrimSpace(org.Timezone)
	if timezone == "" {
		timezone = orgdomain.DefaultTimezone
	}
	brandingVersion := org.Branding.BrandingVersion
	if brandingVersion < 1 {
		brandingVersion = 1
	}

	_, err := r.db.ExecContext(ctx, `
INSERT INTO platform.organizations (
	id, slug, schema_name, business_name, business_category,
	status, provisioning_status, schema_version,
	country_code, currency_code, timezone, locale,
	ref_prefix, ref_padding, ref_include_year,
	primary_color, secondary_color, accent_color, logo_s3_key, branding_version,
	created_at, updated_at
) VALUES (
	$1, $2, $3, $4, $5,
	$6, $7, $8,
	$9, $10, $11, $12,
	$13, $14, $15,
	$16, $17, $18, $19, $20,
	$21, $22
)`,
		org.ID,
		strings.ToLower(strings.TrimSpace(org.Slug)),
		strings.TrimSpace(org.SchemaName),
		strings.TrimSpace(org.BusinessName),
		category,
		string(org.Status),
		string(org.ProvisioningStatus),
		org.SchemaVersion,
		strings.ToUpper(strings.TrimSpace(org.CountryCode)),
		strings.ToUpper(strings.TrimSpace(org.CurrencyCode)),
		timezone,
		locale,
		strings.ToUpper(strings.TrimSpace(org.RefPrefix)),
		refPadding,
		org.RefIncludeYear,
		strings.TrimSpace(org.Branding.PrimaryColor),
		strings.TrimSpace(org.Branding.SecondaryColor),
		platformNullIfEmpty(org.Branding.AccentColor),
		platformNullIfEmpty(org.Branding.LogoS3Key),
		brandingVersion,
		org.CreatedAt.UTC(),
		org.UpdatedAt.UTC(),
	)
	if err != nil {
		if platformIsPgCode(err, platformPgCodeUniqueViolation) && strings.Contains(strings.ToLower(err.Error()), "slug") {
			return orgdomain.ErrOrganizationSlugTaken
		}
		return fmt.Errorf("create organization: %w", err)
	}
	return nil
}

// GetByID retrieves an organization by ID, returning (nil, nil) if not found.
func (r *OrganizationRepo) GetByID(ctx context.Context, id string) (*orgdomain.Organization, error) {
	orgID := strings.TrimSpace(id)
	if orgID == "" {
		return nil, nil
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+orgSelectColumns+` WHERE o.id = $1`, orgID)
	org, err := scanOrganization(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get organization by id: %w", err)
	}
	return &org, nil
}

// GetBySlug retrieves an organization by lowercase slug, returning (nil, nil) if not found.
func (r *OrganizationRepo) GetBySlug(ctx context.Context, slug string) (*orgdomain.Organization, error) {
	norm := strings.ToLower(strings.TrimSpace(slug))
	if norm == "" {
		return nil, nil
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+orgSelectColumns+` WHERE LOWER(o.slug) = $1`, norm)
	org, err := scanOrganization(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get organization by slug: %w", err)
	}
	return &org, nil
}

// Update updates mutable organization fields and branding tokens in platform.organizations.
func (r *OrganizationRepo) Update(ctx context.Context, org orgdomain.Organization) error {
	category := strings.TrimSpace(org.BusinessCategory)
	if category == "" {
		category = "electronics_appliance_repair"
	}
	refPadding := org.RefPadding
	if refPadding < 4 || refPadding > 10 {
		refPadding = orgdomain.DefaultRefPadding
	}
	brandingVersion := org.Branding.BrandingVersion
	if brandingVersion < 1 {
		brandingVersion = 1
	}

	res, err := r.db.ExecContext(ctx, `
UPDATE platform.organizations
SET business_name = $1,
    trade_name = $2,
    business_category = $3,
    contact_phone = $4,
    contact_email = $5,
    status = $6,
    suspended_at = $7,
    suspended_reason = $8,
    archived_at = $9,
    provisioning_status = $10,
    schema_version = $11,
    country_code = $12,
    currency_code = $13,
    timezone = $14,
    locale = $15,
    ref_prefix = $16,
    ref_padding = $17,
    ref_include_year = $18,
    primary_color = $19,
    secondary_color = $20,
    accent_color = $21,
    logo_s3_key = $22,
    logo_url = $23,
    branding_version = $24,
    updated_at = $25
WHERE id = $26`,
		strings.TrimSpace(org.BusinessName),
		platformNullIfEmpty(org.TradeName),
		category,
		platformNullIfEmpty(org.ContactPhone),
		platformNullIfEmpty(org.ContactEmail),
		string(org.Status),
		platformNullTime(org.SuspendedAt),
		platformNullIfEmpty(org.SuspendedReason),
		platformNullTime(org.ArchivedAt),
		string(org.ProvisioningStatus),
		org.SchemaVersion,
		strings.ToUpper(strings.TrimSpace(org.CountryCode)),
		strings.ToUpper(strings.TrimSpace(org.CurrencyCode)),
		strings.TrimSpace(org.Timezone),
		strings.TrimSpace(org.Locale),
		strings.ToUpper(strings.TrimSpace(org.RefPrefix)),
		refPadding,
		org.RefIncludeYear,
		strings.TrimSpace(org.Branding.PrimaryColor),
		strings.TrimSpace(org.Branding.SecondaryColor),
		platformNullIfEmpty(org.Branding.AccentColor),
		platformNullIfEmpty(org.Branding.LogoS3Key),
		platformNullIfEmpty(org.Branding.LogoURL),
		brandingVersion,
		org.UpdatedAt.UTC(),
		org.ID,
	)
	if err != nil {
		return fmt.Errorf("update organization: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check updated organization rows: %w", err)
	}
	if affected == 0 {
		return orgdomain.ErrOrganizationNotFound
	}
	return nil
}

// List returns organizations matching optional status, provisioning status, and search filters.
func (r *OrganizationRepo) List(ctx context.Context, filter orgapp.ListFilter) ([]orgdomain.Organization, error) {
	var (
		where []string
		args  []any
	)
	nextArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if filter.Status != "" {
		where = append(where, "o.status = "+nextArg(string(filter.Status)))
	}
	if filter.ProvisioningStatus != "" {
		where = append(where, "o.provisioning_status = "+nextArg(string(filter.ProvisioningStatus)))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		p := nextArg("%" + q + "%")
		where = append(where, fmt.Sprintf("(o.business_name ILIKE %s OR o.slug ILIKE %s OR COALESCE(owner_info.owner_email, '') ILIKE %s)", p, p, p))
	}

	query := `SELECT ` + orgSelectColumns
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY o.created_at DESC, o.id ASC`
	if filter.Limit > 0 {
		query += ` LIMIT ` + nextArg(filter.Limit)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list organizations: %w", err)
	}
	defer rows.Close()

	out := make([]orgdomain.Organization, 0)
	for rows.Next() {
		org, err := scanOrganization(rows)
		if err != nil {
			return nil, fmt.Errorf("scan organization: %w", err)
		}
		out = append(out, org)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organizations: %w", err)
	}
	return out, nil
}

// ListByIDs returns organizations matching the supplied IDs.
func (r *OrganizationRepo) ListByIDs(ctx context.Context, ids []string) ([]orgdomain.Organization, error) {
	if len(ids) == 0 {
		return []orgdomain.Organization{}, nil
	}

	placeholders := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		args = append(args, trimmed)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
	}
	if len(args) == 0 {
		return []orgdomain.Organization{}, nil
	}

	query := `SELECT ` + orgSelectColumns + ` WHERE o.id IN (` + strings.Join(placeholders, ", ") + `) ORDER BY o.created_at DESC, o.id ASC`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list organizations by ids: %w", err)
	}
	defer rows.Close()

	out := make([]orgdomain.Organization, 0, len(args))
	for rows.Next() {
		org, err := scanOrganization(rows)
		if err != nil {
			return nil, fmt.Errorf("scan organization by id: %w", err)
		}
		out = append(out, org)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organizations by ids: %w", err)
	}
	return out, nil
}

type platformRowScanner interface {
	Scan(dest ...any) error
}

func scanOrganization(s platformRowScanner) (orgdomain.Organization, error) {
	var (
		org             orgdomain.Organization
		tradeName       sql.NullString
		contactPhone    sql.NullString
		contactEmail    sql.NullString
		status          string
		suspendedAt     sql.NullTime
		suspendedReason sql.NullString
		archivedAt      sql.NullTime
		provStatus      string
		countryCode     string
		currencyCode    string
		primaryColor    string
		secondaryColor  string
		accentColor     sql.NullString
		logoS3Key       sql.NullString
		logoURL         sql.NullString
		ownerUserID     sql.NullString
		ownerEmail      sql.NullString
	)
	err := s.Scan(
		&org.ID,
		&org.Slug,
		&org.SchemaName,
		&org.BusinessName,
		&tradeName,
		&org.BusinessCategory,
		&contactPhone,
		&contactEmail,
		&status,
		&suspendedAt,
		&suspendedReason,
		&archivedAt,
		&provStatus,
		&org.SchemaVersion,
		&countryCode,
		&currencyCode,
		&org.Timezone,
		&org.Locale,
		&org.RefPrefix,
		&org.RefPadding,
		&org.RefIncludeYear,
		&primaryColor,
		&secondaryColor,
		&accentColor,
		&logoS3Key,
		&logoURL,
		&org.Branding.BrandingVersion,
		&org.CreatedAt,
		&org.UpdatedAt,
		&ownerUserID,
		&ownerEmail,
	)
	if err != nil {
		return orgdomain.Organization{}, err
	}
	if tradeName.Valid {
		org.TradeName = tradeName.String
	}
	if contactPhone.Valid {
		org.ContactPhone = contactPhone.String
	}
	if contactEmail.Valid {
		org.ContactEmail = contactEmail.String
	}
	org.Status = orgdomain.OrganizationStatus(status)
	if suspendedAt.Valid {
		t := suspendedAt.Time.UTC()
		org.SuspendedAt = &t
	}
	if suspendedReason.Valid {
		org.SuspendedReason = suspendedReason.String
	}
	if archivedAt.Valid {
		t := archivedAt.Time.UTC()
		org.ArchivedAt = &t
	}
	org.ProvisioningStatus = orgdomain.ProvisioningStatus(provStatus)
	org.CountryCode = strings.TrimSpace(countryCode)
	org.CurrencyCode = strings.TrimSpace(currencyCode)
	org.Branding.PrimaryColor = strings.TrimSpace(primaryColor)
	org.Branding.SecondaryColor = strings.TrimSpace(secondaryColor)
	if accentColor.Valid {
		org.Branding.AccentColor = strings.TrimSpace(accentColor.String)
	}
	if logoS3Key.Valid {
		org.Branding.LogoS3Key = logoS3Key.String
	}
	if logoURL.Valid {
		org.Branding.LogoURL = logoURL.String
	}
	if ownerUserID.Valid {
		org.OwnerUserID = ownerUserID.String
	}
	if ownerEmail.Valid {
		org.OwnerEmail = ownerEmail.String
	}
	return org, nil
}

// ---------------------------------------------------------------------------
// AuditLogRepo (platform.audit_logs)
// ---------------------------------------------------------------------------

// AuditLogRepo implements organizations/application.AuditLogRepository against platform.audit_logs.
type AuditLogRepo struct {
	db *sql.DB
}

// NewAuditLogRepo constructs a PostgreSQL-backed AuditLogRepo.
func NewAuditLogRepo(db *sql.DB) (*AuditLogRepo, error) {
	if db == nil {
		return nil, errors.New("postgres audit log repo requires non-nil *sql.DB")
	}
	return &AuditLogRepo{db: db}, nil
}

// Record inserts an immutable platform audit log entry into platform.audit_logs.
func (r *AuditLogRepo) Record(ctx context.Context, entry orgdomain.PlatformAuditLog) error {
	id := strings.TrimSpace(entry.ID)
	if id == "" {
		var err error
		id, err = platformNewUUIDv7(time.Now().UTC())
		if err != nil {
			return err
		}
	}
	var beforeBytes, afterBytes any
	if entry.BeforeJSON != nil {
		if b, err := json.Marshal(entry.BeforeJSON); err == nil {
			beforeBytes = string(b)
		}
	}
	if entry.AfterJSON != nil {
		if b, err := json.Marshal(entry.AfterJSON); err == nil {
			afterBytes = string(b)
		}
	}
	result := strings.TrimSpace(entry.Result)
	if result == "" {
		result = "SUCCESS"
	}
	createdAt := entry.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	_, err := r.db.ExecContext(ctx, `
INSERT INTO platform.audit_logs (
	id, actor_user_id, actor_email, actor_audience, action,
	target_organization_id, target_resource_type, target_resource_id,
	reason, before_json, after_json, request_id, result, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11::jsonb, $12, $13, $14)`,
		id,
		nullableUUID(entry.ActorUserID),
		platformNullIfEmpty(entry.ActorEmail),
		platformNullIfEmpty(entry.ActorAudience),
		strings.TrimSpace(entry.Action),
		nullableUUID(entry.TargetOrganizationID),
		platformNullIfEmpty(entry.TargetResourceType),
		platformNullIfEmpty(entry.TargetResourceID),
		platformNullIfEmpty(entry.Reason),
		beforeBytes,
		afterBytes,
		platformNullIfEmpty(entry.RequestID),
		result,
		createdAt.UTC(),
	)
	if err != nil {
		if platformIsPgCode(err, platformPgCodeUndefinedTable) {
			return nil
		}
		return fmt.Errorf("insert platform audit log: %w", err)
	}
	return nil
}

// ListByOrganization returns recent platform audit logs for organizationID in reverse chronological order.
func (r *AuditLogRepo) ListByOrganization(ctx context.Context, organizationID string, limit int) ([]orgdomain.PlatformAuditLog, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id::text, actor_user_id::text, actor_email, actor_audience, action,
       target_organization_id::text, target_resource_type, target_resource_id,
       reason, before_json, after_json, request_id, result, created_at
FROM platform.audit_logs
WHERE target_organization_id = $1
ORDER BY created_at DESC
LIMIT $2`,
		strings.TrimSpace(organizationID),
		limit,
	)
	if err != nil {
		if platformIsPgCode(err, platformPgCodeUndefinedTable) {
			return []orgdomain.PlatformAuditLog{}, nil
		}
		return nil, fmt.Errorf("list platform audit logs: %w", err)
	}
	return scanPlatformAuditLogs(rows)
}

// ListGlobal returns platform audit logs across every organization, newest first.
func (r *AuditLogRepo) ListGlobal(ctx context.Context, f orgdomain.AuditLogFilter) ([]orgdomain.PlatformAuditLog, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	where := []string{"TRUE"}
	args := []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	if v := strings.TrimSpace(f.Action); v != "" {
		add("a.action = ?", v)
	}
	if v := strings.TrimSpace(f.ActorEmail); v != "" {
		add(`COALESCE(a.actor_email, u.email) ILIKE ? ESCAPE '\'`, "%"+escapeLike(strings.ToLower(v))+"%")
	}
	if v := strings.TrimSpace(f.OrganizationID); v != "" {
		add("a.target_organization_id = ?::uuid", v)
	}
	if v := strings.TrimSpace(f.ResourceID); v != "" {
		add("a.target_resource_id = ?", v)
	}
	if v := strings.TrimSpace(f.Result); v != "" {
		add("a.result = ?", v)
	}
	if !f.From.IsZero() {
		add("a.created_at >= ?", f.From.UTC())
	}
	if !f.To.IsZero() {
		add("a.created_at < ?", f.To.UTC())
	}
	if !f.BeforeCreatedAt.IsZero() && f.BeforeID != "" {
		args = append(args, f.BeforeCreatedAt.UTC(), f.BeforeID)
		where = append(where, fmt.Sprintf("(a.created_at, a.id) < ($%d, $%d::uuid)", len(args)-1, len(args)))
	}
	args = append(args, f.Limit)
	rows, err := r.db.QueryContext(ctx, `
SELECT a.id::text, a.actor_user_id::text, COALESCE(a.actor_email, u.email), a.actor_audience, a.action,
       a.target_organization_id::text, a.target_resource_type, a.target_resource_id,
       a.reason, a.before_json, a.after_json, a.request_id, a.result, a.created_at
FROM platform.audit_logs a
LEFT JOIN platform.users u ON u.id = a.actor_user_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY a.created_at DESC, a.id DESC
LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("list global audit logs: %w", err)
	}
	return scanPlatformAuditLogs(rows)
}

// ListActions returns the distinct audit actions recorded so far (for filter menus).
func (r *AuditLogRepo) ListActions(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT action FROM platform.audit_logs ORDER BY action LIMIT 500`)
	if err != nil {
		return nil, fmt.Errorf("list audit actions: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func scanPlatformAuditLogs(rows *sql.Rows) ([]orgdomain.PlatformAuditLog, error) {
	defer rows.Close()

	out := make([]orgdomain.PlatformAuditLog, 0)
	for rows.Next() {
		var (
			a             orgdomain.PlatformAuditLog
			actorUserID   sql.NullString
			actorEmail    sql.NullString
			actorAudience sql.NullString
			targetOrgID   sql.NullString
			resourceType  sql.NullString
			resourceID    sql.NullString
			reason        sql.NullString
			beforeRaw     []byte
			afterRaw      []byte
			requestID     sql.NullString
		)
		if err := rows.Scan(
			&a.ID,
			&actorUserID,
			&actorEmail,
			&actorAudience,
			&a.Action,
			&targetOrgID,
			&resourceType,
			&resourceID,
			&reason,
			&beforeRaw,
			&afterRaw,
			&requestID,
			&a.Result,
			&a.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan platform audit log: %w", err)
		}
		if actorUserID.Valid {
			a.ActorUserID = actorUserID.String
		}
		if actorEmail.Valid {
			a.ActorEmail = actorEmail.String
		}
		if actorAudience.Valid {
			a.ActorAudience = actorAudience.String
		}
		if targetOrgID.Valid {
			a.TargetOrganizationID = targetOrgID.String
		}
		if resourceType.Valid {
			a.TargetResourceType = resourceType.String
		}
		if resourceID.Valid {
			a.TargetResourceID = resourceID.String
		}
		if reason.Valid {
			a.Reason = reason.String
		}
		if requestID.Valid {
			a.RequestID = requestID.String
		}
		if len(beforeRaw) > 0 {
			_ = json.Unmarshal(beforeRaw, &a.BeforeJSON)
		}
		if len(afterRaw) > 0 {
			_ = json.Unmarshal(afterRaw, &a.AfterJSON)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate platform audit logs: %w", err)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// TenantProvisionerAdapter
// ---------------------------------------------------------------------------

// TenantProvisionerAdapter adapts *tenant.Provisioner to organizations/application.TenantProvisioningPort
// so organization onboarding provisions real PostgreSQL tenant_<hex> schemas.
type TenantProvisionerAdapter struct {
	provisioner *tenant.Provisioner
}

// NewTenantProvisionerAdapter constructs a TenantProvisionerAdapter backed by *sql.DB
// and embedded tenant migrations.
func NewTenantProvisionerAdapter(db *sql.DB, cfg tenant.ProvisionerConfig) (*TenantProvisionerAdapter, error) {
	starter, err := tenant.NewSQLTxStarter(db)
	if err != nil {
		return nil, fmt.Errorf("initialize tenant provisioner tx starter: %w", err)
	}
	if cfg.TenantMigrations == nil {
		migs, err := migrations.Tenant()
		if err != nil {
			return nil, fmt.Errorf("load embedded tenant migrations: %w", err)
		}
		cfg.TenantMigrations = migs
	}
	prov, err := tenant.NewProvisioner(starter, cfg)
	if err != nil {
		return nil, fmt.Errorf("initialize tenant provisioner: %w", err)
	}
	return &TenantProvisionerAdapter{provisioner: prov}, nil
}

// NewTenantProvisionerAdapterFromProvisioner wraps an existing *tenant.Provisioner.
func NewTenantProvisionerAdapterFromProvisioner(provisioner *tenant.Provisioner) (*TenantProvisionerAdapter, error) {
	if provisioner == nil {
		return nil, errors.New("tenant provisioner must not be nil")
	}
	return &TenantProvisionerAdapter{provisioner: provisioner}, nil
}

// Provision executes automated PostgreSQL tenant schema provisioning for an organization.
func (a *TenantProvisionerAdapter) Provision(ctx context.Context, req orgapp.ProvisionInput) (orgapp.ProvisionOutput, error) {
	res, err := a.provisioner.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: req.OrganizationID,
		SchemaName:     req.SchemaName,
	})
	if err != nil {
		return orgapp.ProvisionOutput{}, err
	}
	return orgapp.ProvisionOutput{
		RunID:          res.RunID,
		SchemaName:     res.SchemaName,
		AppliedVersion: res.AppliedVersion,
		Status:         res.Status,
	}, nil
}

// ---------------------------------------------------------------------------
// SubscriptionRepo
// ---------------------------------------------------------------------------

// SubscriptionRepo implements subscriptions/application.SubscriptionRepository against
// platform.subscription_agreements.
type SubscriptionRepo struct {
	db *sql.DB
}

// NewSubscriptionRepo constructs a PostgreSQL-backed SubscriptionRepo.
func NewSubscriptionRepo(db *sql.DB) (*SubscriptionRepo, error) {
	if db == nil {
		return nil, errors.New("postgres subscription repo requires non-nil *sql.DB")
	}
	return &SubscriptionRepo{db: db}, nil
}

// Create inserts an immutable agreement snapshot with a database-assigned version.
// The organization row lock serializes concurrent agreement creation.
func (r *SubscriptionRepo) Create(ctx context.Context, agreement subdomain.SubscriptionAgreement) (subdomain.SubscriptionAgreement, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("begin subscription agreement transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if agreement.IdempotencyKey != "" {
		if existing, err := scanSubscriptionAgreement(tx.QueryRowContext(ctx, subscriptionAgreementSelect+` WHERE idempotency_key = $1`, agreement.IdempotencyKey)); err == nil {
			return existing, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return subdomain.SubscriptionAgreement{}, fmt.Errorf("check agreement idempotency: %w", err)
		}
	}
	var lockedOrg string
	if err := tx.QueryRowContext(ctx, `SELECT id::text FROM platform.organizations WHERE id = $1 FOR UPDATE`, agreement.OrganizationID).Scan(&lockedOrg); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return subdomain.SubscriptionAgreement{}, orgdomain.ErrOrganizationNotFound
		}
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("lock subscription organization: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM platform.subscription_agreements WHERE organization_id = $1`, agreement.OrganizationID).Scan(&agreement.Version); err != nil {
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("assign agreement version: %w", err)
	}
	if agreement.Version < 1 {
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("invalid agreement version")
	}
	var periodEnd sql.NullTime
	if !agreement.CurrentPeriodEnd.IsZero() {
		periodEnd = sql.NullTime{Time: agreement.CurrentPeriodEnd.UTC(), Valid: true}
	}

	featureFlags, err := json.Marshal(agreement.FeatureFlags)
	if err != nil {
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("encode subscription feature flags: %w", err)
	}
	enabledModules, err := json.Marshal(agreement.EnabledModules)
	if err != nil {
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("encode subscription modules: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO platform.subscription_agreements (
	id, organization_id, version, status,
	recurring_price_minor, setup_fee_minor, currency_code, billing_interval,
	max_staff_users, max_branches, max_storage_mb, max_whatsapp_messages_monthly,
	effective_from, current_period_end, internal_notes, plan_name, enabled_modules,
	feature_flags, grace_period_days, custom_terms, created_by, idempotency_key, created_at
) VALUES (
	$1, $2, $3, $4,
	$5, $6, $7, $8,
	$9, $10, $11, $12,
	$13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23
)`,
		agreement.ID,
		agreement.OrganizationID,
		agreement.Version,
		string(agreement.Status),
		agreement.RecurringPriceMinor,
		agreement.SetupFeeMinor,
		strings.ToUpper(strings.TrimSpace(agreement.CurrencyCode)),
		string(agreement.BillingInterval),
		agreement.MaxStaffUsers,
		agreement.MaxBranches,
		agreement.MaxStorageMB,
		agreement.MaxWhatsAppMessagesMonthly,
		agreement.EffectiveFrom.UTC(),
		periodEnd,
		platformNullIfEmpty(agreement.InternalNotes),
		agreement.PlanName,
		// Sent as text: the pool's simple protocol would encode []byte as bytea, which jsonb rejects.
		string(enabledModules),
		string(featureFlags),
		agreement.GracePeriodDays,
		platformNullIfEmpty(agreement.CustomTerms),
		platformNullIfEmpty(agreement.CreatedBy),
		platformNullIfEmpty(agreement.IdempotencyKey),
		agreement.CreatedAt.UTC(),
	)
	if err != nil {
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("create subscription agreement: %w", err)
	}
	if agreement.CreatedBy != "" {
		auditID, idErr := platformNewUUIDv7(time.Now().UTC())
		if idErr != nil {
			return subdomain.SubscriptionAgreement{}, idErr
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO platform.audit_logs (id, actor_user_id, actor_audience, action, target_organization_id, target_resource_type, target_resource_id, after_json, result) VALUES ($1, $2, 'platform_admin', 'subscription.agreement.created', $3, 'subscription_agreement', $4, $5::jsonb, 'SUCCESS')`, auditID, agreement.CreatedBy, agreement.OrganizationID, agreement.ID, fmt.Sprintf(`{"version":%d,"currency":"%s","recurring_price_minor":%d}`, agreement.Version, agreement.CurrencyCode, agreement.RecurringPriceMinor)); err != nil {
			return subdomain.SubscriptionAgreement{}, fmt.Errorf("audit subscription agreement: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return subdomain.SubscriptionAgreement{}, fmt.Errorf("commit subscription agreement: %w", err)
	}
	return agreement, nil
}

const subscriptionAgreementSelect = `SELECT id, organization_id, version, status,
       recurring_price_minor, setup_fee_minor, currency_code, billing_interval,
       max_staff_users, max_branches, max_storage_mb, max_whatsapp_messages_monthly,
       effective_from, current_period_end, internal_notes, created_at,
       plan_name, enabled_modules, feature_flags, grace_period_days, custom_terms,
       COALESCE(created_by::text, ''), COALESCE(idempotency_key, '')
FROM platform.subscription_agreements`

// GetLatestByOrganization returns the highest-version agreement for an organization, or (nil, nil) if none exists.
func (r *SubscriptionRepo) GetLatestByOrganization(ctx context.Context, organizationID string) (*subdomain.SubscriptionAgreement, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return nil, nil
	}

	row := r.db.QueryRowContext(ctx, subscriptionAgreementSelect+`
WHERE organization_id = $1
ORDER BY version DESC
LIMIT 1`,
		orgID,
	)
	ag, err := scanSubscriptionAgreement(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get latest subscription agreement: %w", err)
	}
	return &ag, nil
}

// ListByOrganization returns all versioned agreements for an organization ordered by version DESC.
func (r *SubscriptionRepo) ListByOrganization(ctx context.Context, organizationID string) ([]subdomain.SubscriptionAgreement, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return []subdomain.SubscriptionAgreement{}, nil
	}

	rows, err := r.db.QueryContext(ctx, subscriptionAgreementSelect+`
WHERE organization_id = $1
ORDER BY version DESC`,
		orgID,
	)
	if err != nil {
		return nil, fmt.Errorf("list subscription agreements: %w", err)
	}
	defer rows.Close()

	out := make([]subdomain.SubscriptionAgreement, 0)
	for rows.Next() {
		ag, err := scanSubscriptionAgreement(rows)
		if err != nil {
			return nil, fmt.Errorf("scan subscription agreement: %w", err)
		}
		out = append(out, ag)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate subscription agreements: %w", err)
	}
	return out, nil
}

func scanSubscriptionAgreement(s platformRowScanner) (subdomain.SubscriptionAgreement, error) {
	var (
		ag             subdomain.SubscriptionAgreement
		status         string
		currencyCode   string
		interval       string
		periodEnd      sql.NullTime
		internalNotes  sql.NullString
		planName       sql.NullString
		enabledModules []byte
		featureFlags   []byte
		graceDays      int
		customTerms    sql.NullString
		createdBy      string
		idempotencyKey string
	)
	err := s.Scan(
		&ag.ID,
		&ag.OrganizationID,
		&ag.Version,
		&status,
		&ag.RecurringPriceMinor,
		&ag.SetupFeeMinor,
		&currencyCode,
		&interval,
		&ag.MaxStaffUsers,
		&ag.MaxBranches,
		&ag.MaxStorageMB,
		&ag.MaxWhatsAppMessagesMonthly,
		&ag.EffectiveFrom,
		&periodEnd,
		&internalNotes,
		&ag.CreatedAt,
		&planName,
		&enabledModules,
		&featureFlags,
		&graceDays,
		&customTerms,
		&createdBy,
		&idempotencyKey,
	)
	if err != nil {
		return subdomain.SubscriptionAgreement{}, err
	}
	ag.Status = subdomain.SubscriptionStatus(status)
	ag.CurrencyCode = strings.TrimSpace(currencyCode)
	ag.BillingInterval = subdomain.BillingInterval(interval)
	ag.PlanName = planName.String
	if len(enabledModules) > 0 {
		_ = json.Unmarshal(enabledModules, &ag.EnabledModules)
	}
	if len(featureFlags) > 0 {
		_ = json.Unmarshal(featureFlags, &ag.FeatureFlags)
	}
	if ag.EnabledModules == nil {
		ag.EnabledModules = []string{}
	}
	if ag.FeatureFlags == nil {
		ag.FeatureFlags = map[string]bool{}
	}
	ag.GracePeriodDays = graceDays
	ag.CustomTerms = customTerms.String
	ag.CreatedBy = createdBy
	ag.IdempotencyKey = idempotencyKey
	if periodEnd.Valid {
		ag.CurrentPeriodEnd = periodEnd.Time.UTC()
	}
	if internalNotes.Valid {
		ag.InternalNotes = internalNotes.String
	}
	return ag, nil
}

// ---------------------------------------------------------------------------
// ProductTourRepo
// ---------------------------------------------------------------------------

// ProductTourRepo implements producttour/application.Repository.
// Super Admin progress (organizationID == "") is stored in platform.admin_product_tour_progress.
// Tenant user progress (organizationID != "") is stored in product_tour_progress inside
// tenant.WithTenantTx (SET LOCAL search_path TO "<schema>", pg_catalog).
type ProductTourRepo struct {
	db       *sql.DB
	starter  tenant.TxStarter
	resolver *SchemaResolver
}

// NewProductTourRepo constructs a PostgreSQL-backed ProductTourRepo.
// If starter or resolver is nil, they are initialized from db automatically.
func NewProductTourRepo(db *sql.DB, starter tenant.TxStarter, resolver *SchemaResolver) (*ProductTourRepo, error) {
	if db == nil {
		return nil, errors.New("postgres product tour repo requires non-nil *sql.DB")
	}
	if starter == nil {
		var err error
		starter, err = tenant.NewSQLTxStarter(db)
		if err != nil {
			return nil, fmt.Errorf("init product tour tx starter: %w", err)
		}
	}
	if resolver == nil {
		var err error
		resolver, err = NewSchemaResolver(db)
		if err != nil {
			return nil, fmt.Errorf("init product tour schema resolver: %w", err)
		}
	}
	return &ProductTourRepo{
		db:       db,
		starter:  starter,
		resolver: resolver,
	}, nil
}

// ListByUser returns all Product Tour progress records for a user, optionally filtered by appID.
func (r *ProductTourRepo) ListByUser(ctx context.Context, orgID, userID, appID string) ([]tourdomain.TourProgress, error) {
	orgID = strings.TrimSpace(orgID)
	userID = strings.TrimSpace(userID)
	appID = strings.TrimSpace(appID)

	if orgID == "" {
		return r.listPlatformProgress(ctx, userID, appID)
	}

	tCtx, err := r.withTenantCtx(ctx, orgID)
	if err != nil {
		return nil, err
	}

	out := make([]tourdomain.TourProgress, 0)
	err = tenant.WithTenantTx(tCtx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
		var (
			rows tenant.Rows
			qErr error
		)
		if appID != "" {
			rows, qErr = tx.Query(ctx, `
SELECT user_id, app_id, tour_id, tour_version, status,
       last_completed_step_id, started_at, completed_at, skipped_at, updated_at
FROM product_tour_progress
WHERE user_id = $1 AND app_id = $2
ORDER BY updated_at DESC`,
				userID, appID,
			)
		} else {
			rows, qErr = tx.Query(ctx, `
SELECT user_id, app_id, tour_id, tour_version, status,
       last_completed_step_id, started_at, completed_at, skipped_at, updated_at
FROM product_tour_progress
WHERE user_id = $1
ORDER BY updated_at DESC`,
				userID,
			)
		}
		if qErr != nil {
			return fmt.Errorf("list tenant product tour progress: %w", qErr)
		}
		defer rows.Close()

		for rows.Next() {
			p, err := scanTourProgress(rows, orgID)
			if err != nil {
				return fmt.Errorf("scan tenant product tour progress: %w", err)
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// FindOne retrieves a single Product Tour progress record, returning (nil, nil) if not found.
func (r *ProductTourRepo) FindOne(ctx context.Context, orgID, userID, appID, tourID string, version int) (*tourdomain.TourProgress, error) {
	orgID = strings.TrimSpace(orgID)
	userID = strings.TrimSpace(userID)
	appID = strings.TrimSpace(appID)
	tourID = strings.TrimSpace(tourID)

	if orgID == "" {
		row := r.db.QueryRowContext(ctx, `
SELECT user_id, app_id, tour_id, tour_version, status,
       last_completed_step_id, started_at, completed_at, skipped_at, updated_at
FROM platform.admin_product_tour_progress
WHERE user_id = $1 AND app_id = $2 AND tour_id = $3 AND tour_version = $4`,
			userID, appID, tourID, version,
		)
		p, err := scanTourProgress(row, "")
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil
			}
			return nil, fmt.Errorf("find platform product tour progress: %w", err)
		}
		return &p, nil
	}

	tCtx, err := r.withTenantCtx(ctx, orgID)
	if err != nil {
		return nil, err
	}

	var found *tourdomain.TourProgress
	err = tenant.WithTenantTx(tCtx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
		row := tx.QueryRow(ctx, `
SELECT user_id, app_id, tour_id, tour_version, status,
       last_completed_step_id, started_at, completed_at, skipped_at, updated_at
FROM product_tour_progress
WHERE user_id = $1 AND app_id = $2 AND tour_id = $3 AND tour_version = $4`,
			userID, appID, tourID, version,
		)
		p, err := scanTourProgress(row, orgID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("find tenant product tour progress: %w", err)
		}
		found = &p
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

// Save upserts a Product Tour progress record idempotently into either platform.admin_product_tour_progress
// (Super Admin) or the tenant's product_tour_progress table inside tenant.WithTenantTx.
func (r *ProductTourRepo) Save(ctx context.Context, progress tourdomain.TourProgress) error {
	orgID := strings.TrimSpace(progress.OrganizationID)
	id, err := platformNewUUIDv7(time.Now().UTC())
	if err != nil {
		return err
	}

	if orgID == "" {
		_, err := r.db.ExecContext(ctx, `
INSERT INTO platform.admin_product_tour_progress (
	id, user_id, app_id, tour_id, tour_version, status,
	last_completed_step_id, started_at, completed_at, skipped_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (user_id, app_id, tour_id, tour_version) DO UPDATE SET
	status = EXCLUDED.status,
	last_completed_step_id = EXCLUDED.last_completed_step_id,
	started_at = EXCLUDED.started_at,
	completed_at = EXCLUDED.completed_at,
	skipped_at = EXCLUDED.skipped_at,
	updated_at = EXCLUDED.updated_at`,
			id,
			progress.UserID,
			progress.AppID,
			progress.TourID,
			progress.TourVersion,
			string(progress.Status),
			platformNullIfEmpty(progress.LastCompletedStepID),
			platformNullTime(progress.StartedAt),
			platformNullTime(progress.CompletedAt),
			platformNullTime(progress.SkippedAt),
			progress.UpdatedAt.UTC(),
		)
		if err != nil {
			return fmt.Errorf("save platform product tour progress: %w", err)
		}
		return nil
	}

	tCtx, err := r.withTenantCtx(ctx, orgID)
	if err != nil {
		return err
	}

	return tenant.WithTenantTx(tCtx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
INSERT INTO product_tour_progress (
	id, user_id, app_id, tour_id, tour_version, status,
	last_completed_step_id, started_at, completed_at, skipped_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (user_id, app_id, tour_id, tour_version) DO UPDATE SET
	status = EXCLUDED.status,
	last_completed_step_id = EXCLUDED.last_completed_step_id,
	started_at = EXCLUDED.started_at,
	completed_at = EXCLUDED.completed_at,
	skipped_at = EXCLUDED.skipped_at,
	updated_at = EXCLUDED.updated_at`,
			id,
			progress.UserID,
			progress.AppID,
			progress.TourID,
			progress.TourVersion,
			string(progress.Status),
			platformNullIfEmpty(progress.LastCompletedStepID),
			platformNullTime(progress.StartedAt),
			platformNullTime(progress.CompletedAt),
			platformNullTime(progress.SkippedAt),
			progress.UpdatedAt.UTC(),
		); err != nil {
			return fmt.Errorf("save tenant product tour progress: %w", err)
		}
		return nil
	})
}

func (r *ProductTourRepo) listPlatformProgress(ctx context.Context, userID, appID string) ([]tourdomain.TourProgress, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if appID != "" {
		rows, err = r.db.QueryContext(ctx, `
SELECT user_id, app_id, tour_id, tour_version, status,
       last_completed_step_id, started_at, completed_at, skipped_at, updated_at
FROM platform.admin_product_tour_progress
WHERE user_id = $1 AND app_id = $2
ORDER BY updated_at DESC`,
			userID, appID,
		)
	} else {
		rows, err = r.db.QueryContext(ctx, `
SELECT user_id, app_id, tour_id, tour_version, status,
       last_completed_step_id, started_at, completed_at, skipped_at, updated_at
FROM platform.admin_product_tour_progress
WHERE user_id = $1
ORDER BY updated_at DESC`,
			userID,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("list platform product tour progress: %w", err)
	}
	defer rows.Close()

	out := make([]tourdomain.TourProgress, 0)
	for rows.Next() {
		p, err := scanTourProgress(rows, "")
		if err != nil {
			return nil, fmt.Errorf("scan platform product tour progress: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate platform product tour progress: %w", err)
	}
	return out, nil
}

func (r *ProductTourRepo) withTenantCtx(ctx context.Context, orgID string) (context.Context, error) {
	if info, err := tenant.FromContext(ctx); err == nil && info.OrganizationID == orgID {
		return ctx, nil
	}
	schema, err := r.resolver.ResolveSchema(ctx, orgID)
	if err != nil {
		return nil, err
	}
	return tenant.WithInfo(ctx, tenant.Info{
		OrganizationID: orgID,
		SchemaName:     schema,
	})
}

func scanTourProgress(s platformRowScanner, orgID string) (tourdomain.TourProgress, error) {
	var (
		p           tourdomain.TourProgress
		status      string
		lastStep    sql.NullString
		startedAt   sql.NullTime
		completedAt sql.NullTime
		skippedAt   sql.NullTime
	)
	err := s.Scan(
		&p.UserID,
		&p.AppID,
		&p.TourID,
		&p.TourVersion,
		&status,
		&lastStep,
		&startedAt,
		&completedAt,
		&skippedAt,
		&p.UpdatedAt,
	)
	if err != nil {
		return tourdomain.TourProgress{}, err
	}
	p.OrganizationID = orgID
	p.Status = tourdomain.Status(status)
	if lastStep.Valid {
		p.LastCompletedStepID = lastStep.String
	}
	if startedAt.Valid {
		t := startedAt.Time.UTC()
		p.StartedAt = &t
	}
	if completedAt.Valid {
		t := completedAt.Time.UTC()
		p.CompletedAt = &t
	}
	if skippedAt.Valid {
		t := skippedAt.Time.UTC()
		p.SkippedAt = &t
	}
	return p, nil
}

// ---------------------------------------------------------------------------
// PasswordResetTokenRepo
// ---------------------------------------------------------------------------

// PasswordResetTokenRepo implements auth/application.PasswordResetTokenRepository
// against platform.password_reset_tokens.
type PasswordResetTokenRepo struct {
	db *sql.DB
}

// NewPasswordResetTokenRepo constructs a PostgreSQL-backed PasswordResetTokenRepo.
func NewPasswordResetTokenRepo(db *sql.DB) (*PasswordResetTokenRepo, error) {
	if db == nil {
		return nil, errors.New("postgres password reset token repo requires non-nil *sql.DB")
	}
	return &PasswordResetTokenRepo{db: db}, nil
}

// CreateAndSupersede atomically supersedes prior unused reset tokens for (user_id, audience)
// and inserts the new hashed token.
func (r *PasswordResetTokenRepo) CreateAndSupersede(ctx context.Context, token authdomain.PasswordResetToken, supersededAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin password reset token tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	ts := supersededAt.UTC()
	if _, err := tx.ExecContext(ctx, `
UPDATE platform.password_reset_tokens
SET superseded_at = $3
WHERE user_id = $1
  AND audience = $2
  AND consumed_at IS NULL
  AND superseded_at IS NULL`,
		strings.TrimSpace(token.UserID),
		string(token.Audience),
		ts,
	); err != nil {
		return fmt.Errorf("supersede prior password reset tokens: %w", err)
	}

	createdAt := token.CreatedAt
	if createdAt.IsZero() {
		createdAt = ts
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.password_reset_tokens (
	id, user_id, audience, token_hash, expires_at, requested_ip, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		strings.TrimSpace(token.ID),
		strings.TrimSpace(token.UserID),
		string(token.Audience),
		token.TokenHash,
		token.ExpiresAt.UTC(),
		platformNullIfEmpty(token.RequestedIP),
		createdAt.UTC(),
	); err != nil {
		return fmt.Errorf("insert password reset token: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit password reset token tx: %w", err)
	}
	committed = true
	return nil
}

// ConsumeValid atomically marks a valid unconsumed, unsuperseded, unexpired token as consumed.
func (r *PasswordResetTokenRepo) ConsumeValid(ctx context.Context, tokenHash string, audience authdomain.Audience, now time.Time) (*authdomain.PasswordResetToken, error) {
	var (
		tok          authdomain.PasswordResetToken
		aud          string
		consumedAt   sql.NullTime
		supersededAt sql.NullTime
		reqIP        sql.NullString
	)
	err := r.db.QueryRowContext(ctx, `
UPDATE platform.password_reset_tokens
SET consumed_at = $3
WHERE token_hash = $1
  AND audience = $2
  AND consumed_at IS NULL
  AND superseded_at IS NULL
  AND expires_at > $3
RETURNING id::text, user_id::text, audience, token_hash, expires_at, consumed_at, superseded_at, requested_ip, created_at`,
		tokenHash,
		string(audience),
		now.UTC(),
	).Scan(
		&tok.ID,
		&tok.UserID,
		&aud,
		&tok.TokenHash,
		&tok.ExpiresAt,
		&consumedAt,
		&supersededAt,
		&reqIP,
		&tok.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("consume password reset token: %w", err)
	}
	tok.Audience = authdomain.Audience(aud)
	if consumedAt.Valid {
		t := consumedAt.Time.UTC()
		tok.ConsumedAt = &t
	}
	if supersededAt.Valid {
		t := supersededAt.Time.UTC()
		tok.SupersededAt = &t
	}
	if reqIP.Valid {
		tok.RequestedIP = reqIP.String
	}
	return &tok, nil
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func platformNullIfEmpty(s string) sql.NullString {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: trimmed, Valid: true}
}

func platformNullTime(t *time.Time) sql.NullTime {
	if t == nil || t.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: t.UTC(), Valid: true}
}

func platformIsPgCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == code
	}
	return false
}

// platformNewUUIDv7 generates an RFC 9562 UUIDv7 using the supplied timestamp and crypto/rand.
func platformNewUUIDv7(now time.Time) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuidv7 entropy: %w", err)
	}
	ms := uint64(now.UTC().UnixMilli())
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(b[0:6], ts[2:8])
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
