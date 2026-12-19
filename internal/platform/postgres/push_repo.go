package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"

	notifapp "github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/webpush"
)

// maxDevicesPerStaff keeps one account from collecting endless devices; the oldest ones go.
const maxDevicesPerStaff = 10

// PushRepo stores staff devices in the platform schema, so one device is linked to one shop only.
type PushRepo struct {
	db *sql.DB
}

var _ notifapp.PushStore = (*PushRepo)(nil)

// NewPushRepo constructs a PushRepo.
func NewPushRepo(db *sql.DB) *PushRepo { return &PushRepo{db: db} }

func endpointHash(endpoint string) string {
	sum := sha256.Sum256([]byte(endpoint))
	return hex.EncodeToString(sum[:])
}

// SavePushSubscription implements notifapp.PushStore.
func (r *PushRepo) SavePushSubscription(ctx context.Context, organizationID, userID string, sub webpush.Subscription) error {
	id, err := newUUIDv4()
	if err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `
INSERT INTO platform.push_subscriptions (id, endpoint_hash, endpoint, p256dh, auth, user_id, organization_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (endpoint_hash) DO UPDATE
SET p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth, user_id = EXCLUDED.user_id,
    organization_id = EXCLUDED.organization_id, updated_at = NOW()`,
		id, endpointHash(sub.Endpoint), sub.Endpoint, sub.P256dh, sub.Auth, userID, organizationID); err != nil {
		return fmt.Errorf("save push subscription: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, `
DELETE FROM platform.push_subscriptions WHERE id IN (
    SELECT id FROM platform.push_subscriptions WHERE user_id = $1 ORDER BY updated_at DESC, id OFFSET $2)`,
		userID, maxDevicesPerStaff); err != nil {
		return fmt.Errorf("trim push subscriptions: %w", err)
	}
	return nil
}

// DeletePushSubscription implements notifapp.PushStore.
func (r *PushRepo) DeletePushSubscription(ctx context.Context, userID, endpoint string) error {
	if _, err := r.db.ExecContext(ctx, `
DELETE FROM platform.push_subscriptions WHERE endpoint_hash = $1 AND ($2 = '' OR user_id::text = $2)`,
		endpointHash(endpoint), userID); err != nil {
		return fmt.Errorf("delete push subscription: %w", err)
	}
	return nil
}

// DeleteUserPushSubscriptions implements notifapp.PushStore.
func (r *PushRepo) DeleteUserPushSubscriptions(ctx context.Context, userID string) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM platform.push_subscriptions WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("delete push subscriptions: %w", err)
	}
	return nil
}

// ListPushSubscriptions implements notifapp.PushStore. Staff who left the shop get nothing.
func (r *PushRepo) ListPushSubscriptions(ctx context.Context, organizationID string) ([]webpush.Subscription, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT p.endpoint, p.p256dh, p.auth
FROM platform.push_subscriptions p
JOIN platform.users u ON u.id = p.user_id AND u.is_active
JOIN platform.organization_memberships m
  ON m.user_id = p.user_id AND m.organization_id = p.organization_id AND m.status = 'ACTIVE'
WHERE p.organization_id = $1`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list push subscriptions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []webpush.Subscription
	for rows.Next() {
		var s webpush.Subscription
		if err := rows.Scan(&s.Endpoint, &s.P256dh, &s.Auth); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
