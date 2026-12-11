package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	authapp "github.com/tevvit/tevvit-backend/internal/modules/auth/application"
	authdomain "github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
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
	_ authapp.UserRepository        = (*UserRepo)(nil)
	_ orgapp.OwnerProvisioner       = (*UserRepo)(nil)
	_ orgapp.MembershipDirectory    = (*MembershipDirectory)(nil)
	_ authapp.SessionRepository     = (*SessionRepo)(nil)
	_ orgapp.OrganizationRepository = (*OrganizationRepo)(nil)
	_ orgapp.TenantProvisioningPort = (*TenantProvisionerAdapter)(nil)
	_ subapp.SubscriptionRepository = (*SubscriptionRepo)(nil)
	_ producttourapp.Repository     = (*ProductTourRepo)(nil)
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

// WithPlatformAdminEmails registers emails recognized as platform administrators when
// platform.platform_admins is not present in the database schema.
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

// UserRepo implements auth/application.UserRepository and organizations/application.OwnerProvisioner
// against platform.users and platform.organization_memberships.
type UserRepo struct {
	db                  *sql.DB
	mu                  sync.RWMutex
	platformAdminEmails map[string]bool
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

	_, err := r.db.ExecContext(ctx, `
INSERT INTO platform.users (
	id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (email) DO UPDATE SET
	password_hash = EXCLUDED.password_hash,
	full_name = EXCLUDED.full_name,
	phone_e164 = EXCLUDED.phone_e164,
	is_active = EXCLUDED.is_active,
	mfa_enabled = EXCLUDED.mfa_enabled,
	updated_at = EXCLUDED.updated_at`,
		id,
		email,
		user.PasswordHash,
		strings.TrimSpace(user.FullName),
		platformNullIfEmpty(user.PhoneE164),
		user.IsActive,
		user.MFAEnabled,
		createdAt.UTC(),
		updatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("create platform user: %w", err)
	}

	if user.IsPlatformAdmin {
		r.mu.Lock()
		r.platformAdminEmails[email] = true
		r.mu.Unlock()

		_, adminErr := r.db.ExecContext(ctx, `
INSERT INTO platform.platform_admins (user_id, platform_role, is_active)
VALUES ($1, 'SUPER_ADMIN', TRUE)
ON CONFLICT (user_id) DO UPDATE SET is_active = TRUE`,
			id,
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
		u     authdomain.User
		phone sql.NullString
	)
	err := r.db.QueryRowContext(ctx, `
SELECT id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled, created_at, updated_at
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
		u     authdomain.User
		phone sql.NullString
	)
	err := r.db.QueryRowContext(ctx, `
SELECT id, email, password_hash, full_name, phone_e164, is_active, mfa_enabled, created_at, updated_at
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
	isAdmin, err := r.isPlatformAdmin(ctx, u.ID, u.Email)
	if err != nil {
		return nil, err
	}
	u.IsPlatformAdmin = isAdmin
	return &u, nil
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

func (r *UserRepo) isPlatformAdmin(ctx context.Context, userID, email string) (bool, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	r.mu.RLock()
	configured := r.platformAdminEmails[norm]
	r.mu.RUnlock()
	if configured {
		return true, nil
	}

	var exists bool
	err := r.db.QueryRowContext(ctx, `
SELECT EXISTS (
	SELECT 1 FROM platform.platform_admins
	WHERE user_id = $1 AND is_active = TRUE
)`,
		userID,
	).Scan(&exists)
	if err != nil {
		if platformIsPgCode(err, platformPgCodeUndefinedTable) {
			return false, nil
		}
		return false, fmt.Errorf("check platform admin status: %w", err)
	}
	return exists, nil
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
	refresh_token_hash, rotated_at, revoked_at, expires_at, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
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
       refresh_token_hash, rotated_at, revoked_at, expires_at, created_at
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
       refresh_token_hash, rotated_at, revoked_at, expires_at, created_at
FROM platform.sessions
WHERE refresh_token_hash = $1`,
		h,
	)
	return scanSession(row)
}

// Rotate atomically locks the previous session row with SELECT ... FOR UPDATE, checks for refresh
// token reuse, marks the old session rotated, and inserts newSession.
// If the old session was already rotated or revoked, the entire token family is revoked atomically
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
		familyID     string
		oldRotatedAt sql.NullTime
		oldRevokedAt sql.NullTime
	)
	err = tx.QueryRowContext(ctx, `
SELECT token_family_id, rotated_at, revoked_at
FROM platform.sessions
WHERE id = $1
FOR UPDATE`,
		oldSessionID,
	).Scan(&familyID, &oldRotatedAt, &oldRevokedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return authdomain.ErrInvalidToken
		}
		return fmt.Errorf("lock session for rotation: %w", err)
	}

	ts := rotatedAt.UTC()
	if oldRotatedAt.Valid || oldRevokedAt.Valid {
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

	if _, err := tx.ExecContext(ctx, `
UPDATE platform.sessions
SET rotated_at = $1
WHERE id = $2`,
		ts,
		oldSessionID,
	); err != nil {
		return fmt.Errorf("mark session rotated: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
INSERT INTO platform.sessions (
	id, user_id, audience, active_organization_id, token_family_id,
	refresh_token_hash, rotated_at, revoked_at, expires_at, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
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
	); err != nil {
		return fmt.Errorf("insert rotated session: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit session rotate tx: %w", err)
	}
	committed = true
	return nil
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

// RevokeAllByUser revokes all active sessions for a user.
func (r *SessionRepo) RevokeAllByUser(ctx context.Context, userID string, revokedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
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

func scanSession(row *sql.Row) (*authdomain.Session, error) {
	var (
		s         authdomain.Session
		audience  string
		activeOrg sql.NullString
		rotatedAt sql.NullTime
		revokedAt sql.NullTime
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
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan session: %w", err)
	}
	s.Audience = authdomain.Audience(audience)
	if activeOrg.Valid {
		s.ActiveOrganizationID = activeOrg.String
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
	o.id, o.slug, o.schema_name, o.business_name, o.business_category,
	o.status, o.provisioning_status, o.schema_version,
	o.country_code, o.currency_code, o.timezone, o.locale,
	o.ref_prefix, o.ref_padding, o.ref_include_year,
	o.primary_color, o.secondary_color, o.accent_color, o.logo_s3_key, o.branding_version,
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
    business_category = $2,
    status = $3,
    provisioning_status = $4,
    schema_version = $5,
    country_code = $6,
    currency_code = $7,
    timezone = $8,
    locale = $9,
    ref_prefix = $10,
    ref_padding = $11,
    ref_include_year = $12,
    primary_color = $13,
    secondary_color = $14,
    accent_color = $15,
    logo_s3_key = $16,
    branding_version = $17,
    updated_at = $18
WHERE id = $19`,
		strings.TrimSpace(org.BusinessName),
		category,
		string(org.Status),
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
		org            orgdomain.Organization
		status         string
		provStatus     string
		countryCode    string
		currencyCode   string
		primaryColor   string
		secondaryColor string
		accentColor    sql.NullString
		logoS3Key      sql.NullString
		ownerUserID    sql.NullString
		ownerEmail     sql.NullString
	)
	err := s.Scan(
		&org.ID,
		&org.Slug,
		&org.SchemaName,
		&org.BusinessName,
		&org.BusinessCategory,
		&status,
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
		&org.Branding.BrandingVersion,
		&org.CreatedAt,
		&org.UpdatedAt,
		&ownerUserID,
		&ownerEmail,
	)
	if err != nil {
		return orgdomain.Organization{}, err
	}
	org.Status = orgdomain.OrganizationStatus(status)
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
	if ownerUserID.Valid {
		org.OwnerUserID = ownerUserID.String
	}
	if ownerEmail.Valid {
		org.OwnerEmail = ownerEmail.String
	}
	return org, nil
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

// Create inserts a new versioned subscription agreement snapshot into platform.subscription_agreements.
func (r *SubscriptionRepo) Create(ctx context.Context, agreement subdomain.SubscriptionAgreement) error {
	var periodEnd sql.NullTime
	if !agreement.CurrentPeriodEnd.IsZero() {
		periodEnd = sql.NullTime{Time: agreement.CurrentPeriodEnd.UTC(), Valid: true}
	}

	_, err := r.db.ExecContext(ctx, `
INSERT INTO platform.subscription_agreements (
	id, organization_id, version, status,
	recurring_price_minor, setup_fee_minor, currency_code, billing_interval,
	max_staff_users, max_branches, max_storage_mb, max_whatsapp_messages_monthly,
	effective_from, current_period_end, internal_notes, created_at
) VALUES (
	$1, $2, $3, $4,
	$5, $6, $7, $8,
	$9, $10, $11, $12,
	$13, $14, $15, $16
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
		agreement.CreatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("create subscription agreement: %w", err)
	}
	return nil
}

// GetLatestByOrganization returns the highest-version agreement for an organization, or (nil, nil) if none exists.
func (r *SubscriptionRepo) GetLatestByOrganization(ctx context.Context, organizationID string) (*subdomain.SubscriptionAgreement, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return nil, nil
	}

	row := r.db.QueryRowContext(ctx, `
SELECT id, organization_id, version, status,
       recurring_price_minor, setup_fee_minor, currency_code, billing_interval,
       max_staff_users, max_branches, max_storage_mb, max_whatsapp_messages_monthly,
       effective_from, current_period_end, internal_notes, created_at
FROM platform.subscription_agreements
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

	rows, err := r.db.QueryContext(ctx, `
SELECT id, organization_id, version, status,
       recurring_price_minor, setup_fee_minor, currency_code, billing_interval,
       max_staff_users, max_branches, max_storage_mb, max_whatsapp_messages_monthly,
       effective_from, current_period_end, internal_notes, created_at
FROM platform.subscription_agreements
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
		ag            subdomain.SubscriptionAgreement
		status        string
		currencyCode  string
		interval      string
		periodEnd     sql.NullTime
		internalNotes sql.NullString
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
	)
	if err != nil {
		return subdomain.SubscriptionAgreement{}, err
	}
	ag.Status = subdomain.SubscriptionStatus(status)
	ag.CurrencyCode = strings.TrimSpace(currencyCode)
	ag.BillingInterval = subdomain.BillingInterval(interval)
	ag.PlanName = "Custom Agreement"
	ag.EnabledModules = []string{}
	ag.FeatureFlags = map[string]bool{}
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
