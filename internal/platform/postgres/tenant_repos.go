package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	custapp "github.com/tevvit/tevvit-backend/internal/modules/customers/application"
	custdomain "github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
	payapp "github.com/tevvit/tevvit-backend/internal/modules/payments/application"
	paydomain "github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
	trackapp "github.com/tevvit/tevvit-backend/internal/modules/tracking/application"
	trackdomain "github.com/tevvit/tevvit-backend/internal/modules/tracking/domain"
	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

const (
	tenantPGUniqueViolation = "23505"
	tenantZeroUUID          = "00000000-0000-0000-0000-000000000000"
)

var uuidRegex = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

var (
	_ custapp.CustomerRepository      = (*CustomerRepo)(nil)
	_ woapp.ServiceCategoryRepository = (*ServiceCategoryRepo)(nil)
	_ woapp.WorkOrderRepository       = (*WorkOrderRepo)(nil)
	_ woapp.InspectionRepository      = (*InspectionRepo)(nil)
	_ woapp.QuotationRepository       = (*QuotationRepo)(nil)
	_ woapp.HandoverRepository        = (*HandoverRepo)(nil)
	_ payapp.PaymentRepository        = (*PaymentRepo)(nil)
	_ trackapp.TrackingRepository     = (*TrackingRepo)(nil)
	_ woapp.MediaAssetRepository      = (*MediaAssetRepo)(nil)
)

// schemaLookupFunc resolves an organization's immutable tenant schema name (tenant_<hex>).
type schemaLookupFunc = func(ctx context.Context, organizationID string) (string, error)

func withTenantTx(
	ctx context.Context,
	starter tenant.TxStarter,
	schemaLookup schemaLookupFunc,
	organizationID string,
	fn func(ctx context.Context, tx tenant.Tx) error,
) error {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return tenant.ErrMissingTenantContext
	}
	if starter == nil {
		return errors.New("tenant transaction starter must not be nil")
	}
	if schemaLookup == nil {
		return errors.New("tenant schema lookup must not be nil")
	}
	if tx, ok := joinedTx(ctx, orgID); ok {
		return fn(ctx, tx)
	}
	schema, err := schemaLookup(ctx, orgID)
	if err != nil {
		return fmt.Errorf("resolve tenant schema for organization %s: %w", orgID, err)
	}
	tctx, err := tenant.WithInfo(ctx, tenant.Info{
		OrganizationID: orgID,
		SchemaName:     schema,
	})
	if err != nil {
		return err
	}
	return tenant.WithTenantTx(tctx, starter, fn)
}

