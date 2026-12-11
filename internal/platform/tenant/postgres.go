package tenant

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	// DefaultMaxOpenConns is the default maximum open PostgreSQL connections in a pool.
	DefaultMaxOpenConns = 20
	// DefaultMaxIdleConns is the default maximum idle PostgreSQL connections kept warm.
	DefaultMaxIdleConns = 2
	// DefaultConnMaxLifetime is the default maximum lifetime of a pooled PostgreSQL connection.
	DefaultConnMaxLifetime = 30 * time.Minute
	// DefaultConnMaxIdleTime is the default maximum idle time before a pooled connection is closed.
	DefaultConnMaxIdleTime = 5 * time.Minute
)

type poolConfig struct {
	maxOpenConns    int
	maxIdleConns    int
	connMaxLifetime time.Duration
	connMaxIdleTime time.Duration
	skipPing        bool
}

// PoolOption customizes PostgreSQL connection pool parameters for OpenPostgresPool.
type PoolOption func(*poolConfig)

// WithMaxOpenConns sets the maximum number of open connections to PostgreSQL.
func WithMaxOpenConns(n int) PoolOption {
	return func(c *poolConfig) {
		if n > 0 {
			c.maxOpenConns = n
		}
	}
}

// WithMaxIdleConns sets the maximum number of idle connections retained in the pool.
func WithMaxIdleConns(n int) PoolOption {
	return func(c *poolConfig) {
		if n >= 0 {
			c.maxIdleConns = n
		}
	}
}

// WithConnMaxLifetime sets the maximum duration a connection may be reused.
func WithConnMaxLifetime(d time.Duration) PoolOption {
	return func(c *poolConfig) {
		if d > 0 {
			c.connMaxLifetime = d
		}
	}
}

// WithConnMaxIdleTime sets the maximum duration a connection may remain idle.
func WithConnMaxIdleTime(d time.Duration) PoolOption {
	return func(c *poolConfig) {
		if d > 0 {
			c.connMaxIdleTime = d
		}
	}
}

// WithSkipPing disables the fail-fast PingContext check in OpenPostgresPool.
// Useful for lazy initialization or offline configuration tests.
func WithSkipPing() PoolOption {
	return func(c *poolConfig) {
		c.skipPing = true
	}
}

// ParsePostgresConfig parses a PostgreSQL DSN into a *pgx.ConnConfig and strictly enforces
// pgx.QueryExecModeSimpleProtocol.
//
// Security & multi-tenant invariant (ADR-0007):
// Disabling cross-schema prepared statement caching guarantees that a cached plan resolved
// against tenant_a's OIDs can never execute against tenant_b on a reused pooled connection,
// and allows multi-statement SQL migrations to execute cleanly.
func ParsePostgresConfig(dsn string) (*pgx.ConnConfig, error) {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return nil, errors.New("postgres DSN must not be empty")
	}

	connCfg, err := pgx.ParseConfig(trimmed)
	if err != nil {
		return nil, fmt.Errorf("parse postgres DSN: %w", err)
	}

	// Enforce simple protocol unconditionally to prevent cross-schema prepared statement leakage.
	connCfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	return connCfg, nil
}

// OpenPostgresPool opens a *sql.DB backed by pgx/v5/stdlib with pgx.QueryExecModeSimpleProtocol
// enforced and safe pool limits configured. Unless WithSkipPing is provided, it verifies
// connectivity via PingContext before returning.
func OpenPostgresPool(ctx context.Context, dsn string, opts ...PoolOption) (*sql.DB, error) {
	connCfg, err := ParsePostgresConfig(dsn)
	if err != nil {
		return nil, err
	}

	cfg := poolConfig{
		maxOpenConns:    DefaultMaxOpenConns,
		maxIdleConns:    DefaultMaxIdleConns,
		connMaxLifetime: DefaultConnMaxLifetime,
		connMaxIdleTime: DefaultConnMaxIdleTime,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if cfg.maxIdleConns > cfg.maxOpenConns {
		cfg.maxIdleConns = cfg.maxOpenConns
	}

	db := stdlib.OpenDB(*connCfg)
	db.SetMaxOpenConns(cfg.maxOpenConns)
	db.SetMaxIdleConns(cfg.maxIdleConns)
	db.SetConnMaxLifetime(cfg.connMaxLifetime)
	db.SetConnMaxIdleTime(cfg.connMaxIdleTime)

	if !cfg.skipPing {
		if ctx == nil {
			ctx = context.Background()
		}
		if err := db.PingContext(ctx); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping postgres: %w", err)
		}
	}

	return db, nil
}
