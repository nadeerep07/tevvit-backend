package tenant

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestParsePostgresConfigEnforcesSimpleProtocol(t *testing.T) {
	t.Run("rejects empty DSN", func(t *testing.T) {
		if _, err := ParsePostgresConfig("   "); err == nil {
			t.Fatal("expected error for empty DSN")
		}
	})

	t.Run("rejects malformed DSN", func(t *testing.T) {
		if _, err := ParsePostgresConfig("://not-a-valid-dsn"); err == nil {
			t.Fatal("expected error for malformed DSN")
		}
	})

	t.Run("forces QueryExecModeSimpleProtocol even if DSN requests statement caching", func(t *testing.T) {
		dsn := "postgres://tevvit_admin:secret@localhost:5432/tevvit_dev?sslmode=disable&default_query_exec_mode=cache_statement"
		cfg, err := ParsePostgresConfig(dsn)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol {
			t.Fatalf("expected DefaultQueryExecMode=%v, got %v", pgx.QueryExecModeSimpleProtocol, cfg.DefaultQueryExecMode)
		}
		if cfg.Database != "tevvit_dev" {
			t.Errorf("expected database tevvit_dev, got %q", cfg.Database)
		}
	})
}

func TestOpenPostgresPoolWithSkipPing(t *testing.T) {
	dsn := "postgres://tevvit_admin:secret@127.0.0.1:5432/tevvit_dev?sslmode=disable"
	db, err := OpenPostgresPool(
		context.Background(),
		dsn,
		WithMaxOpenConns(4),
		WithMaxIdleConns(2),
		WithConnMaxLifetime(10*time.Minute),
		WithConnMaxIdleTime(2*time.Minute),
		WithSkipPing(),
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer db.Close()

	stats := db.Stats()
	if stats.MaxOpenConnections != 4 {
		t.Errorf("expected MaxOpenConnections=4, got %d", stats.MaxOpenConnections)
	}

	if _, err := NewSQLTxStarter(db); err != nil {
		t.Fatalf("expected NewSQLTxStarter to succeed: %v", err)
	}
}