func listActiveReadyTenants(ctx context.Context, starter tenant.TxStarter) ([]tenant.Info, error) {
	if starter == nil {
		return nil, errors.New("tenant transaction starter must not be nil")
	}
	tx, err := starter.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin platform lookup transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	rows, err := tx.Query(ctx, `
		SELECT id::text, schema_name
		FROM platform.organizations
		WHERE provisioning_status = 'READY'
		  AND status = 'ACTIVE'
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list active ready organizations: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var tenants []tenant.Info
	for rows.Next() {
		var info tenant.Info
		if err := rows.Scan(&info.OrganizationID, &info.SchemaName); err != nil {
			return nil, fmt.Errorf("scan active organization: %w", err)
		}
		if err := tenant.ValidateSchemaName(info.SchemaName); err != nil {
			continue
		}
		tenants = append(tenants, info)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active organizations: %w", err)
	}
	return tenants, nil
}

func isNoRows(err error) bool {
	return errors.Is(err, sql.ErrNoRows) || errors.Is(err, pgx.ErrNoRows)
}

func isTenantUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == tenantPGUniqueViolation
}

func tenantNullString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func nullableUUID(s string) any {
	trimmed := strings.TrimSpace(s)
	if !uuidRegex.MatchString(trimmed) {
		return nil
	}
	return trimmed
}

func uuidOrZero(s string) string {
	trimmed := strings.TrimSpace(s)
	if !uuidRegex.MatchString(trimmed) {
		return tenantZeroUUID
	}
	return trimmed
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func normalizePageLimit(limit int) int {
	if limit <= 0 {
		return 25
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func marshalJSONMap(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalJSONMap(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// ============================================================================
// CustomerRepo (tenant schema: customers)
// ============================================================================

// CustomerRepo implements customers/application.CustomerRepository inside tenant-scoped transactions.
type CustomerRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc

	mu   sync.RWMutex
	idem map[string]string
}

// NewCustomerRepo constructs a PostgreSQL-backed tenant-scoped CustomerRepo.
func NewCustomerRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *CustomerRepo {
	return &CustomerRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
		idem:         make(map[string]string),
	}
}

func (r *CustomerRepo) Create(ctx context.Context, organizationID string, customer custdomain.Customer) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var existingID string
		err := tx.QueryRow(ctx, `SELECT id::text FROM customers WHERE phone_e164 = $1 LIMIT 1`, customer.PhoneE164).Scan(&existingID)
		if err == nil {
			return custdomain.ErrDuplicatePhone
		}
		if !isNoRows(err) {
			return fmt.Errorf("check duplicate customer phone: %w", err)
		}

		err = tx.Exec(ctx, `
			INSERT INTO customers (id, full_name, phone_e164, email, whatsapp_consent, notes, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`,
			customer.ID,
			customer.FullName,
			customer.PhoneE164,
			tenantNullString(customer.Email),
			customer.WhatsAppConsent,
			tenantNullString(customer.Notes),
			customer.CreatedAt.UTC(),
			customer.UpdatedAt.UTC(),
		)
		if err != nil {
			if isTenantUniqueViolation(err) {
				return custdomain.ErrDuplicatePhone
			}
			return fmt.Errorf("insert customer: %w", err)
		}
		return nil
	})
}

func (r *CustomerRepo) GetByID(ctx context.Context, organizationID, customerID string) (*custdomain.Customer, error) {
	var out *custdomain.Customer
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		c, err := scanCustomerRow(tx.QueryRow(ctx, `
			SELECT id::text, full_name, phone_e164, email, whatsapp_consent, notes, created_at, updated_at
			FROM customers
			WHERE id = $1
		`, customerID), organizationID)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get customer by id: %w", err)
		}
		out = &c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *CustomerRepo) Update(ctx context.Context, organizationID string, customer custdomain.Customer) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var duplicateID string
		err := tx.QueryRow(ctx, `
			SELECT id::text FROM customers WHERE phone_e164 = $1 AND id <> $2 LIMIT 1
		`, customer.PhoneE164, customer.ID).Scan(&duplicateID)
		if err == nil {
			return custdomain.ErrDuplicatePhone
		}
		if !isNoRows(err) {
			return fmt.Errorf("check duplicate customer phone on update: %w", err)
		}

		var updatedID string
		err = tx.QueryRow(ctx, `
			UPDATE customers
			SET full_name = $2,
				phone_e164 = $3,
				email = $4,
				whatsapp_consent = $5,
				notes = $6,
				updated_at = $7
			WHERE id = $1
			RETURNING id::text
		`,
			customer.ID,
			customer.FullName,
			customer.PhoneE164,
			tenantNullString(customer.Email),
			customer.WhatsAppConsent,
			tenantNullString(customer.Notes),
			customer.UpdatedAt.UTC(),
		).Scan(&updatedID)
		if isNoRows(err) {
			return custdomain.ErrCustomerNotFound
		}
		if err != nil {
			if isTenantUniqueViolation(err) {
				return custdomain.ErrDuplicatePhone
			}
			return fmt.Errorf("update customer: %w", err)
		}
		return nil
	})
}

func (r *CustomerRepo) List(ctx context.Context, organizationID string, filter custapp.ListFilter) (custapp.ListResult, error) {
	limit := normalizePageLimit(filter.Limit)
	result := custapp.ListResult{Items: []custdomain.Customer{}}

	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var (
			conds []string
			args  []any
			idx   = 1
		)

		if phone := strings.TrimSpace(filter.Phone); phone != "" {
			conds = append(conds, fmt.Sprintf("phone_e164 ILIKE $%d", idx))
			args = append(args, "%"+phone+"%")
			idx++
		}
		if q := strings.TrimSpace(filter.Query); q != "" {
			if pq, ok := custapp.ParsePhoneQuery(q); ok {
				// A number in any format, or its last few digits: compare digits only.
				conds = append(conds, fmt.Sprintf("(full_name ILIKE $%d OR COALESCE(email, '') ILIKE $%d OR regexp_replace(phone_e164, '[^0-9]', '', 'g') LIKE $%d)", idx, idx, idx+1))
				args = append(args, "%"+q+"%", pq.LikePattern())
				idx += 2
			} else {
				conds = append(conds, fmt.Sprintf("(full_name ILIKE $%d OR phone_e164 ILIKE $%d OR COALESCE(email, '') ILIKE $%d)", idx, idx, idx))
				args = append(args, "%"+q+"%")
				idx++
			}
		}
		if cursor := strings.TrimSpace(filter.Cursor); cursor != "" {
			var cursorCreatedAt time.Time
			err := tx.QueryRow(ctx, `SELECT created_at FROM customers WHERE id = $1`, cursor).Scan(&cursorCreatedAt)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("resolve customer cursor: %w", err)
			}
			conds = append(conds, fmt.Sprintf("(created_at < $%d OR (created_at = $%d AND id::text > $%d))", idx, idx, idx+1))
			args = append(args, cursorCreatedAt, cursor)
			idx += 2
		}

		query := `SELECT id::text, full_name, phone_e164, email, whatsapp_consent, notes, created_at, updated_at FROM customers`
		if len(conds) > 0 {
			query += " WHERE " + strings.Join(conds, " AND ")
		}
		query += fmt.Sprintf(" ORDER BY created_at DESC, id ASC LIMIT $%d", idx)
		args = append(args, limit+1)

		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("list customers: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		items := make([]custdomain.Customer, 0, limit)
		for rows.Next() {
			c, err := scanCustomerRow(rows, organizationID)
			if err != nil {
				return fmt.Errorf("scan customer: %w", err)
			}
			items = append(items, c)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate customers: %w", err)
		}

		if len(items) > limit {
			result.HasMore = true
			items = items[:limit]
			result.NextCursor = items[len(items)-1].ID
		}
		result.Items = items
		return nil
	})
	if err != nil {
		return custapp.ListResult{}, err
	}
	return result, nil
}

func (r *CustomerRepo) GetByIdempotencyKey(ctx context.Context, organizationID, key string) (*custdomain.Customer, error) {
	r.mu.RLock()
	customerID, ok := r.idem[organizationID+"|"+key]
	r.mu.RUnlock()
	if !ok {
		return nil, nil
	}
	return r.GetByID(ctx, organizationID, customerID)
}

func (r *CustomerRepo) SaveIdempotencyKey(_ context.Context, organizationID, key, customerID string) error {
	r.mu.Lock()
	r.idem[organizationID+"|"+key] = customerID
	r.mu.Unlock()
	return nil
}

func scanCustomerRow(row tenant.Row, organizationID string) (custdomain.Customer, error) {
	var (
		c     custdomain.Customer
		email sql.NullString
		notes sql.NullString
	)
	if err := row.Scan(
		&c.ID,
		&c.FullName,
		&c.PhoneE164,
		&email,
		&c.WhatsAppConsent,
		&notes,
		&c.CreatedAt,
		&c.UpdatedAt,
	); err != nil {
		return custdomain.Customer{}, err
	}
	c.OrganizationID = organizationID
	c.Email = email.String
	c.Notes = notes.String
	c.PreferredLanguage = custdomain.DefaultPreferredLanguage
	return c, nil
}

// ============================================================================
// ServiceCategoryRepo (tenant schema: service_categories)
// ============================================================================

// ServiceCategoryRepo implements workorders/application.ServiceCategoryRepository inside tenant-scoped transactions.
type ServiceCategoryRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc

	mu   sync.RWMutex
	idem map[string]string
}

// NewServiceCategoryRepo constructs a PostgreSQL-backed tenant-scoped ServiceCategoryRepo.
func NewServiceCategoryRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *ServiceCategoryRepo {
	return &ServiceCategoryRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
		idem:         make(map[string]string),
	}
}

func (r *ServiceCategoryRepo) Create(ctx context.Context, organizationID string, cat wodomain.ServiceCategory) error {
	schemaJSON, err := marshalJSONMap(cat.CustomFieldsSchema)
	if err != nil {
		return fmt.Errorf("marshal category custom_fields_schema: %w", err)
	}
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		err := tx.Exec(ctx, `
			INSERT INTO service_categories (id, name, code, custom_fields_schema, is_active, created_at)
			VALUES ($1, $2, $3, $4::jsonb, $5, $6)
		`,
			cat.ID,
			cat.Name,
			strings.ToUpper(strings.TrimSpace(cat.Code)),
			schemaJSON,
			cat.IsActive,
			cat.CreatedAt.UTC(),
		)
		if err != nil {
			if isTenantUniqueViolation(err) {
				return wodomain.ErrDuplicateCategoryCode
			}
			return fmt.Errorf("insert service category: %w", err)
		}
		return nil
	})
}

func (r *ServiceCategoryRepo) GetByID(ctx context.Context, organizationID, categoryID string) (*wodomain.ServiceCategory, error) {
	var out *wodomain.ServiceCategory
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		cat, err := scanServiceCategoryRow(tx.QueryRow(ctx, `
			SELECT id::text, name, code, custom_fields_schema, is_active, created_at
			FROM service_categories
			WHERE id = $1
		`, categoryID), organizationID)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get service category by id: %w", err)
		}
		out = &cat
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ServiceCategoryRepo) Update(ctx context.Context, organizationID string, cat wodomain.ServiceCategory) error {
	schemaJSON, err := marshalJSONMap(cat.CustomFieldsSchema)
	if err != nil {
		return fmt.Errorf("marshal category custom_fields_schema: %w", err)
	}
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var updatedID string
		err := tx.QueryRow(ctx, `
			UPDATE service_categories
			SET name = $2,
				code = $3,
				custom_fields_schema = $4::jsonb,
				is_active = $5
			WHERE id = $1
			RETURNING id::text
		`,
			cat.ID,
			cat.Name,
			strings.ToUpper(strings.TrimSpace(cat.Code)),
			schemaJSON,
			cat.IsActive,
		).Scan(&updatedID)
		if isNoRows(err) {
			return wodomain.ErrServiceCategoryNotFound
		}
		if err != nil {
			if isTenantUniqueViolation(err) {
				return wodomain.ErrDuplicateCategoryCode
			}
			return fmt.Errorf("update service category: %w", err)
		}
		return nil
	})
}

func (r *ServiceCategoryRepo) List(ctx context.Context, organizationID string, filter woapp.ServiceCategoryListFilter) (woapp.ServiceCategoryListResult, error) {
	limit := normalizePageLimit(filter.Limit)
	result := woapp.ServiceCategoryListResult{Items: []wodomain.ServiceCategory{}}

	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var (
			conds []string
			args  []any
			idx   = 1
		)
		if filter.IsActive != nil {
			conds = append(conds, fmt.Sprintf("is_active = $%d", idx))
			args = append(args, *filter.IsActive)
			idx++
		}
		if q := strings.TrimSpace(filter.Query); q != "" {
			conds = append(conds, fmt.Sprintf("(name ILIKE $%d OR code ILIKE $%d)", idx, idx))
			args = append(args, "%"+q+"%")
			idx++
		}
		if cursor := strings.TrimSpace(filter.Cursor); cursor != "" {
			var cursorCreatedAt time.Time
			err := tx.QueryRow(ctx, `SELECT created_at FROM service_categories WHERE id = $1`, cursor).Scan(&cursorCreatedAt)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("resolve service category cursor: %w", err)
			}
			conds = append(conds, fmt.Sprintf("(created_at < $%d OR (created_at = $%d AND id::text > $%d))", idx, idx, idx+1))
			args = append(args, cursorCreatedAt, cursor)
			idx += 2
		}

		query := `SELECT id::text, name, code, custom_fields_schema, is_active, created_at FROM service_categories`
		if len(conds) > 0 {
			query += " WHERE " + strings.Join(conds, " AND ")
		}
		query += fmt.Sprintf(" ORDER BY created_at DESC, id ASC LIMIT $%d", idx)
		args = append(args, limit+1)

		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("list service categories: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		items := make([]wodomain.ServiceCategory, 0, limit)
		for rows.Next() {
			cat, err := scanServiceCategoryRow(rows, organizationID)
			if err != nil {
				return fmt.Errorf("scan service category: %w", err)
			}
			items = append(items, cat)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate service categories: %w", err)
		}

		if len(items) > limit {
			result.HasMore = true
			items = items[:limit]
			result.NextCursor = items[len(items)-1].ID
		}
		result.Items = items
		return nil
	})
	if err != nil {
		return woapp.ServiceCategoryListResult{}, err
	}
	return result, nil
}

func (r *ServiceCategoryRepo) GetByIdempotencyKey(ctx context.Context, organizationID, key string) (*wodomain.ServiceCategory, error) {
	r.mu.RLock()
	catID, ok := r.idem[organizationID+"|"+key]
	r.mu.RUnlock()
	if !ok {
		return nil, nil
	}
	return r.GetByID(ctx, organizationID, catID)
}

func (r *ServiceCategoryRepo) SaveIdempotencyKey(_ context.Context, organizationID, key, categoryID string) error {
	r.mu.Lock()
	r.idem[organizationID+"|"+key] = categoryID
	r.mu.Unlock()
	return nil
}

func scanServiceCategoryRow(row tenant.Row, organizationID string) (wodomain.ServiceCategory, error) {
	var (
		cat       wodomain.ServiceCategory
		rawSchema []byte
	)
	if err := row.Scan(
		&cat.ID,
		&cat.Name,
		&cat.Code,
		&rawSchema,
		&cat.IsActive,
		&cat.CreatedAt,
	); err != nil {
		return wodomain.ServiceCategory{}, err
	}
	schemaMap, err := unmarshalJSONMap(rawSchema)
	if err != nil {
		return wodomain.ServiceCategory{}, fmt.Errorf("unmarshal custom_fields_schema: %w", err)
	}
	cat.OrganizationID = organizationID
	cat.CustomFieldsSchema = schemaMap
	cat.UpdatedAt = cat.CreatedAt
	return cat, nil
}

// ============================================================================
// WorkOrderRepo (tenant schema: work_orders, reference_sequences, payments)
// ============================================================================

// WorkOrderRepo implements workorders/application.WorkOrderRepository inside tenant-scoped transactions
// with atomic reference_sequences and SQL optimistic concurrency control.
type WorkOrderRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewWorkOrderRepo constructs a PostgreSQL-backed tenant-scoped WorkOrderRepo.
func NewWorkOrderRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *WorkOrderRepo {
	return &WorkOrderRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
	}
}

// NextSequence atomically increments reference_sequences for (entityType, scopeKey) inside the tenant transaction.
func (r *WorkOrderRepo) NextSequence(ctx context.Context, organizationID, entityType, scopeKey string) (int64, error) {
	var nextVal int64
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.QueryRow(ctx, tenant.AtomicReferenceSequenceSQL, entityType, scopeKey).Scan(&nextVal); err != nil {
			return fmt.Errorf("increment reference sequence (%s, %s): %w", entityType, scopeKey, err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return nextVal, nil
}

// NextReferenceID atomically generates a formatted human-readable reference ID via tenant.NextReferenceID.
func (r *WorkOrderRepo) NextReferenceID(ctx context.Context, organizationID, entityType string, format tenant.ReferenceFormat) (string, error) {
	var refID string
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var err error
		refID, err = tenant.NextReferenceID(ctx, tx, entityType, format)
		return err
	})
	if err != nil {
		return "", err
	}
	return refID, nil
}

func (r *WorkOrderRepo) Create(ctx context.Context, organizationID string, wo wodomain.WorkOrder) error {
	customJSON, err := marshalJSONMap(wo.CustomFields)
	if err != nil {
		return fmt.Errorf("marshal work order custom_fields: %w", err)
	}
	err = withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
			INSERT INTO work_orders (
				id, reference_id, customer_id, category_id, assigned_technician_id,
				status, payment_status, whatsapp_mode,
				item_name, brand, model, serial_number, reported_issue, notes,
				custom_fields, agreed_amount_minor, currency_code, version,
				created_by, created_at, updated_at, promised_on, status_changed_at
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8,
				$9, $10, $11, $12, $13, $14,
				$15::jsonb, $16, $17, $18,
				$19, $20, $21, NULLIF($22::text, '')::date, $20
			)
		`,
			wo.ID,
			wo.ReferenceID,
			wo.CustomerID,
			wo.CategoryID,
			nullableUUID(wo.AssignedTechnicianID),
			string(wo.Status),
			string(wo.PaymentStatus),
			string(wo.WhatsAppMode),
			wo.ItemName,
			tenantNullString(wo.Brand),
			tenantNullString(wo.Model),
			tenantNullString(wo.SerialNumber),
			wo.ReportedIssue,
			tenantNullString(wo.Notes),
			customJSON,
			wo.AgreedAmountMinor,
			strings.ToUpper(strings.TrimSpace(wo.CurrencyCode)),
			wo.Version,
			uuidOrZero(wo.CreatedBy),
			wo.CreatedAt.UTC(),
			wo.UpdatedAt.UTC(),
			wo.PromisedOn,
		); err != nil {
			return err
		}
		return saveHistory(ctx, tx, wo)
	})
	if err != nil {
		return fmt.Errorf("insert work order: %w", err)
	}
	return nil
}

