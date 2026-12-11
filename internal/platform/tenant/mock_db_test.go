package tenant

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

var setLocalPattern = regexp.MustCompile(`^SET LOCAL search_path TO "([^"]+)", pg_catalog$`)

type fakeOrg struct {
	ID                 string
	SchemaName         string
	ProvisioningStatus string
	SchemaVersion      int
}

type fakeRun struct {
	ID             string
	OrganizationID string
	SchemaName     string
	Status         string
	TargetVersion  int
	AppliedVersion int
	ErrorMessage   string
}

type fakeCategory struct {
	ID   string
	Name string
	Code string
}

// fakeDB is a thread-safe in-memory PostgreSQL simulator for unit & concurrency tests.
type fakeDB struct {
	mu sync.Mutex

	platformMigrations map[int]string
	orgs               map[string]*fakeOrg
	orgOrder           []string
	runs               map[string]*fakeRun
	schemas            map[string]bool
	tenantMigrations   map[string]map[int]string
	tenantCategories   map[string]map[string]fakeCategory
	grants             map[string][]string
	sequences          map[string]map[string]int64 // schema -> "entity|scope" -> last_value

	allExecutedSQL     []string
	sessionSetDetected bool
	committedTxs       int
	rolledBackTxs      int

	failExecHook func(schema string, query string, args []any) error
}

func newFakeDB() *fakeDB {
	return &fakeDB{
		platformMigrations: make(map[int]string),
		orgs:               make(map[string]*fakeOrg),
		runs:               make(map[string]*fakeRun),
		schemas:            make(map[string]bool),
		tenantMigrations:   make(map[string]map[int]string),
		tenantCategories:   make(map[string]map[string]fakeCategory),
		grants:             make(map[string][]string),
		sequences:          make(map[string]map[string]int64),
	}
}

func (db *fakeDB) addOrg(org fakeOrg) {
	db.mu.Lock()
	defer db.mu.Unlock()
	cp := org
	db.orgs[org.ID] = &cp
	db.orgOrder = append(db.orgOrder, org.ID)
	if org.SchemaName != "" && org.ProvisioningStatus == "READY" {
		db.schemas[org.SchemaName] = true
		if db.tenantMigrations[org.SchemaName] == nil {
			db.tenantMigrations[org.SchemaName] = make(map[int]string)
		}
		for v := 1; v <= org.SchemaVersion; v++ {
			db.tenantMigrations[org.SchemaName][v] = fmt.Sprintf("v%d", v)
		}
	}
}

func (db *fakeDB) BeginTx(_ context.Context) (Tx, error) {
	return &fakeTx{db: db}, nil
}

type fakeTx struct {
	db          *fakeDB
	localSchema string
	closed      bool
	pendingOps  []func()
}

