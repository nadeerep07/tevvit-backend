package tenant

import (
	"context"
	"errors"
	"fmt"
	"regexp"
)

var (
	// ErrInvalidSchemaName indicates a tenant schema identifier failed strict validation.
	ErrInvalidSchemaName = errors.New("invalid tenant schema name")
	// ErrMissingTenantContext indicates a tenant-scoped operation was called without verified tenant context.
	ErrMissingTenantContext = errors.New("missing verified tenant context")
)

// schemaNamePattern strictly allows only internally generated immutable schema names: tenant_<8..16 lowercase hex>.
var schemaNamePattern = regexp.MustCompile(`^tenant_[a-f0-9]{8,16}$`)

// Info represents an authenticated, verified organization and its immutable PostgreSQL schema.
type Info struct {
	OrganizationID string
	SchemaName     string
}

type contextKey struct{}

// ValidateSchemaName verifies that a PostgreSQL schema identifier matches Tevvit's immutable internal format.
func ValidateSchemaName(schema string) error {
	if !schemaNamePattern.MatchString(schema) {
		return fmt.Errorf("%w: %q", ErrInvalidSchemaName, schema)
	}
	return nil
}

// BuildSetLocalSearchPathSQL returns the safe, transaction-local PostgreSQL statement
// used inside tenant.WithTenantTx. Never use session-level SET search_path on pooled connections.
func BuildSetLocalSearchPathSQL(schema string) (string, error) {
	if err := ValidateSchemaName(schema); err != nil {
		return "", err
	}
	// Identifier is strictly validated against ^[a-z0-9_]+$ and double-quoted.
	return fmt.Sprintf(`SET LOCAL search_path TO "%s", pg_catalog`, schema), nil
}

// WithInfo attaches verified tenant metadata to the request context.
func WithInfo(ctx context.Context, info Info) (context.Context, error) {
	if info.OrganizationID == "" {
		return nil, ErrMissingTenantContext
	}
	if err := ValidateSchemaName(info.SchemaName); err != nil {
		return nil, err
	}
	return context.WithValue(ctx, contextKey{}, info), nil
}

// FromContext extracts verified tenant metadata from the request context.
func FromContext(ctx context.Context) (Info, error) {
	info, ok := ctx.Value(contextKey{}).(Info)
	if !ok || info.OrganizationID == "" || ValidateSchemaName(info.SchemaName) != nil {
		return Info{}, ErrMissingTenantContext
	}
	return info, nil
}