func (r *WorkOrderRepo) GetByID(ctx context.Context, organizationID, workOrderID string) (*wodomain.WorkOrder, error) {
	var out *wodomain.WorkOrder
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		wo, err := scanWorkOrderRow(tx.QueryRow(ctx, `
			SELECT w.id::text, w.reference_id, w.customer_id::text, w.category_id::text, w.assigned_technician_id::text,
				w.status, w.payment_status, w.whatsapp_mode,
				w.item_name, w.brand, w.model, w.serial_number, w.reported_issue, w.notes,
				w.custom_fields, w.agreed_amount_minor,
				COALESCE((SELECT SUM(p.amount_minor) FROM payments p WHERE p.work_order_id = w.id), 0) AS paid_amount_minor,
				w.currency_code, w.version, w.created_by::text, w.created_at, w.updated_at,
				COALESCE(to_char(w.promised_on, 'YYYY-MM-DD'), '')
			FROM work_orders w
			WHERE w.id = $1
		`, workOrderID), organizationID)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get work order by id: %w", err)
		}
		if wo.AssignedTechnicianID != "" {
			err := tx.QueryRow(ctx, `SELECT full_name FROM platform.users WHERE id = $1`, wo.AssignedTechnicianID).Scan(&wo.AssignedTechnicianName)
			if err != nil && !isNoRows(err) {
				return fmt.Errorf("load technician name: %w", err)
			}
		}
		if wo.History, err = loadHistory(ctx, tx, wo.ID); err != nil {
			return err
		}
		out = &wo
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateWithVersion enforces optimistic concurrency in SQL (WHERE id = $1 AND version = $2),
// returning wodomain.ErrVersionConflict when the row exists at a different version.
func (r *WorkOrderRepo) UpdateWithVersion(ctx context.Context, organizationID string, wo wodomain.WorkOrder, expectedVersion int) error {
	customJSON, err := marshalJSONMap(wo.CustomFields)
	if err != nil {
		return fmt.Errorf("marshal work order custom_fields: %w", err)
	}
	err = withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var updatedID string
		err := tx.QueryRow(ctx, `
			UPDATE work_orders
			SET assigned_technician_id = $3,
				status = $4,
				payment_status = $5,
				whatsapp_mode = $6,
				item_name = $7,
				brand = $8,
				model = $9,
				serial_number = $10,
				reported_issue = $11,
				notes = $12,
				custom_fields = $13::jsonb,
				agreed_amount_minor = $14,
				currency_code = $15,
				promised_on = NULLIF($17::text, '')::date,
				status_changed_at = CASE WHEN status <> $4 THEN $16 ELSE status_changed_at END,
				version = version + 1,
				updated_at = $16
			WHERE id = $1 AND version = $2
			RETURNING id::text
		`,
			wo.ID,
			expectedVersion,
			nullableUUID(wo.AssignedTechnicianID),
			string(wo.Status),
			string(wo.PaymentStatus),
			string(wo.WhatsAppMode),
			wo.ItemName,
			tenantNullString(wo.Brand),
			tenantNullString(wo.Model),
			tenantNullString(wo.SerialNumber),
			wo.ReportedIssue,
			tenantNullString(wo.Notes),
			customJSON,
			wo.AgreedAmountMinor,
			strings.ToUpper(strings.TrimSpace(wo.CurrencyCode)),
			wo.UpdatedAt.UTC(),
			wo.PromisedOn,
		).Scan(&updatedID)
		if isNoRows(err) {
			var existingID string
			checkErr := tx.QueryRow(ctx, `SELECT id::text FROM work_orders WHERE id = $1`, wo.ID).Scan(&existingID)
			if isNoRows(checkErr) {
				return wodomain.ErrWorkOrderNotFound
			}
			if checkErr != nil {
				return fmt.Errorf("verify work order existence: %w", checkErr)
			}
			return wodomain.ErrVersionConflict
		}
		if err != nil {
			return fmt.Errorf("update work order with version: %w", err)
		}
		return saveHistory(ctx, tx, wo)
	})
	if err != nil {
		return err
	}
	return nil
}

