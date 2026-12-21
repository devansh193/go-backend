package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/model"
)

const userCols = `id, created_at, updated_at, phone, name, email, role, is_blocked, rto_count,
	consent_version, consent_at, marketing_consent, totp_secret_enc, totp_enabled, deleted_at`

type UserRepository struct{ db DBTX }

func (r *UserRepository) WithTx(tx pgx.Tx) *UserRepository { return &UserRepository{db: tx} }

// Lock reads the user and holds a row lock until the transaction ends, serialising that
// user's checkouts.
func (r *UserRepository) Lock(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `SELECT `+userCols+` FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id)
}

// CreateCustomer adds a customer from a phone or WhatsApp order. No consent is recorded:
// they give it on their first own login.
func (r *UserRepository) CreateCustomer(ctx context.Context, phone string, name *string) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `INSERT INTO users (phone, name) VALUES ($1, $2) RETURNING `+userCols, phone, name)
}

func (r *UserRepository) FindByPhone(ctx context.Context, phone string) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `SELECT `+userCols+` FROM users WHERE phone = $1 AND deleted_at IS NULL`, phone)
}

func (r *UserRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `SELECT `+userCols+` FROM users WHERE id = $1 AND deleted_at IS NULL`, id)
}

func (r *UserRepository) Create(ctx context.Context, phone, consentVersion string, marketing bool) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `
		INSERT INTO users (phone, consent_version, consent_at, marketing_consent)
		VALUES ($1, $2, $3, $4)
		RETURNING `+userCols, phone, consentVersion, time.Now(), marketing)
}

func (r *UserRepository) RecordConsent(ctx context.Context, id uuid.UUID, version string, marketing bool) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET consent_version = $2, consent_at = now(), marketing_consent = $3
		WHERE id = $1`, id, version, marketing)
	return err
}

// UpdateProfile sets only the non-nil fields.
func (r *UserRepository) UpdateProfile(ctx context.Context, id uuid.UUID, name, email *string, marketing *bool) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `
		UPDATE users SET
			name = COALESCE($2, name),
			email = COALESCE($3, email),
			marketing_consent = COALESCE($4, marketing_consent)
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING `+userCols, id, name, email, marketing)
}

func (r *UserRepository) ListStaff(ctx context.Context) ([]model.User, error) {
	return getAll[model.User](ctx, r.db, `SELECT `+userCols+` FROM users
		WHERE role <> 'customer' AND deleted_at IS NULL ORDER BY created_at`)
}

func (r *UserRepository) SetRole(ctx context.Context, id uuid.UUID, role string) (*model.User, error) {
	return getOne[model.User](ctx, r.db, `UPDATE users SET role = $2 WHERE id = $1 AND deleted_at IS NULL
		RETURNING `+userCols, id, role)
}

func (r *UserRepository) SetTOTP(ctx context.Context, id uuid.UUID, secretEnc []byte, enabled bool) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET totp_secret_enc = $2, totp_enabled = $3 WHERE id = $1`, id, secretEnc, enabled)
	return err
}

type SessionRepository struct{ db DBTX }

func (r *SessionRepository) Create(
	ctx context.Context, userID uuid.UUID, hash []byte, mfa bool, expiresAt time.Time, userAgent, ip string,
) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO sessions (user_id, refresh_token_hash, mfa, expires_at, user_agent, ip)
		VALUES ($1, $2, $3, $4, $5, $6)`, userID, hash, mfa, expiresAt, userAgent, ip)
	return err
}

func (r *SessionRepository) FindByHash(ctx context.Context, hash []byte) (*model.Session, error) {
	return getOne[model.Session](ctx, r.db, `
		SELECT id, user_id, mfa, expires_at, revoked_at FROM sessions WHERE refresh_token_hash = $1`, hash)
}

// Revoke reports false when the session was already revoked (lost a concurrent refresh).
func (r *SessionRepository) Revoke(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	return tag.RowsAffected() == 1, err
}

func (r *SessionRepository) RevokeByHash(ctx context.Context, hash []byte) error {
	_, err := r.db.Exec(ctx, `UPDATE sessions SET revoked_at = now()
		WHERE refresh_token_hash = $1 AND revoked_at IS NULL`, hash)
	return err
}

func (r *SessionRepository) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}

