package tenant

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var (
	// ErrInvalidSchemaName indicates a tenant schema identifier failed strict validation.
	ErrInvalidSchemaName = errors.New("invalid tenant schema name")
	// ErrInvalidRoleName indicates a PostgreSQL role identifier failed strict validation.
	ErrInvalidRoleName = errors.New("invalid PostgreSQL role name")
	// ErrMissingTenantContext indicates a tenant-scoped operation was called without verified tenant context.
	ErrMissingTenantContext = errors.New("missing verified tenant context")
)

// schemaNamePattern strictly allows only internally generated immutable schema names: tenant_<8..16 lowercase hex>.
var schemaNamePattern = regexp.MustCompile(`^tenant_[a-f0-9]{8,16}$`)

// roleNamePattern strictly allows safe lowercase PostgreSQL role identifiers.
var roleNamePattern = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// Info represents an authenticated, verified organization and its immutable PostgreSQL schema.
type Info struct {
	OrganizationID string
	SchemaName     string
}

type contextKey struct{}

// GenerateSchemaName generates a cryptographically random, immutable tenant schema name
// in the format tenant_<12_hex> (matching ^tenant_[a-f0-9]{8,16}$).
// Schema names are never derived from user input, organization names, or slugs.
func GenerateSchemaName() (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate tenant schema entropy: %w", err)
	}
	schema := "tenant_" + hex.EncodeToString(buf[:])
	if err := ValidateSchemaName(schema); err != nil {
		return "", err
	}
	return schema, nil
}

// ValidateSchemaName verifies that a PostgreSQL schema identifier matches Tevvit's immutable internal format.
func ValidateSchemaName(schema string) error {
	if !schemaNamePattern.MatchString(schema) {
		return fmt.Errorf("%w: %q", ErrInvalidSchemaName, schema)
	}
	return nil
}

// ValidateRoleName verifies that a PostgreSQL role identifier is strictly safe for DDL interpolation.
func ValidateRoleName(role string) error {
	if !roleNamePattern.MatchString(role) {
		return fmt.Errorf("%w: %q", ErrInvalidRoleName, role)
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

// newUUIDv7 generates an RFC 9562 UUIDv7 using the supplied timestamp and crypto/rand.
func newUUIDv7(now time.Time) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuidv7 entropy: %w", err)
	}
	ms := uint64(now.UTC().UnixMilli())
	// 48-bit big-endian Unix timestamp in milliseconds.
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(b[0:6], ts[2:8])
	// Set version 7 (0111) in high nibble of byte 6.
	b[6] = (b[6] & 0x0f) | 0x70
	// Set RFC 4122/9562 variant (10xx) in byte 8.
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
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