func (r *WorkOrderRepo) List(ctx context.Context, organizationID string, filter woapp.WorkOrderListFilter) (woapp.WorkOrderListResult, error) {
	limit := normalizePageLimit(filter.Limit)
	result := woapp.WorkOrderListResult{Items: []wodomain.WorkOrder{}}

	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var (
			conds []string
			args  []any
			idx   = 1
		)
		if filter.Status != "" {
			conds = append(conds, fmt.Sprintf("w.status = $%d", idx))
			args = append(args, string(filter.Status))
			idx++
		}
		if filter.PaymentStatus != "" {
			conds = append(conds, fmt.Sprintf("w.payment_status = $%d", idx))
			args = append(args, string(filter.PaymentStatus))
			idx++
		}
		if strings.TrimSpace(filter.CustomerID) != "" {
			conds = append(conds, fmt.Sprintf("w.customer_id = $%d", idx))
			args = append(args, strings.TrimSpace(filter.CustomerID))
			idx++
		}
		if strings.TrimSpace(filter.CategoryID) != "" {
			conds = append(conds, fmt.Sprintf("w.category_id = $%d", idx))
			args = append(args, strings.TrimSpace(filter.CategoryID))
			idx++
		}
		if strings.TrimSpace(filter.AssignedTechnicianID) != "" {
			conds = append(conds, fmt.Sprintf("w.assigned_technician_id = $%d", idx))
			args = append(args, strings.TrimSpace(filter.AssignedTechnicianID))
			idx++
		}
		if q := strings.TrimSpace(filter.Query); q != "" {
			// The customer's name, and their number in any format or its last few digits, also find the order.
			customerMatch := fmt.Sprintf("c.full_name ILIKE $%d", idx)
			args = append(args, "%"+q+"%")
			phoneIdx := 0
			if pq, ok := custapp.ParsePhoneQuery(q); ok {
				phoneIdx = idx + 1
				customerMatch += fmt.Sprintf(" OR regexp_replace(c.phone_e164, '[^0-9]', '', 'g') LIKE $%d", phoneIdx)
				args = append(args, pq.LikePattern())
			}
			conds = append(conds, fmt.Sprintf(
				"(w.reference_id ILIKE $%d OR w.item_name ILIKE $%d OR COALESCE(w.brand, '') ILIKE $%d OR COALESCE(w.model, '') ILIKE $%d OR COALESCE(w.serial_number, '') ILIKE $%d OR w.reported_issue ILIKE $%d OR EXISTS (SELECT 1 FROM customers c WHERE c.id = w.customer_id AND (%s)))",
				idx, idx, idx, idx, idx, idx, customerMatch,
			))
			idx++
			if phoneIdx != 0 {
				idx++
			}
		}
		if cursor := strings.TrimSpace(filter.Cursor); cursor != "" {
			var cursorCreatedAt time.Time
			err := tx.QueryRow(ctx, `SELECT created_at FROM work_orders WHERE id = $1`, cursor).Scan(&cursorCreatedAt)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("resolve work order cursor: %w", err)
			}
			conds = append(conds, fmt.Sprintf("(w.created_at < $%d OR (w.created_at = $%d AND w.id::text > $%d))", idx, idx, idx+1))
			args = append(args, cursorCreatedAt, cursor)
			idx += 2
		}

		query := `
			SELECT w.id::text, w.reference_id, w.customer_id::text, w.category_id::text, w.assigned_technician_id::text,
				w.status, w.payment_status, w.whatsapp_mode,
				w.item_name, w.brand, w.model, w.serial_number, w.reported_issue, w.notes,
				w.custom_fields, w.agreed_amount_minor,
				COALESCE((SELECT SUM(p.amount_minor) FROM payments p WHERE p.work_order_id = w.id), 0) AS paid_amount_minor,
				w.currency_code, w.version, w.created_by::text, w.created_at, w.updated_at,
				COALESCE(to_char(w.promised_on, 'YYYY-MM-DD'), '')
			FROM work_orders w
		`
		if len(conds) > 0 {
			query += " WHERE " + strings.Join(conds, " AND ")
		}
		query += fmt.Sprintf(" ORDER BY w.created_at DESC, w.id ASC LIMIT $%d", idx)
		args = append(args, limit+1)

		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("list work orders: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		items := make([]wodomain.WorkOrder, 0, limit)
		for rows.Next() {
			wo, err := scanWorkOrderRow(rows, organizationID)
			if err != nil {
				return fmt.Errorf("scan work order: %w", err)
			}
			items = append(items, wo)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate work orders: %w", err)
		}

		if len(items) > limit {
			result.HasMore = true
			items = items[:limit]
			result.NextCursor = items[len(items)-1].ID
		}
		result.Items = items
		return nil
	})
	if err != nil {
		return woapp.WorkOrderListResult{}, err
	}
	return result, nil
}

func (r *WorkOrderRepo) GetCreateIdempotency(ctx context.Context, organizationID, key string) (*wodomain.WorkOrder, error) {
	id, err := requestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeCreateOrder, key, nil)
	if err != nil || id == "" {
		return nil, err
	}
	return r.GetByID(ctx, organizationID, id)
}

func (r *WorkOrderRepo) SaveCreateIdempotency(ctx context.Context, organizationID, key, workOrderID string) error {
	return saveRequestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeCreateOrder, key, workOrderID, nil)
}

// GetTransitionIdempotency returns the order as it is now if this transition was already carried out.
func (r *WorkOrderRepo) GetTransitionIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*wodomain.WorkOrder, error) {
	id, err := requestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeTransition+workOrderID, key, nil)
	if err != nil || id == "" {
		return nil, err
	}
	return r.GetByID(ctx, organizationID, id)
}

func (r *WorkOrderRepo) SaveTransitionIdempotency(ctx context.Context, organizationID, workOrderID, key string, _ wodomain.WorkOrder) error {
	return saveRequestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeTransition+workOrderID, key, workOrderID, nil)
}

// saveHistory stores the order's status changes in the same transaction as the change itself.
// Entries that are already stored are left alone.
func saveHistory(ctx context.Context, tx tenant.Tx, wo wodomain.WorkOrder) error {
	for _, h := range wo.History {
		from := ""
		if h.FromStatus != nil {
			from = string(*h.FromStatus)
		}
		actorType := string(h.ActorType)
		if actorType == "" {
			actorType = string(wodomain.ActorTypeStaff)
		}
		if err := tx.Exec(ctx, `
			INSERT INTO work_order_history (id, work_order_id, from_status, to_status, action, actor_user_id, actor_type, reason, notes, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING`,
			h.ID, wo.ID, tenantNullString(from), string(h.ToStatus), string(h.Action), nullableUUID(h.ActorUserID),
			actorType, h.Reason, h.Notes, h.CreatedAt.UTC(),
		); err != nil {
			return fmt.Errorf("save work order history: %w", err)
		}
	}
	return nil
}

func loadHistory(ctx context.Context, tx tenant.Tx, workOrderID string) ([]wodomain.TransitionRecord, error) {
	var out []wodomain.TransitionRecord
	err := queryRows(ctx, tx, func(row tenant.Row) error {
		var (
			h                  wodomain.TransitionRecord
			from               string
			to, action, atType string
		)
		if err := row.Scan(&h.ID, &from, &to, &action, &h.ActorUserID, &h.ActorName, &atType, &h.Reason, &h.Notes, &h.CreatedAt); err != nil {
			return err
		}
		if from != "" {
			st := wodomain.Status(from)
			h.FromStatus = &st
		}
		h.ToStatus, h.Action, h.ActorType = wodomain.Status(to), wodomain.Action(action), wodomain.ActorType(atType)
		out = append(out, h)
		return nil
	}, `
		SELECT h.id::text, COALESCE(h.from_status, ''), h.to_status, h.action, COALESCE(h.actor_user_id::text, ''),
			COALESCE(u.full_name, ''), h.actor_type, h.reason, h.notes, h.created_at
		FROM work_order_history h LEFT JOIN platform.users u ON u.id = h.actor_user_id
		WHERE h.work_order_id = $1 ORDER BY h.created_at, h.seq`, workOrderID)
	if err != nil {
		return nil, fmt.Errorf("load work order history: %w", err)
	}
	return out, nil
}