// HasOpenOrders reports an order still on its way to the customer or a return not yet settled.
func (r *UserRepository) HasOpenOrders(ctx context.Context, id uuid.UUID) (bool, error) {
	var open bool
	err := r.db.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM orders WHERE user_id = $1
			AND status IN ('placed', 'confirmed', 'packed', 'shipped', 'out_for_delivery'))
		OR EXISTS (SELECT 1 FROM returns WHERE user_id = $1
			AND status IN ('requested', 'approved', 'pickup_scheduled', 'received', 'qc_passed'))`, id).Scan(&open)
	return open, err
}

// Anonymize erases a customer's personal data (DPDP right to erasure) and returns the products
// whose ratings need recomputing. Orders, invoices, returns and refunds stay for the GST retention
// period, with the delivery address and refund UPI ID they were made with. The phone becomes a
// tombstone, so the number can sign up again as a new account.
func (r *UserRepository) Anonymize(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	rows, err := r.db.Query(ctx, `
		WITH a AS (DELETE FROM addresses WHERE user_id = $1),
			c AS (DELETE FROM cart_items WHERE user_id = $1),
			w AS (DELETE FROM wishlist_items WHERE user_id = $1),
			s AS (DELETE FROM stock_alerts WHERE user_id = $1),
			x AS (DELETE FROM sessions WHERE user_id = $1),
			u AS (UPDATE users SET phone = 'deleted:' || id, name = NULL, email = NULL, marketing_consent = false,
				totp_secret_enc = NULL, totp_enabled = false, staff_notes = NULL, deleted_at = now()
				WHERE id = $1),
			v AS (DELETE FROM reviews WHERE user_id = $1 RETURNING product_id)
		SELECT DISTINCT product_id FROM v`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Export is everything Reet holds about a customer, as one JSON document (DPDP right to access).
// Internal records about them (staff notes, RTO count, block flag) and secrets are left out.
// json, not jsonb, keeps the keys in the order written here.
func (r *UserRepository) Export(ctx context.Context, id uuid.UUID) ([]byte, error) {
	var out []byte
	err := r.db.QueryRow(ctx, `
		SELECT json_build_object(
			'exportedAt', now(),
			'profile', json_build_object('phone', u.phone, 'name', u.name, 'email', u.email,
				'marketingConsent', u.marketing_consent, 'consentVersion', u.consent_version,
				'consentAt', u.consent_at, 'createdAt', u.created_at),
			'addresses', COALESCE((SELECT json_agg(json_build_object('name', a.name, 'phone', a.phone,
				'line1', a.line1, 'line2', a.line2, 'landmark', a.landmark, 'pincode', a.pincode, 'city', a.city,
				'state', a.state, 'type', a.type, 'isDefault', a.is_default) ORDER BY a.created_at)
				FROM addresses a WHERE a.user_id = u.id), '[]'),
			'orders', COALESCE((SELECT json_agg(json_build_object('orderNumber', o.order_number,
				'status', o.status, 'paymentMethod', o.payment_method, 'paymentStatus', o.payment_status,
				'shippingAddress', o.shipping_address, 'couponCode', o.coupon_code, 'totalPaise', o.total_paise,
				'courierName', o.courier_name, 'awb', o.awb, 'placedAt', o.created_at,
				'deliveredAt', o.delivered_at, 'cancelledAt', o.cancelled_at, 'cancelReason', o.cancel_reason,
				'items', (SELECT json_agg(json_build_object('name', i.name, 'sku', i.sku, 'size', i.size,
					'color', i.color, 'qty', i.qty, 'unitPricePaise', i.unit_price_paise, 'totalPaise', i.total_paise)
					ORDER BY i.position) FROM order_items i WHERE i.order_id = o.id)) ORDER BY o.created_at)
				FROM orders o WHERE o.user_id = u.id), '[]'),
			'returns', COALESCE((SELECT json_agg(json_build_object('returnNumber', rt.return_number,
				'orderNumber', o.order_number, 'type', rt.type, 'status', rt.status, 'reason', rt.reason,
				'comment', rt.comment, 'photos', rt.photos, 'refundUpiId', rt.refund_upi_id,
				'refundAmountPaise', rt.refund_amount_paise, 'refundUtr', rt.refund_utr,
				'requestedAt', rt.created_at, 'refundedAt', rt.refunded_at) ORDER BY rt.created_at)
				FROM returns rt JOIN orders o ON o.id = rt.order_id WHERE rt.user_id = u.id), '[]'),
			'reviews', COALESCE((SELECT json_agg(json_build_object('product', p.name, 'rating', v.rating,
				'title', v.title, 'body', v.body, 'fit', v.fit, 'sizeBought', v.size_bought, 'photos', v.photos,
				'status', v.status, 'createdAt', v.created_at) ORDER BY v.created_at)
				FROM reviews v JOIN products p ON p.id = v.product_id WHERE v.user_id = u.id), '[]'),
			'wishlist', COALESCE((SELECT json_agg(json_build_object('product', p.name, 'slug', p.slug,
				'addedAt', w.created_at) ORDER BY w.created_at)
				FROM wishlist_items w JOIN products p ON p.id = w.product_id WHERE w.user_id = u.id), '[]'),
			'bag', COALESCE((SELECT json_agg(json_build_object('product', p.name, 'sku', pv.sku, 'size', pv.size,
				'color', pv.color, 'qty', c.qty, 'addedAt', c.created_at) ORDER BY c.created_at)
				FROM cart_items c JOIN product_variants pv ON pv.id = c.variant_id
				JOIN products p ON p.id = pv.product_id WHERE c.user_id = u.id), '[]'),
			'stockAlerts', COALESCE((SELECT json_agg(json_build_object('product', p.name, 'size', pv.size,
				'color', pv.color, 'requestedAt', s.created_at, 'notifiedAt', s.notified_at) ORDER BY s.created_at)
				FROM stock_alerts s JOIN product_variants pv ON pv.id = s.variant_id
				JOIN products p ON p.id = pv.product_id WHERE s.user_id = u.id), '[]'),
			'grievances', COALESCE((SELECT json_agg(json_build_object('number', g.number, 'category', g.category,
				'orderNumber', g.order_number, 'message', g.message, 'status', g.status,
				'resolution', g.resolution, 'createdAt', g.created_at, 'resolvedAt', g.resolved_at)
				ORDER BY g.created_at) FROM grievances g WHERE g.phone = u.phone), '[]'),
			'sessions', COALESCE((SELECT json_agg(json_build_object('startedAt', s.created_at,
				'expiresAt', s.expires_at, 'endedAt', s.revoked_at, 'device', s.user_agent, 'ip', s.ip)
				ORDER BY s.created_at) FROM sessions s WHERE s.user_id = u.id), '[]'))
		FROM users u WHERE u.id = $1 AND u.deleted_at IS NULL`, id).Scan(&out)
	return out, err
}
