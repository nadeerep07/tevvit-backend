package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

var _ woapp.OrderTransactor = (*WorkOrderRepo)(nil)

type openTxKey struct{}

// openTx is a tenant transaction that repository calls for the same organization join.
type openTx struct {
	organizationID string
	tx             tenant.Tx
}

func joinedTx(ctx context.Context, organizationID string) (tenant.Tx, bool) {
	o, ok := ctx.Value(openTxKey{}).(openTx)
	if !ok || o.organizationID != organizationID {
		return nil, false
	}
	return o.tx, true
}

// InOrderTx implements woapp.OrderTransactor. Every repository call made with the context passed to
// fn is part of one transaction, and a given order stays locked until it ends, so a customer's tap
// and a staff action on the same order happen one after the other.
func (r *WorkOrderRepo) InOrderTx(ctx context.Context, organizationID, workOrderID string, fn func(ctx context.Context) error) error {
	if workOrderID != "" && !uuidRegex.MatchString(workOrderID) {
		return wodomain.ErrWorkOrderNotFound
	}
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		if workOrderID != "" {
			var id string
			err := tx.QueryRow(ctx, `SELECT id::text FROM work_orders WHERE id = $1 FOR UPDATE`, workOrderID).Scan(&id)
			if isNoRows(err) {
				return wodomain.ErrWorkOrderNotFound
			}
			if err != nil {
				return fmt.Errorf("lock work order: %w", err)
			}
		}
		return fn(context.WithValue(ctx, openTxKey{}, openTx{organizationID: organizationID, tx: tx}))
	})
}

// Scopes of stored request keys.
const (
	scopeCreateOrder   = "work_order"
	scopeTransition    = "transition:"
	scopeInspection    = "inspection:"
	scopeQuotation     = "quotation:"
	scopeQuoteResponse = "quotation_response:"
	scopeHandover      = "handover:"
)

func hashRequestKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// requestResult returns the id stored for a request key, or "" when the request is new. A non-nil
// result also receives the stored details.
func requestResult(ctx context.Context, starter tenant.TxStarter, lookup schemaLookupFunc, organizationID, scope, key string, result any) (string, error) {
	var id string
	err := withTenantTx(ctx, starter, lookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT result_id::text, result FROM request_keys WHERE scope = $1 AND key_hash = $2`, scope, hashRequestKey(key)).Scan(&id, &raw)
		if isNoRows(err) {
			id = ""
			return nil
		}
		if err != nil {
			return fmt.Errorf("read request key: %w", err)
		}
		if result != nil && len(raw) > 0 {
			return json.Unmarshal(raw, result)
		}
		return nil
	})
	return id, err
}

// saveRequestResult stores the outcome of a request. woapp.ErrDuplicateRequest means the same
// request was finished by someone else in the meantime.
func saveRequestResult(ctx context.Context, starter tenant.TxStarter, lookup schemaLookupFunc, organizationID, scope, key, resultID string, result any) error {
	var raw any
	if result != nil {
		b, err := json.Marshal(result)
		if err != nil {
			return fmt.Errorf("encode request result: %w", err)
		}
		raw = string(b)
	}
	return withTenantTx(ctx, starter, lookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var scopeOut string
		err := tx.QueryRow(ctx, `
INSERT INTO request_keys (scope, key_hash, result_id, result) VALUES ($1, $2, $3, $4::jsonb)
ON CONFLICT (scope, key_hash) DO NOTHING RETURNING scope`, scope, hashRequestKey(key), resultID, raw).Scan(&scopeOut)
		if isNoRows(err) {
			return woapp.ErrDuplicateRequest
		}
		if err != nil {
			return fmt.Errorf("save request key: %w", err)
		}
		return nil
	})
}