func scanWorkOrderRow(row tenant.Row, organizationID string) (wodomain.WorkOrder, error) {
	var (
		wo              wodomain.WorkOrder
		assignedTech    sql.NullString
		status          string
		paymentStatus   string
		whatsappMode    string
		brand           sql.NullString
		model           sql.NullString
		serialNumber    sql.NullString
		notes           sql.NullString
		rawCustomFields []byte
		agreedMinor     sql.NullInt64
		currencyCode    string
	)
	if err := row.Scan(
		&wo.ID,
		&wo.ReferenceID,
		&wo.CustomerID,
		&wo.CategoryID,
		&assignedTech,
		&status,
		&paymentStatus,
		&whatsappMode,
		&wo.ItemName,
		&brand,
		&model,
		&serialNumber,
		&wo.ReportedIssue,
		&notes,
		&rawCustomFields,
		&agreedMinor,
		&wo.PaidAmountMinor,
		&currencyCode,
		&wo.Version,
		&wo.CreatedBy,
		&wo.CreatedAt,
		&wo.UpdatedAt,
		&wo.PromisedOn,
	); err != nil {
		return wodomain.WorkOrder{}, err
	}
	customMap, err := unmarshalJSONMap(rawCustomFields)
	if err != nil {
		return wodomain.WorkOrder{}, fmt.Errorf("unmarshal work order custom_fields: %w", err)
	}
	wo.OrganizationID = organizationID
	wo.AssignedTechnicianID = assignedTech.String
	wo.Status = wodomain.Status(status)
	wo.PaymentStatus = wodomain.PaymentStatus(paymentStatus)
	wo.WhatsAppMode = wodomain.WhatsAppMode(whatsappMode)
	wo.Brand = brand.String
	wo.Model = model.String
	wo.SerialNumber = serialNumber.String
	wo.Notes = notes.String
	wo.CustomFields = customMap
	if agreedMinor.Valid {
		wo.AgreedAmountMinor = agreedMinor.Int64
	}
	wo.CurrencyCode = strings.TrimSpace(currencyCode)
	return wo, nil
}

// ============================================================================
// InspectionRepo (tenant schema: inspections)
// ============================================================================

// InspectionRepo implements workorders/application.InspectionRepository inside tenant-scoped transactions.
type InspectionRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewInspectionRepo constructs a PostgreSQL-backed tenant-scoped InspectionRepo.
func NewInspectionRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *InspectionRepo {
	return &InspectionRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
	}
}

func (r *InspectionRepo) Create(ctx context.Context, organizationID string, ins wodomain.Inspection) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var estCompletion any
		if ins.EstimatedCompletionAt != nil {
			estCompletion = ins.EstimatedCompletionAt.UTC()
		}
		err := tx.Exec(ctx, `
			INSERT INTO inspections (
				id, work_order_id, physical_condition, findings, diagnostic_notes, reason,
				repair_feasible, assigned_technician_id, estimated_completion_at,
				recorded_by, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		`,
			ins.ID,
			ins.WorkOrderID,
			ins.PhysicalCondition,
			ins.Findings,
			tenantNullString(ins.DiagnosticNotes),
			tenantNullString(ins.Reason),
			ins.RepairFeasible,
			nullableUUID(ins.AssignedTechnicianID),
			estCompletion,
			uuidOrZero(ins.RecordedBy),
			ins.CreatedAt.UTC(),
		)
		if err != nil {
			return fmt.Errorf("insert inspection: %w", err)
		}
		return nil
	})
}

func (r *InspectionRepo) ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]wodomain.Inspection, error) {
	items := []wodomain.Inspection{}
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, work_order_id::text, physical_condition, findings, diagnostic_notes, reason,
				repair_feasible, assigned_technician_id::text, estimated_completion_at,
				recorded_by::text, created_at
			FROM inspections
			WHERE work_order_id = $1
			ORDER BY created_at ASC, id ASC
		`, workOrderID)
		if err != nil {
			return fmt.Errorf("list inspections by work order: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		for rows.Next() {
			var (
				ins             wodomain.Inspection
				diagnosticNotes sql.NullString
				reason          sql.NullString
				assignedTech    sql.NullString
				estCompletion   sql.NullTime
			)
			if err := rows.Scan(
				&ins.ID,
				&ins.WorkOrderID,
				&ins.PhysicalCondition,
				&ins.Findings,
				&diagnosticNotes,
				&reason,
				&ins.RepairFeasible,
				&assignedTech,
				&estCompletion,
				&ins.RecordedBy,
				&ins.CreatedAt,
			); err != nil {
				return fmt.Errorf("scan inspection: %w", err)
			}
			ins.OrganizationID = organizationID
			ins.DiagnosticNotes = diagnosticNotes.String
			ins.Reason = reason.String
			ins.AssignedTechnicianID = assignedTech.String
			if estCompletion.Valid {
				t := estCompletion.Time.UTC()
				ins.EstimatedCompletionAt = &t
			}
			items = append(items, ins)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (r *InspectionRepo) GetIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*wodomain.Inspection, error) {
	id, err := requestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeInspection+workOrderID, key, nil)
	if err != nil || id == "" {
		return nil, err
	}
	all, err := r.ListByWorkOrder(ctx, organizationID, workOrderID)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, nil
}

func (r *InspectionRepo) SaveIdempotency(ctx context.Context, organizationID, workOrderID, key string, ins wodomain.Inspection) error {
	return saveRequestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeInspection+workOrderID, key, ins.ID, nil)
}

// ============================================================================
// QuotationRepo (tenant schema: quotations)
// ============================================================================

// QuotationRepo implements workorders/application.QuotationRepository inside tenant-scoped transactions.
type QuotationRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewQuotationRepo constructs a PostgreSQL-backed tenant-scoped QuotationRepo.
func NewQuotationRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *QuotationRepo {
	return &QuotationRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
	}
}

func (r *QuotationRepo) Create(ctx context.Context, organizationID string, q wodomain.Quotation) error {
	lines, err := encodeQuotationLines(q.LineItems)
	if err != nil {
		return err
	}
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		version := q.Version
		if version <= 0 {
			// Atomically serialize on work order, supersede prior DRAFT/SENT, and allocate next version.
			var lockedWO string
			if err := tx.QueryRow(ctx, `SELECT id::text FROM work_orders WHERE id = $1 FOR UPDATE`, q.WorkOrderID).Scan(&lockedWO); err != nil {
				if isNoRows(err) {
					return wodomain.ErrWorkOrderNotFound
				}
				return fmt.Errorf("lock work order for quotation version: %w", err)
			}
			if err := tx.Exec(ctx, `
				UPDATE quotations
				SET status = 'SUPERSEDED'
				WHERE work_order_id = $1 AND status IN ('DRAFT', 'SENT')
			`, q.WorkOrderID); err != nil {
				return fmt.Errorf("supersede open quotations: %w", err)
			}
			if err := tx.QueryRow(ctx, `
				SELECT COALESCE(MAX(version), 0) + 1 FROM quotations WHERE work_order_id = $1
			`, q.WorkOrderID).Scan(&version); err != nil {
				return fmt.Errorf("compute next quotation version: %w", err)
			}
		}

		var expiresAt any
		if q.ExpiresAt != nil {
			expiresAt = q.ExpiresAt.UTC()
		}
		var decidedAt any
		if q.DecidedAt != nil {
			decidedAt = q.DecidedAt.UTC()
		}

		err := tx.Exec(ctx, `
			INSERT INTO quotations (
				id, work_order_id, version, status,
				service_charge_minor, parts_charge_minor, discount_minor, tax_minor, total_minor,
				currency_code, diagnosis, notes, expires_at,
				decision_source, decided_by, decided_at,
				created_by, created_at, line_items
			) VALUES (
				$1, $2, $3, $4,
				$5, $6, $7, $8, $9,
				$10, $11, $12, $13,
				$14, $15, $16,
				$17, $18, $19::jsonb
			)
		`,
			q.ID,
			q.WorkOrderID,
			version,
			string(q.Status),
			q.ServiceChargeMinor,
			q.PartsChargeMinor,
			q.DiscountMinor,
			q.TaxMinor,
			q.TotalMinor,
			strings.ToUpper(strings.TrimSpace(q.CurrencyCode)),
			q.Diagnosis,
			tenantNullString(q.Notes),
			expiresAt,
			tenantNullString(string(q.DecisionSource)),
			nullableUUID(q.DecidedBy),
			decidedAt,
			uuidOrZero(q.CreatedBy),
			q.CreatedAt.UTC(),
			lines,
		)
		if err != nil {
			return fmt.Errorf("insert quotation: %w", err)
		}
		return nil
	})
}

func (r *QuotationRepo) GetByID(ctx context.Context, organizationID, quotationID string) (*wodomain.Quotation, error) {
	var out *wodomain.Quotation
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		q, err := scanQuotationRow(tx.QueryRow(ctx, `
			SELECT id::text, work_order_id::text, version, status,
				service_charge_minor, parts_charge_minor, discount_minor, tax_minor, total_minor,
				currency_code, diagnosis, notes, expires_at,
				decision_source, decided_by::text, decided_at,
				created_by::text, created_at, line_items
			FROM quotations
			WHERE id = $1
		`, quotationID), organizationID)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get quotation by id: %w", err)
		}
		out = &q
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *QuotationRepo) Update(ctx context.Context, organizationID string, q wodomain.Quotation) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var expiresAt any
		if q.ExpiresAt != nil {
			expiresAt = q.ExpiresAt.UTC()
		}
		var decidedAt any
		if q.DecidedAt != nil {
			decidedAt = q.DecidedAt.UTC()
		}

		var updatedID string
		err := tx.QueryRow(ctx, `
			UPDATE quotations
			SET status = $2,
				service_charge_minor = $3,
				parts_charge_minor = $4,
				discount_minor = $5,
				tax_minor = $6,
				total_minor = $7,
				currency_code = $8,
				diagnosis = $9,
				notes = $10,
				expires_at = $11,
				decision_source = $12,
				decided_by = $13,
				decided_at = $14
			WHERE id = $1
			RETURNING id::text
		`,
			q.ID,
			string(q.Status),
			q.ServiceChargeMinor,
			q.PartsChargeMinor,
			q.DiscountMinor,
			q.TaxMinor,
			q.TotalMinor,
			strings.ToUpper(strings.TrimSpace(q.CurrencyCode)),
			q.Diagnosis,
			tenantNullString(q.Notes),
			expiresAt,
			tenantNullString(string(q.DecisionSource)),
			nullableUUID(q.DecidedBy),
			decidedAt,
		).Scan(&updatedID)
		if isNoRows(err) {
			return wodomain.ErrQuotationNotFound
		}
		if err != nil {
			return fmt.Errorf("update quotation: %w", err)
		}
		if q.Status == wodomain.QuotationStatusApproved {
			// Only one approved price counts: the one the customer agreed to last.
			if err := tx.Exec(ctx, `
				UPDATE quotations SET status = 'SUPERSEDED'
				WHERE work_order_id = $1 AND id <> $2 AND status = 'APPROVED'`, q.WorkOrderID, q.ID); err != nil {
				return fmt.Errorf("supersede earlier approved quotation: %w", err)
			}
		}
		return nil
	})
}

func (r *QuotationRepo) ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]wodomain.Quotation, error) {
	items := []wodomain.Quotation{}
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, work_order_id::text, version, status,
				service_charge_minor, parts_charge_minor, discount_minor, tax_minor, total_minor,
				currency_code, diagnosis, notes, expires_at,
				decision_source, decided_by::text, decided_at,
				created_by::text, created_at, line_items
			FROM quotations
			WHERE work_order_id = $1
			ORDER BY version ASC
		`, workOrderID)
		if err != nil {
			return fmt.Errorf("list quotations by work order: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		for rows.Next() {
			q, err := scanQuotationRow(rows, organizationID)
			if err != nil {
				return fmt.Errorf("scan quotation: %w", err)
			}
			items = append(items, q)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// SupersedeOpenByWorkOrder atomically locks the work order, marks all prior DRAFT/SENT quotations
// as SUPERSEDED, and returns the next sequential version number in the same tenant transaction.
func (r *QuotationRepo) SupersedeOpenByWorkOrder(ctx context.Context, organizationID, workOrderID string) (int, error) {
	var nextVersion int
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var lockedWO string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM work_orders WHERE id = $1 FOR UPDATE`, workOrderID).Scan(&lockedWO); err != nil {
			if isNoRows(err) {
				return wodomain.ErrWorkOrderNotFound
			}
			return fmt.Errorf("lock work order for quotation supersede: %w", err)
		}

		if err := tx.Exec(ctx, `
			UPDATE quotations
			SET status = 'SUPERSEDED'
			WHERE work_order_id = $1 AND status IN ('DRAFT', 'SENT')
		`, workOrderID); err != nil {
			return fmt.Errorf("supersede open quotations: %w", err)
		}

		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(MAX(version), 0) + 1
			FROM quotations
			WHERE work_order_id = $1
		`, workOrderID).Scan(&nextVersion); err != nil {
			return fmt.Errorf("compute next quotation version: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return nextVersion, nil
}

func (r *QuotationRepo) GetCreateIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*wodomain.Quotation, error) {
	id, err := requestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeQuotation+workOrderID, key, nil)
	if err != nil || id == "" {
		return nil, err
	}
	return r.GetByID(ctx, organizationID, id)
}

func (r *QuotationRepo) SaveCreateIdempotency(ctx context.Context, organizationID, workOrderID, key, quotationID string) error {
	return saveRequestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeQuotation+workOrderID, key, quotationID, nil)
}