func (tx *fakeTx) Exec(_ context.Context, query string, args ...any) error {
	if tx.closed {
		return errors.New("tx already closed")
	}

	trimmed := strings.TrimSpace(query)
	upper := strings.ToUpper(trimmed)

	tx.db.mu.Lock()
	tx.db.allExecutedSQL = append(tx.db.allExecutedSQL, trimmed)
	if strings.HasPrefix(upper, "SET SEARCH_PATH") {
		tx.db.sessionSetDetected = true
	}
	hook := tx.db.failExecHook
	tx.db.mu.Unlock()

	if hook != nil {
		if err := hook(tx.localSchema, trimmed, args); err != nil {
			return err
		}
	}

	if m := setLocalPattern.FindStringSubmatch(trimmed); len(m) == 2 {
		tx.localSchema = m[1]
		return nil
	}

	switch {
	case strings.Contains(trimmed, "INSERT INTO platform.tenant_provisioning_runs"):
		runID, _ := args[0].(string)
		orgID, _ := args[1].(string)
		schema, _ := args[2].(string)
		targetVer, _ := args[3].(int)
		tx.pendingOps = append(tx.pendingOps, func() {
			tx.db.runs[runID] = &fakeRun{
				ID:             runID,
				OrganizationID: orgID,
				SchemaName:     schema,
				Status:         "RUNNING",
				TargetVersion:  targetVer,
			}
		})

	case strings.Contains(trimmed, "UPDATE platform.tenant_provisioning_runs"):
		if strings.Contains(trimmed, "status = 'FAILED'") {
			appliedVer, _ := args[0].(int)
			errMsg, _ := args[1].(string)
			runID, _ := args[2].(string)
			tx.pendingOps = append(tx.pendingOps, func() {
				if r, ok := tx.db.runs[runID]; ok {
					r.Status = "FAILED"
					r.AppliedVersion = appliedVer
					r.ErrorMessage = errMsg
				}
			})
		} else if strings.Contains(trimmed, "status = 'COMPLETED'") {
			appliedVer, _ := args[0].(int)
			runID, _ := args[1].(string)
			tx.pendingOps = append(tx.pendingOps, func() {
				if r, ok := tx.db.runs[runID]; ok {
					r.Status = "COMPLETED"
					r.AppliedVersion = appliedVer
				}
			})
		}

	case strings.Contains(trimmed, "UPDATE platform.organizations"):
		if strings.Contains(trimmed, "provisioning_status = 'RUNNING'") {
			orgID, _ := args[0].(string)
			tx.pendingOps = append(tx.pendingOps, func() {
				if o, ok := tx.db.orgs[orgID]; ok {
					o.ProvisioningStatus = "RUNNING"
				}
			})
		} else if strings.Contains(trimmed, "provisioning_status = 'FAILED'") {
			orgID, _ := args[0].(string)
			tx.pendingOps = append(tx.pendingOps, func() {
				if o, ok := tx.db.orgs[orgID]; ok {
					o.ProvisioningStatus = "FAILED"
				}
			})
		} else if strings.Contains(trimmed, "provisioning_status = 'READY'") {
			ver, _ := args[0].(int)
			orgID, _ := args[1].(string)
			tx.pendingOps = append(tx.pendingOps, func() {
				if o, ok := tx.db.orgs[orgID]; ok {
					o.ProvisioningStatus = "READY"
					o.SchemaVersion = ver
				}
			})
		} else if strings.Contains(trimmed, "SET schema_version = $1") {
			ver, _ := args[0].(int)
			orgID, _ := args[1].(string)
			tx.pendingOps = append(tx.pendingOps, func() {
				if o, ok := tx.db.orgs[orgID]; ok {
					o.SchemaVersion = ver
				}
			})
		}

	case strings.HasPrefix(trimmed, `CREATE SCHEMA IF NOT EXISTS "tenant_`):
		schema := strings.TrimSuffix(strings.TrimPrefix(trimmed, `CREATE SCHEMA IF NOT EXISTS "`), `"`)
		tx.pendingOps = append(tx.pendingOps, func() {
			tx.db.schemas[schema] = true
			if tx.db.tenantMigrations[schema] == nil {
				tx.db.tenantMigrations[schema] = make(map[int]string)
			}
			if tx.db.tenantCategories[schema] == nil {
				tx.db.tenantCategories[schema] = make(map[string]fakeCategory)
			}
		})

	case strings.Contains(trimmed, "INSERT INTO platform.schema_migrations"):
		ver, _ := args[0].(int)
		name, _ := args[1].(string)
		tx.pendingOps = append(tx.pendingOps, func() {
			tx.db.platformMigrations[ver] = name
		})

	case strings.Contains(trimmed, "INSERT INTO schema_migrations"):
		ver, _ := args[0].(int)
		name, _ := args[1].(string)
		schema := tx.localSchema
		tx.pendingOps = append(tx.pendingOps, func() {
			if tx.db.tenantMigrations[schema] == nil {
				tx.db.tenantMigrations[schema] = make(map[int]string)
			}
			tx.db.tenantMigrations[schema][ver] = name
		})

	case strings.Contains(trimmed, "INSERT INTO service_categories"):
		id, _ := args[0].(string)
		name, _ := args[1].(string)
		code, _ := args[2].(string)
		schema := tx.localSchema
		tx.pendingOps = append(tx.pendingOps, func() {
			if tx.db.tenantCategories[schema] == nil {
				tx.db.tenantCategories[schema] = make(map[string]fakeCategory)
			}
			if _, exists := tx.db.tenantCategories[schema][code]; !exists {
				tx.db.tenantCategories[schema][code] = fakeCategory{ID: id, Name: name, Code: code}
			}
		})

	case strings.HasPrefix(trimmed, "GRANT ") || strings.HasPrefix(trimmed, "ALTER DEFAULT PRIVILEGES"):
		stmt := trimmed
		tx.pendingOps = append(tx.pendingOps, func() {
			tx.db.grants["all"] = append(tx.db.grants["all"], stmt)
		})
	}

	return nil
}

