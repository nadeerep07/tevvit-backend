package tenant

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Row represents a single row returned by a database query.
type Row interface {
	Scan(dest ...any) error
}

// Rows represents a multi-row result set returned by a database query.
type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close() error
}

// Tx represents a database transaction scoped to a single unit of work.
// Compatible with database/sql and pgx adapters via thin wrappers.
type Tx interface {
	Exec(ctx context.Context, query string, args ...any) error
	Query(ctx context.Context, query string, args ...any) (Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) Row
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// TxStarter begins a database transaction.
// Security invariant: tenant repositories must NEVER accept a raw TxStarter or *pgxpool.Pool directly;
// they must execute inside WithTenantTx which enforces transaction-local SET LOCAL search_path.
type TxStarter interface {
	BeginTx(ctx context.Context) (Tx, error)
}

// WithTenantTx extracts verified tenant metadata from ctx, begins a transaction,
// executes strictly validated SET LOCAL search_path TO "<schema>", pg_catalog,
// runs fn(ctx, tx), and commits or rolls back cleanly.
// Session-level SET search_path is never used.
func WithTenantTx(ctx context.Context, starter TxStarter, fn func(ctx context.Context, tx Tx) error) error {
	if starter == nil {
		return errors.New("tenant transaction starter must not be nil")
	}
	if fn == nil {
		return errors.New("tenant transaction callback must not be nil")
	}

	info, err := FromContext(ctx)
	if err != nil {
		return err
	}

	return WithSchemaTx(ctx, starter, info.SchemaName, fn)
}

// WithSchemaTx begins a transaction scoped to a strictly validated tenant schema using
// SET LOCAL search_path TO "<schema>", pg_catalog, executes fn, and commits or rolls back cleanly.
func WithSchemaTx(ctx context.Context, starter TxStarter, schema string, fn func(ctx context.Context, tx Tx) error) error {
	if starter == nil {
		return errors.New("tenant transaction starter must not be nil")
	}
	if fn == nil {
		return errors.New("tenant transaction callback must not be nil")
	}

	setPathSQL, err := BuildSetLocalSearchPathSQL(schema)
	if err != nil {
		return err
	}

	tx, err := starter.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tenant transaction: %w", err)
	}

	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	if err := tx.Exec(ctx, setPathSQL); err != nil {
		return fmt.Errorf("set local search_path for %s: %w", schema, err)
	}

	if err := fn(ctx, tx); err != nil {
		if rbErr := tx.Rollback(ctx); rbErr != nil {
			committed = true // prevent double rollback in defer
			return fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
		}
		committed = true
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tenant transaction for %s: %w", schema, err)
	}
	committed = true
	return nil
}

// withPlatformTx begins a standard transaction (not bound to a tenant schema) for platform metadata updates.
func withPlatformTx(ctx context.Context, starter TxStarter, fn func(ctx context.Context, tx Tx) error) error {
	if starter == nil {
		return errors.New("platform transaction starter must not be nil")
	}
	tx, err := starter.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin platform transaction: %w", err)
	}

	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	if err := fn(ctx, tx); err != nil {
		if rbErr := tx.Rollback(ctx); rbErr != nil {
			committed = true
			return fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
		}
		committed = true
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit platform transaction: %w", err)
	}
	committed = true
	return nil
}

// SQLTxStarter adapts a standard library *sql.DB (backed by any PostgreSQL driver such as pgx/v5/stdlib)
// to the TxStarter interface.
type SQLTxStarter struct {
	db *sql.DB
}

// NewSQLTxStarter wraps a *sql.DB as a TxStarter.
func NewSQLTxStarter(db *sql.DB) (*SQLTxStarter, error) {
	if db == nil {
		return nil, errors.New("sql.DB must not be nil")
	}
	return &SQLTxStarter{db: db}, nil
}

// BeginTx starts a *sql.Tx wrapped as Tx.
func (s *SQLTxStarter) BeginTx(ctx context.Context) (Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &sqlTxAdapter{tx: tx}, nil
}

type sqlTxAdapter struct {
	tx *sql.Tx
}

func (a *sqlTxAdapter) Exec(ctx context.Context, query string, args ...any) error {
	_, err := a.tx.ExecContext(ctx, query, args...)
	return err
}

func (a *sqlTxAdapter) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := a.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *sqlTxAdapter) QueryRow(ctx context.Context, query string, args ...any) Row {
	return a.tx.QueryRowContext(ctx, query, args...)
}

func (a *sqlTxAdapter) Commit(_ context.Context) error {
	return a.tx.Commit()
}

func (a *sqlTxAdapter) Rollback(_ context.Context) error {
	return a.tx.Rollback()
}