func (r *QuotationRepo) GetResponseIdempotency(ctx context.Context, organizationID, quotationID, key string) (*wodomain.QuotationResponseRecord, error) {
	var rec wodomain.QuotationResponseRecord
	id, err := requestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeQuoteResponse+quotationID, key, &rec)
	if err != nil || id == "" {
		return nil, err
	}
	return &rec, nil
}

func (r *QuotationRepo) SaveResponseIdempotency(ctx context.Context, organizationID, quotationID, key string, rec wodomain.QuotationResponseRecord) error {
	return saveRequestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeQuoteResponse+quotationID, key, rec.ID, rec)
}

// quotationLine is how one line of a quotation is stored.
type quotationLine struct {
	ID             string `json:"id"`
	Description    string `json:"description"`
	Quantity       int    `json:"quantity"`
	UnitPriceMinor int64  `json:"unit_price_minor"`
	LineTotalMinor int64  `json:"line_total_minor"`
}

func encodeQuotationLines(items []wodomain.QuotationLineItem) (string, error) {
	out := make([]quotationLine, 0, len(items))
	for _, it := range items {
		out = append(out, quotationLine{it.ID, it.Description, it.Quantity, it.UnitPriceMinor, it.LineTotalMinor})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("encode quotation lines: %w", err)
	}
	return string(b), nil
}

func decodeQuotationLines(raw []byte, currency string) ([]wodomain.QuotationLineItem, error) {
	var stored []quotationLine
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("decode quotation lines: %w", err)
	}
	out := make([]wodomain.QuotationLineItem, 0, len(stored))
	for _, l := range stored {
		out = append(out, wodomain.QuotationLineItem{
			ID: l.ID, Description: l.Description, Quantity: l.Quantity,
			UnitPriceMinor: l.UnitPriceMinor, LineTotalMinor: l.LineTotalMinor, CurrencyCode: currency,
		})
	}
	return out, nil
}

func scanQuotationRow(row tenant.Row, organizationID string) (wodomain.Quotation, error) {
	var (
		q              wodomain.Quotation
		status         string
		currencyCode   string
		notes          sql.NullString
		expiresAt      sql.NullTime
		decisionSource sql.NullString
		decidedBy      sql.NullString
		decidedAt      sql.NullTime
		lines          []byte
	)
	if err := row.Scan(
		&q.ID,
		&q.WorkOrderID,
		&q.Version,
		&status,
		&q.ServiceChargeMinor,
		&q.PartsChargeMinor,
		&q.DiscountMinor,
		&q.TaxMinor,
		&q.TotalMinor,
		&currencyCode,
		&q.Diagnosis,
		&notes,
		&expiresAt,
		&decisionSource,
		&decidedBy,
		&decidedAt,
		&q.CreatedBy,
		&q.CreatedAt,
		&lines,
	); err != nil {
		return wodomain.Quotation{}, err
	}
	q.OrganizationID = organizationID
	q.Status = wodomain.QuotationStatus(status)
	// The total is the stored truth; the subtotal follows from it.
	q.SubtotalMinor = q.TotalMinor - q.TaxMinor + q.DiscountMinor
	q.CurrencyCode = strings.TrimSpace(currencyCode)
	var err error
	if q.LineItems, err = decodeQuotationLines(lines, q.CurrencyCode); err != nil {
		return wodomain.Quotation{}, err
	}
	q.Notes = notes.String
	if expiresAt.Valid {
		t := expiresAt.Time.UTC()
		q.ExpiresAt = &t
	}
	if decisionSource.Valid {
		q.DecisionSource = wodomain.DecisionSource(decisionSource.String)
	}
	q.DecidedBy = decidedBy.String
	if decidedAt.Valid {
		t := decidedAt.Time.UTC()
		q.DecidedAt = &t
	}
	return q, nil
}

// ============================================================================
// HandoverRepo (tenant schema: handovers)
// ============================================================================

// HandoverRepo implements workorders/application.HandoverRepository inside tenant-scoped transactions.
type HandoverRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewHandoverRepo constructs a PostgreSQL-backed tenant-scoped HandoverRepo.
func NewHandoverRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *HandoverRepo {
	return &HandoverRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
	}
}

func mapHandoverTypeToDB(t wodomain.HandoverType) string {
	return string(t)
}

func (r *HandoverRepo) Create(ctx context.Context, organizationID string, h wodomain.Handover) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var existingID string
		err := tx.QueryRow(ctx, `SELECT id::text FROM handovers WHERE work_order_id = $1 LIMIT 1`, h.WorkOrderID).Scan(&existingID)
		if err == nil {
			return wodomain.ErrHandoverAlreadyRecorded
		}
		if !isNoRows(err) {
			return fmt.Errorf("check existing handover: %w", err)
		}

		err = tx.Exec(ctx, `
			INSERT INTO handovers (
				id, work_order_id, handover_type, recipient_name,
				customer_acknowledged, notes, handed_over_by, handed_over_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`,
			h.ID,
			h.WorkOrderID,
			mapHandoverTypeToDB(h.HandoverType),
			h.RecipientName,
			h.CustomerAcknowledged,
			tenantNullString(h.Notes),
			uuidOrZero(h.HandedOverBy),
			h.HandedOverAt.UTC(),
		)
		if err != nil {
			if isTenantUniqueViolation(err) {
				return wodomain.ErrHandoverAlreadyRecorded
			}
			return fmt.Errorf("insert handover: %w", err)
		}
		return nil
	})
}