func (tx *fakeTx) Query(_ context.Context, query string, _ ...any) (Rows, error) {
	if tx.closed {
		return nil, errors.New("tx already closed")
	}

	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()

	trimmed := strings.TrimSpace(query)
	switch {
	case strings.Contains(trimmed, "FROM platform.schema_migrations"):
		versions := make([]int, 0, len(tx.db.platformMigrations))
		for v := range tx.db.platformMigrations {
			versions = append(versions, v)
		}
		sort.Ints(versions)
		data := make([][]any, 0, len(versions))
		for _, v := range versions {
			data = append(data, []any{v})
		}
		return &fakeRows{data: data}, nil

	case strings.Contains(trimmed, "FROM schema_migrations"):
		migs := tx.db.tenantMigrations[tx.localSchema]
		versions := make([]int, 0, len(migs))
		for v := range migs {
			versions = append(versions, v)
		}
		sort.Ints(versions)
		data := make([][]any, 0, len(versions))
		for _, v := range versions {
			data = append(data, []any{v})
		}
		return &fakeRows{data: data}, nil

	case strings.Contains(trimmed, "FROM platform.organizations"):
		onlyReady := strings.Contains(trimmed, "provisioning_status = 'READY'")
		data := make([][]any, 0, len(tx.db.orgOrder))
		for _, id := range tx.db.orgOrder {
			o := tx.db.orgs[id]
			if onlyReady && o.ProvisioningStatus != "READY" {
				continue
			}
			data = append(data, []any{o.ID, o.SchemaName, o.ProvisioningStatus, o.SchemaVersion})
		}
		return &fakeRows{data: data}, nil
	}

	return &fakeRows{}, nil
}

func (tx *fakeTx) QueryRow(_ context.Context, query string, args ...any) Row {
	if tx.closed {
		return &fakeRow{err: errors.New("tx already closed")}
	}

	trimmed := strings.TrimSpace(query)
	if strings.Contains(trimmed, "INSERT INTO reference_sequences") {
		entityType, _ := args[0].(string)
		scopeKey, _ := args[1].(string)
		schema := tx.localSchema
		if schema == "" {
			schema = "default"
		}

		tx.db.mu.Lock()
		if tx.db.sequences[schema] == nil {
			tx.db.sequences[schema] = make(map[string]int64)
		}
		key := entityType + "|" + scopeKey
		tx.db.sequences[schema][key]++
		val := tx.db.sequences[schema][key]
		tx.db.mu.Unlock()

		return &fakeRow{vals: []any{val}}
	}

	return &fakeRow{err: fmt.Errorf("unsupported QueryRow: %s", trimmed)}
}

func (tx *fakeTx) Commit(_ context.Context) error {
	if tx.closed {
		return errors.New("tx already closed")
	}
	tx.closed = true
	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	for _, op := range tx.pendingOps {
		op()
	}
	tx.db.committedTxs++
	return nil
}

func (tx *fakeTx) Rollback(_ context.Context) error {
	if tx.closed {
		return nil
	}
	tx.closed = true
	tx.pendingOps = nil
	tx.db.mu.Lock()
	tx.db.rolledBackTxs++
	tx.db.mu.Unlock()
	return nil
}

type fakeRow struct {
	vals []any
	err  error
}

func (r *fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.vals) {
		return fmt.Errorf("scan column mismatch: got %d dest, have %d vals", len(dest), len(r.vals))
	}
	for i := range dest {
		switch d := dest[i].(type) {
		case *int64:
			*d = r.vals[i].(int64)
		case *int:
			*d = r.vals[i].(int)
		case *string:
			*d = r.vals[i].(string)
		default:
			return fmt.Errorf("unsupported scan dest type %T", d)
		}
	}
	return nil
}

type fakeRows struct {
	data [][]any
	idx  int
}

func (r *fakeRows) Next() bool {
	if r.idx >= len(r.data) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeRows) Scan(dest ...any) error {
	row := &fakeRow{vals: r.data[r.idx-1]}
	return row.Scan(dest...)
}

func (r *fakeRows) Err() error   { return nil }
func (r *fakeRows) Close() error { return nil }
