package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/tevvit/tevvit-backend/internal/modules/health"
	orgdomain "github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

var _ health.ReadinessChecker = (*ReadinessChecker)(nil)

// SchemaResolver resolves an organization ID to its immutable PostgreSQL tenant_<hex> schema name
// from platform.organizations.
type SchemaResolver struct {
	db *sql.DB
}

// NewSchemaResolver constructs a SchemaResolver backed by the given PostgreSQL connection pool.
func NewSchemaResolver(db *sql.DB) (*SchemaResolver, error) {
	if db == nil {
		return nil, errors.New("postgres schema resolver requires non-nil *sql.DB")
	}
	return &SchemaResolver{db: db}, nil
}

// ResolveSchema looks up the organization's immutable schema_name in platform.organizations,
// enforces that the organization is neither SUSPENDED nor ARCHIVED, and strictly validates
// the schema name against Tevvit's tenant_<hex> identifier pattern.
func (r *SchemaResolver) ResolveSchema(ctx context.Context, organizationID string) (string, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return "", orgdomain.ErrOrganizationNotFound
	}

	var (
		schema string
		status string
	)
	err := r.db.QueryRowContext(
		ctx,
		`SELECT schema_name, status FROM platform.organizations WHERE id = $1`,
		orgID,
	).Scan(&schema, &status)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", orgdomain.ErrOrganizationNotFound
		}
		return "", fmt.Errorf("resolve tenant schema for org %s: %w", orgID, err)
	}

	switch strings.ToUpper(strings.TrimSpace(status)) {
	case string(orgdomain.OrgStatusSuspended):
		return "", orgdomain.ErrOrganizationSuspended
	case string(orgdomain.OrgStatusArchived):
		return "", orgdomain.ErrOrganizationArchived
	}

	schema = strings.TrimSpace(schema)
	if err := tenant.ValidateSchemaName(schema); err != nil {
		return "", fmt.Errorf("resolved schema for org %s failed validation: %w", orgID, err)
	}
	return schema, nil
}

// ReadinessChecker verifies PostgreSQL connectivity for /readyz probes.
type ReadinessChecker struct {
	db *sql.DB
}

// NewReadinessChecker constructs a PostgreSQL readiness checker implementing health.ReadinessChecker.
func NewReadinessChecker(db *sql.DB) (*ReadinessChecker, error) {
	if db == nil {
		return nil, errors.New("postgres readiness checker requires non-nil *sql.DB")
	}
	return &ReadinessChecker{db: db}, nil
}

// CheckReadiness implements health.ReadinessChecker by pinging PostgreSQL.
func (c *ReadinessChecker) CheckReadiness(ctx context.Context) error {
	return c.Ready(ctx)
}

// Ready verifies live PostgreSQL pool connectivity via PingContext.
func (c *ReadinessChecker) Ready(ctx context.Context) error {
	if c == nil || c.db == nil {
		return errors.New("postgres database pool is not initialized")
	}
	if err := c.db.PingContext(ctx); err != nil {
		return fmt.Errorf("postgres readiness ping failed: %w", err)
	}
	return nil
}

// NewTxStarter returns a tenant.SQLTxStarter wrapping db for transaction-scoped tenant queries.
func NewTxStarter(db *sql.DB) (*tenant.SQLTxStarter, error) {
	return tenant.NewSQLTxStarter(db)
}