func (r *HandoverRepo) GetByWorkOrder(ctx context.Context, organizationID, workOrderID string) (*wodomain.Handover, error) {
	var out *wodomain.Handover
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var (
			h            wodomain.Handover
			handoverType string
			notes        sql.NullString
		)
		err := tx.QueryRow(ctx, `
			SELECT id::text, work_order_id::text, handover_type, recipient_name,
				customer_acknowledged, notes, handed_over_by::text, handed_over_at
			FROM handovers
			WHERE work_order_id = $1
			ORDER BY handed_over_at DESC
			LIMIT 1
		`, workOrderID).Scan(
			&h.ID,
			&h.WorkOrderID,
			&handoverType,
			&h.RecipientName,
			&h.CustomerAcknowledged,
			&notes,
			&h.HandedOverBy,
			&h.HandedOverAt,
		)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get handover by work order: %w", err)
		}
		h.OrganizationID = organizationID
		h.HandoverType = wodomain.HandoverType(handoverType)
		h.Notes = notes.String
		out = &h
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *HandoverRepo) GetIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*wodomain.Handover, error) {
	id, err := requestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeHandover+workOrderID, key, nil)
	if err != nil || id == "" {
		return nil, err
	}
	return r.GetByWorkOrder(ctx, organizationID, workOrderID)
}

func (r *HandoverRepo) SaveIdempotency(ctx context.Context, organizationID, workOrderID, key string, h wodomain.Handover) error {
	return saveRequestResult(ctx, r.starter, r.schemaLookup, organizationID, scopeHandover+workOrderID, key, h.ID, nil)
}

// ============================================================================
// PaymentRepo (tenant schema: payments)
// ============================================================================

// PaymentRepo implements payments/application.PaymentRepository inside tenant-scoped transactions
// with SQL idempotency_key uniqueness enforcement.
type PaymentRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewPaymentRepo constructs a PostgreSQL-backed tenant-scoped PaymentRepo.
func NewPaymentRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *PaymentRepo {
	return &PaymentRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
	}
}

func (r *PaymentRepo) Create(ctx context.Context, organizationID string, p paydomain.Payment) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `
			INSERT INTO payments (
				id, work_order_id, amount_minor, currency_code,
				method, reference, idempotency_key, recorded_by, recorded_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (idempotency_key) DO NOTHING
			RETURNING id::text
		`,
			p.ID,
			p.WorkOrderID,
			p.AmountMinor,
			strings.ToUpper(strings.TrimSpace(p.CurrencyCode)),
			string(p.Method),
			tenantNullString(p.Reference),
			p.IdempotencyKey,
			uuidOrZero(p.RecordedBy),
			p.RecordedAt.UTC(),
		).Scan(&id)
		if isNoRows(err) {
			return paydomain.ErrIdempotencyKeyReused
		}
		if err != nil {
			return fmt.Errorf("insert payment: %w", err)
		}
		return nil
	})
}

func (r *PaymentRepo) GetByIdempotencyKey(ctx context.Context, organizationID, workOrderID, key string) (*paydomain.Payment, error) {
	var out *paydomain.Payment
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		p, err := scanPaymentRow(tx.QueryRow(ctx, `
			SELECT id::text, work_order_id::text, amount_minor, currency_code,
				method, reference, idempotency_key, recorded_by::text, recorded_at
			FROM payments
			WHERE work_order_id = $1 AND idempotency_key = $2
			LIMIT 1
		`, workOrderID, key), organizationID)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get payment by idempotency key: %w", err)
		}
		out = &p
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *PaymentRepo) ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]paydomain.Payment, error) {
	items := []paydomain.Payment{}
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, work_order_id::text, amount_minor, currency_code,
				method, reference, idempotency_key, recorded_by::text, recorded_at
			FROM payments
			WHERE work_order_id = $1
			ORDER BY recorded_at ASC, id ASC
		`, workOrderID)
		if err != nil {
			return fmt.Errorf("list payments by work order: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		for rows.Next() {
			p, err := scanPaymentRow(rows, organizationID)
			if err != nil {
				return fmt.Errorf("scan payment: %w", err)
			}
			items = append(items, p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func scanPaymentRow(row tenant.Row, organizationID string) (paydomain.Payment, error) {
	var (
		p            paydomain.Payment
		currencyCode string
		method       string
		reference    sql.NullString
	)
	if err := row.Scan(
		&p.ID,
		&p.WorkOrderID,
		&p.AmountMinor,
		&currencyCode,
		&method,
		&reference,
		&p.IdempotencyKey,
		&p.RecordedBy,
		&p.RecordedAt,
	); err != nil {
		return paydomain.Payment{}, err
	}
	p.OrganizationID = organizationID
	p.CurrencyCode = strings.TrimSpace(currencyCode)
	p.Method = paydomain.PaymentMethod(method)
	p.Reference = reference.String
	p.PaidAt = p.RecordedAt
	return p, nil
}

// ============================================================================
// TrackingRepo (tenant schema: tracking_tokens)
// ============================================================================

// TrackingRepo implements tracking/application.TrackingRepository inside tenant-scoped transactions
// and supports cross-tenant public token lookup across active READY organizations.
type TrackingRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc

	mu           sync.RWMutex
	manualShares map[string][]trackdomain.ManualShareLog
}

// NewTrackingRepo constructs a PostgreSQL-backed tenant-scoped TrackingRepo.
func NewTrackingRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *TrackingRepo {
	return &TrackingRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
		manualShares: make(map[string][]trackdomain.ManualShareLog),
	}
}

func (r *TrackingRepo) SaveToken(ctx context.Context, token trackdomain.TrackingToken) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, token.OrganizationID, func(ctx context.Context, tx tenant.Tx) error {
		var expiresAt any
		if !token.ExpiresAt.IsZero() {
			expiresAt = token.ExpiresAt.UTC()
		}
		var revokedAt any
		if token.RevokedAt != nil {
			revokedAt = token.RevokedAt.UTC()
		}
		err := tx.Exec(ctx, `
			INSERT INTO tracking_tokens (
				id, work_order_id, token_hash, expires_at, revoked_at, created_by, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (token_hash) DO UPDATE
			SET expires_at = EXCLUDED.expires_at,
				revoked_at = EXCLUDED.revoked_at
		`,
			token.ID,
			token.WorkOrderID,
			token.TokenHash,
			expiresAt,
			revokedAt,
			uuidOrZero(token.CreatedBy),
			token.CreatedAt.UTC(),
		)
		if err != nil {
			return fmt.Errorf("save tracking token: %w", err)
		}
		return nil
	})
}

// GetByTokenHash resolves a hashed public tracking token by scanning active READY organizations
// inside individual tenant-scoped transactions.
func (r *TrackingRepo) GetByTokenHash(ctx context.Context, tokenHash string) (*trackdomain.TrackingToken, error) {
	hash := strings.TrimSpace(tokenHash)
	if hash == "" {
		return nil, nil
	}

	tenants, err := listActiveReadyTenants(ctx, r.starter)
	if err != nil {
		return nil, err
	}

	for _, info := range tenants {
		tctx, err := tenant.WithInfo(ctx, info)
		if err != nil {
			continue
		}
		var found *trackdomain.TrackingToken
		err = tenant.WithTenantTx(tctx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
			var (
				tok       trackdomain.TrackingToken
				expiresAt sql.NullTime
				revokedAt sql.NullTime
			)
			scanErr := tx.QueryRow(ctx, `
				SELECT id::text, work_order_id::text, token_hash, expires_at, revoked_at, created_by::text, created_at
				FROM tracking_tokens
				WHERE token_hash = $1
				LIMIT 1
			`, hash).Scan(
				&tok.ID,
				&tok.WorkOrderID,
				&tok.TokenHash,
				&expiresAt,
				&revokedAt,
				&tok.CreatedBy,
				&tok.CreatedAt,
			)
			if isNoRows(scanErr) {
				return nil
			}
			if scanErr != nil {
				return fmt.Errorf("lookup tracking token in %s: %w", info.SchemaName, scanErr)
			}
			tok.OrganizationID = info.OrganizationID
			if expiresAt.Valid {
				tok.ExpiresAt = expiresAt.Time.UTC()
			}
			if revokedAt.Valid {
				t := revokedAt.Time.UTC()
				tok.RevokedAt = &t
			}
			found = &tok
			return nil
		})
		if err != nil {
			return nil, err
		}
		if found != nil {
			return found, nil
		}
	}
	return nil, nil
}

// FindByTokenHash is an alias for GetByTokenHash for callers resolving public tracking tokens.
func (r *TrackingRepo) FindByTokenHash(ctx context.Context, tokenHash string) (*trackdomain.TrackingToken, error) {
	return r.GetByTokenHash(ctx, tokenHash)
}

func (r *TrackingRepo) RevokeActiveForWorkOrder(ctx context.Context, organizationID, workOrderID string, revokedAt time.Time) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
			UPDATE tracking_tokens
			SET revoked_at = $2
			WHERE work_order_id = $1 AND revoked_at IS NULL
		`, workOrderID, revokedAt.UTC()); err != nil {
			return fmt.Errorf("revoke active tracking tokens: %w", err)
		}
		return nil
	})
}

