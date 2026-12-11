package tenant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// AtomicReferenceSequenceSQL atomically increments and returns the next sequence value
// inside the active tenant transaction. Never use SELECT MAX(id) + 1.
const AtomicReferenceSequenceSQL = `
INSERT INTO reference_sequences (entity_type, scope_key, last_value)
VALUES ($1, $2, 1)
ON CONFLICT (entity_type, scope_key)
DO UPDATE SET last_value = reference_sequences.last_value + 1
RETURNING last_value`

const (
	defaultReferencePadding = 6
	minReferencePadding     = 4
	maxReferencePadding     = 10
)

var (
	// ErrInvalidReferenceFormat indicates a reference ID configuration is invalid.
	ErrInvalidReferenceFormat = errors.New("invalid reference ID format")
)

// ReferenceFormat describes the organization's immutable reference ID formatting snapshot.
type ReferenceFormat struct {
	Prefix      string
	Padding     int
	IncludeYear bool
}

// ReferenceSequenceGenerator generates atomic, collision-free human-readable reference IDs
// (e.g. AME-000001 or SFX-2026-000001) inside a tenant-scoped transaction.
type ReferenceSequenceGenerator struct {
	now func() time.Time
}

// NewReferenceSequenceGenerator creates a ReferenceSequenceGenerator using UTC time.
func NewReferenceSequenceGenerator() *ReferenceSequenceGenerator {
	return &ReferenceSequenceGenerator{
		now: func() time.Time { return time.Now().UTC() },
	}
}

// NewReferenceSequenceGeneratorWithClock creates a ReferenceSequenceGenerator with a custom clock (for deterministic tests).
func NewReferenceSequenceGeneratorWithClock(clock func() time.Time) *ReferenceSequenceGenerator {
	if clock == nil {
		return NewReferenceSequenceGenerator()
	}
	return &ReferenceSequenceGenerator{now: clock}
}

// NextReferenceID atomically increments reference_sequences for (entityType, scopeKey) within tx
// and formats the resulting identifier as PREFIX-000001 or PREFIX-YYYY-000001.
func (g *ReferenceSequenceGenerator) NextReferenceID(ctx context.Context, tx Tx, entityType string, format ReferenceFormat) (string, error) {
	if tx == nil {
		return "", errors.New("tenant transaction must not be nil")
	}

	entityType = strings.TrimSpace(entityType)
	if entityType == "" {
		return "", fmt.Errorf("%w: entity_type must not be empty", ErrInvalidReferenceFormat)
	}

	prefix := strings.TrimSpace(format.Prefix)
	if prefix == "" {
		return "", fmt.Errorf("%w: prefix must not be empty", ErrInvalidReferenceFormat)
	}

	padding := format.Padding
	if padding == 0 {
		padding = defaultReferencePadding
	}
	if padding < minReferencePadding || padding > maxReferencePadding {
		return "", fmt.Errorf("%w: padding %d must be between %d and %d", ErrInvalidReferenceFormat, padding, minReferencePadding, maxReferencePadding)
	}

	scopeKey := "DEFAULT"
	var yearPart string
	if format.IncludeYear {
		yearPart = fmt.Sprintf("%04d", g.now().UTC().Year())
		scopeKey = yearPart
	}

	var nextVal int64
	if err := tx.QueryRow(ctx, AtomicReferenceSequenceSQL, entityType, scopeKey).Scan(&nextVal); err != nil {
		return "", fmt.Errorf("increment reference sequence (%s, %s): %w", entityType, scopeKey, err)
	}
	if nextVal <= 0 {
		return "", fmt.Errorf("invalid sequence value %d returned for (%s, %s)", nextVal, entityType, scopeKey)
	}

	if format.IncludeYear {
		return fmt.Sprintf("%s-%s-%0*d", prefix, yearPart, padding, nextVal), nil
	}
	return fmt.Sprintf("%s-%0*d", prefix, padding, nextVal), nil
}

// NextReferenceID is a convenience wrapper around a default UTC ReferenceSequenceGenerator.
func NextReferenceID(ctx context.Context, tx Tx, entityType string, format ReferenceFormat) (string, error) {
	return NewReferenceSequenceGenerator().NextReferenceID(ctx, tx, entityType, format)
}
