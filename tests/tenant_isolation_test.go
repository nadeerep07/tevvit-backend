package tests

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

var setLocalRegex = regexp.MustCompile(`^SET LOCAL search_path TO "([^"]+)", pg_catalog$`)

// pooledConn simulates a single PostgreSQL connection inside a constrained pool.
// It tracks active search_path and resets it strictly on Commit/Rollback (SET LOCAL semantics).
type pooledConn struct {
	id                int
	activeSearchPath  string
	sessionSearchPath string
}

// simulatedPool simulates a pgxpool with MaxConns = 2 forcing aggressive connection reuse
// across concurrent multi-tenant goroutines (per docs/security/TENANT_ISOLATION_TESTS.md).
type simulatedPool struct {
	conns chan *pooledConn

	mu                 sync.Mutex
	tables             map[string]map[string]string // schema -> record_id -> tenant_marker
	sessionSetDetected bool
}

func newSimulatedPool(maxConns int) *simulatedPool {
	ch := make(chan *pooledConn, maxConns)
	for i := 0; i < maxConns; i++ {
		ch <- &pooledConn{id: i + 1, sessionSearchPath: "public"}
	}
	return &simulatedPool{
		conns:  ch,
		tables: make(map[string]map[string]string),
	}
}

func (p *simulatedPool) BeginTx(ctx context.Context) (tenant.Tx, error) {
	select {
	case conn := <-p.conns:
		// Inherit session search_path until SET LOCAL overrides it for this transaction.
		conn.activeSearchPath = conn.sessionSearchPath
		return &pooledTx{pool: p, conn: conn}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type pooledTx struct {
	pool   *simulatedPool
	conn   *pooledConn
	closed bool
}

func (tx *pooledTx) Exec(_ context.Context, query string, args ...any) error {
	if tx.closed {
		return errors.New("tx closed")
	}
	trimmed := strings.TrimSpace(query)
	if strings.HasPrefix(strings.ToUpper(trimmed), "SET SEARCH_PATH") {
		tx.pool.mu.Lock()
		tx.pool.sessionSetDetected = true
		tx.pool.mu.Unlock()
		return errors.New("forbidden session-level SET search_path")
	}

	if m := setLocalRegex.FindStringSubmatch(trimmed); len(m) == 2 {
		tx.conn.activeSearchPath = m[1]
		return nil
	}

	if strings.HasPrefix(trimmed, "INSERT INTO work_orders") {
		id := args[0].(string)
		ownerMarker := args[1].(string)
		schema := tx.conn.activeSearchPath
		tx.pool.mu.Lock()
		if tx.pool.tables[schema] == nil {
			tx.pool.tables[schema] = make(map[string]string)
		}
		tx.pool.tables[schema][id] = ownerMarker
		tx.pool.mu.Unlock()
		return nil
	}

	return fmt.Errorf("unexpected Exec: %s", trimmed)
}

func (tx *pooledTx) Query(_ context.Context, _ string, _ ...any) (tenant.Rows, error) {
	return nil, errors.New("not implemented")
}

func (tx *pooledTx) QueryRow(_ context.Context, query string, args ...any) tenant.Row {
	if tx.closed {
		return &singleValRow{err: errors.New("tx closed")}
	}
	trimmed := strings.TrimSpace(query)
	if strings.HasPrefix(trimmed, "SELECT owner_marker FROM work_orders") {
		id := args[0].(string)
		schema := tx.conn.activeSearchPath
		tx.pool.mu.Lock()
		val, ok := tx.pool.tables[schema][id]
		tx.pool.mu.Unlock()
		if !ok {
			return &singleValRow{err: errRowNotFound}
		}
		return &singleValRow{val: val}
	}
	return &singleValRow{err: fmt.Errorf("unexpected QueryRow: %s", trimmed)}
}

func (tx *pooledTx) Commit(_ context.Context) error {
	if tx.closed {
		return nil
	}
	tx.closed = true
	// Transaction-local SET LOCAL search_path resets automatically when transaction ends.
	tx.conn.activeSearchPath = tx.conn.sessionSearchPath
	tx.pool.conns <- tx.conn
	return nil
}

func (tx *pooledTx) Rollback(_ context.Context) error {
	if tx.closed {
		return nil
	}
	tx.closed = true
	tx.conn.activeSearchPath = tx.conn.sessionSearchPath
	tx.pool.conns <- tx.conn
	return nil
}

var errRowNotFound = errors.New("record not found in tenant schema")

type singleValRow struct {
	val string
	err error
}

func (r *singleValRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	ptr, ok := dest[0].(*string)
	if !ok {
		return fmt.Errorf("expected *string dest, got %T", dest[0])
	}
	*ptr = r.val
	return nil
}

func TestConcurrentMultiTenantSearchPathIsolation(t *testing.T) {
	// Constrained pool (MaxConns = 2) forces aggressive connection reuse across 60 concurrent goroutines.
	pool := newSimulatedPool(2)

	tenants := []tenant.Info{
		{OrganizationID: "org-alpha", SchemaName: "tenant_a81f02c9"},
		{OrganizationID: "org-beta", SchemaName: "tenant_b92e13da"},
		{OrganizationID: "org-gamma", SchemaName: "tenant_c03d24eb"},
	}

	const goroutines = 60
	const iterations = 10

	var wg sync.WaitGroup
	errCh := make(chan error, goroutines*iterations)

	for g := 0; g < goroutines; g++ {
		tInfo := tenants[g%len(tenants)]
		otherInfo := tenants[(g+1)%len(tenants)]
		workerID := g

		wg.Add(1)
		go func() {
			defer wg.Done()

			ctx, err := tenant.WithInfo(context.Background(), tInfo)
			if err != nil {
				errCh <- fmt.Errorf("WithInfo(%s): %w", tInfo.SchemaName, err)
				return
			}
			otherCtx, err := tenant.WithInfo(context.Background(), otherInfo)
			if err != nil {
				errCh <- fmt.Errorf("WithInfo(%s): %w", otherInfo.SchemaName, err)
				return
			}

			for i := 0; i < iterations; i++ {
				recordID := fmt.Sprintf("wo-%s-%d-%d", tInfo.OrganizationID, workerID, i)
				expectedMarker := tInfo.SchemaName

				// Write and read inside own tenant transaction.
				err := tenant.WithTenantTx(ctx, pool, func(ctx context.Context, tx tenant.Tx) error {
					if err := tx.Exec(ctx, "INSERT INTO work_orders (id, owner_marker) VALUES ($1, $2)", recordID, expectedMarker); err != nil {
						return err
					}
					var got string
					if err := tx.QueryRow(ctx, "SELECT owner_marker FROM work_orders WHERE id = $1", recordID).Scan(&got); err != nil {
						return err
					}
					if got != expectedMarker {
						return fmt.Errorf("cross-tenant leakage detected: got %q, want %q", got, expectedMarker)
					}
					return nil
				})
				if err != nil {
					errCh <- err
					return
				}

				// Attempt to read the exact same UUID from another tenant's schema -> MUST NOT BE FOUND.
				err = tenant.WithTenantTx(otherCtx, pool, func(ctx context.Context, tx tenant.Tx) error {
					var leaked string
					scanErr := tx.QueryRow(ctx, "SELECT owner_marker FROM work_orders WHERE id = $1", recordID).Scan(&leaked)
					if !errors.Is(scanErr, errRowNotFound) {
						return fmt.Errorf("cross-tenant read succeeded! tenant %s read %s's record %s (val=%q, err=%v)",
							otherInfo.SchemaName, tInfo.SchemaName, recordID, leaked, scanErr)
					}
					return nil
				})
				if err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("tenant isolation violation: %v", err)
	}

	if pool.sessionSetDetected {
		t.Fatal("session-level SET search_path was detected on pooled connection")
	}
}

func TestWithTenantTxRejectsMissingContext(t *testing.T) {
	pool := newSimulatedPool(1)
	err := tenant.WithTenantTx(context.Background(), pool, func(_ context.Context, _ tenant.Tx) error {
		t.Fatal("callback must never run without verified tenant context")
		return nil
	})
	if !errors.Is(err, tenant.ErrMissingTenantContext) {
		t.Fatalf("expected ErrMissingTenantContext, got %v", err)
	}
}