func (r *TrackingRepo) LogManualShare(_ context.Context, entry trackdomain.ManualShareLog) error {
	key := entry.OrganizationID + "|" + entry.WorkOrderID
	r.mu.Lock()
	r.manualShares[key] = append(r.manualShares[key], entry)
	r.mu.Unlock()
	return nil
}

func (r *TrackingRepo) ListManualShares(_ context.Context, organizationID, workOrderID string) ([]trackdomain.ManualShareLog, error) {
	r.mu.RLock()
	list := r.manualShares[organizationID+"|"+workOrderID]
	r.mu.RUnlock()
	out := make([]trackdomain.ManualShareLog, len(list))
	copy(out, list)
	return out, nil
}

// ============================================================================
// MediaAssetRepo (tenant schema: media_assets)
// ============================================================================

// MediaAssetRepo implements workorders/application.MediaAssetRepository inside tenant-scoped transactions.
// Temporary signed URLs are NEVER persisted in PostgreSQL.
type MediaAssetRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewMediaAssetRepo constructs a PostgreSQL-backed tenant-scoped MediaAssetRepo.
func NewMediaAssetRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *MediaAssetRepo {
	return &MediaAssetRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
	}
}

func (r *MediaAssetRepo) Create(ctx context.Context, organizationID string, asset wodomain.MediaAsset) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		return tx.Exec(ctx, `
			INSERT INTO media_assets (
				id, work_order_id, entity_type, provider, provider_asset_id,
				public_id, resource_type, mime_type, bytes_size, is_public,
				uploaded_by, created_at
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, $9, $10,
				$11, $12
			)
		`,
			asset.ID,
			asset.WorkOrderID,
			mapMediaPurposeToEntityType(asset.Purpose),
			normalizeDBMediaProvider(asset.Provider),
			asset.ProviderAssetID,
			asset.PublicID,
			normalizeDBResourceType(asset.ResourceType),
			asset.MIMEType,
			asset.BytesSize,
			asset.IsPublic,
			uuidOrZero(asset.UploadedBy),
			asset.CreatedAt.UTC(),
		)
	})
}

func (r *MediaAssetRepo) GetByID(ctx context.Context, organizationID, workOrderID, assetID string) (*wodomain.MediaAsset, error) {
	if !uuidRegex.MatchString(strings.TrimSpace(assetID)) || !uuidRegex.MatchString(strings.TrimSpace(workOrderID)) {
		return nil, nil
	}
	var out *wodomain.MediaAsset
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		a, scanErr := scanMediaAssetRow(tx.QueryRow(ctx, `
			SELECT id::text, work_order_id::text, entity_type, provider, provider_asset_id,
				public_id, resource_type, mime_type, bytes_size, is_public,
				uploaded_by::text, created_at, deleted_at
			FROM media_assets
			WHERE id = $1 AND work_order_id = $2 AND deleted_at IS NULL
			LIMIT 1
		`, assetID, workOrderID), organizationID)
		if isNoRows(scanErr) {
			return nil
		}
		if scanErr != nil {
			return fmt.Errorf("get media asset: %w", scanErr)
		}
		out = &a
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *MediaAssetRepo) ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]wodomain.MediaAsset, error) {
	if !uuidRegex.MatchString(strings.TrimSpace(workOrderID)) {
		return []wodomain.MediaAsset{}, nil
	}
	var out []wodomain.MediaAsset
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, work_order_id::text, entity_type, provider, provider_asset_id,
				public_id, resource_type, mime_type, bytes_size, is_public,
				uploaded_by::text, created_at, deleted_at
			FROM media_assets
			WHERE work_order_id = $1 AND deleted_at IS NULL
			ORDER BY created_at ASC, id ASC
		`, workOrderID)
		if err != nil {
			return fmt.Errorf("list media assets: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		items := make([]wodomain.MediaAsset, 0)
		for rows.Next() {
			a, err := scanMediaAssetRow(rows, organizationID)
			if err != nil {
				return fmt.Errorf("scan media asset: %w", err)
			}
			items = append(items, a)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate media assets: %w", err)
		}
		out = items
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []wodomain.MediaAsset{}
	}
	return out, nil
}

func (r *MediaAssetRepo) SoftDelete(ctx context.Context, organizationID, workOrderID, assetID string, deletedAt time.Time) error {
	if !uuidRegex.MatchString(strings.TrimSpace(assetID)) || !uuidRegex.MatchString(strings.TrimSpace(workOrderID)) {
		return wodomain.ErrMediaAssetNotFound
	}
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var deletedID string
		err := tx.QueryRow(ctx, `
			UPDATE media_assets
			SET deleted_at = $3
			WHERE id = $1 AND work_order_id = $2 AND deleted_at IS NULL
			RETURNING id::text
		`, assetID, workOrderID, deletedAt.UTC()).Scan(&deletedID)
		if isNoRows(err) {
			return wodomain.ErrMediaAssetNotFound
		}
		if err != nil {
			return fmt.Errorf("soft delete media asset: %w", err)
		}
		return nil
	})
}

func scanMediaAssetRow(row tenant.Row, organizationID string) (wodomain.MediaAsset, error) {
	var (
		a          wodomain.MediaAsset
		entityType string
		deletedAt  sql.NullTime
	)
	if err := row.Scan(
		&a.ID,
		&a.WorkOrderID,
		&entityType,
		&a.Provider,
		&a.ProviderAssetID,
		&a.PublicID,
		&a.ResourceType,
		&a.MIMEType,
		&a.BytesSize,
		&a.IsPublic,
		&a.UploadedBy,
		&a.CreatedAt,
		&deletedAt,
	); err != nil {
		return wodomain.MediaAsset{}, err
	}
	a.OrganizationID = organizationID
	a.Purpose = deriveMediaPurpose(entityType, a.PublicID)
	a.CreatedAt = a.CreatedAt.UTC()
	if deletedAt.Valid {
		t := deletedAt.Time.UTC()
		a.DeletedAt = &t
	}
	return a, nil
}

func mapMediaPurposeToEntityType(purpose string) string {
	switch strings.ToUpper(strings.TrimSpace(purpose)) {
	case "WORK_ORDER_INTAKE", "WORK_ORDER_DAMAGE":
		return "WORK_ORDER_INTAKE"
	case "WORK_ORDER_INSPECTION", "INSPECTION":
		return "INSPECTION"
	case "WORK_ORDER_COMPLETION", "HANDOVER":
		return "HANDOVER"
	case "QUOTATION":
		return "QUOTATION"
	default:
		return "GENERAL"
	}
}

func deriveMediaPurpose(entityType, publicID string) string {
	// public_id convention: tevvit/<org_hash>/<purpose>/<asset_id>
	parts := strings.Split(strings.Trim(publicID, "/"), "/")
	if len(parts) >= 3 && parts[0] == "tevvit" {
		candidate := strings.ToUpper(strings.TrimSpace(parts[2]))
		switch candidate {
		case "WORK_ORDER_INTAKE", "WORK_ORDER_DAMAGE", "WORK_ORDER_INSPECTION", "WORK_ORDER_PROGRESS", "WORK_ORDER_COMPLETION":
			return candidate
		}
	}
	switch strings.ToUpper(strings.TrimSpace(entityType)) {
	case "INSPECTION":
		return "WORK_ORDER_INSPECTION"
	case "HANDOVER":
		return "WORK_ORDER_COMPLETION"
	case "GENERAL":
		return "WORK_ORDER_PROGRESS"
	default:
		return "WORK_ORDER_INTAKE"
	}
}

func normalizeDBMediaProvider(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "S3":
		return "S3"
	default:
		return "CLOUDINARY"
	}
}

func normalizeDBResourceType(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "VIDEO":
		return "VIDEO"
	case "RAW":
		return "RAW"
	default:
		return "IMAGE"
	}
}
