package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/model"
)

const (
	orderCols = `id, created_at, updated_at, order_number, user_id, status, payment_method, payment_status, source,
		placed_by, shipping_address, ship_state_code, item_count, mrp_total_paise, item_discount_paise, subtotal_paise,
		coupon_id, coupon_code, coupon_discount_paise, shipping_fee_paise, cod_fee_paise, taxable_value_paise,
		gst_paise, cgst_paise, sgst_paise, igst_paise, total_paise, charges, courier_name, awb, tracking_url,
		cancel_reason, admin_notes, confirmed_at, packed_at, shipped_at, delivered_at, cancelled_at`
	orderItemCols = `id, position, variant_id, product_id, name, sku, size, color, image_url, hsn_code, is_returnable,
		qty, mrp_paise, unit_price_paise, subtotal_paise, coupon_discount_paise, taxable_value_paise, gst_rate_bps,
		gst_paise, cgst_paise, sgst_paise, igst_paise, total_paise`
)

type OrderRepository struct{ db DBTX }

func (r *OrderRepository) WithTx(tx pgx.Tx) *OrderRepository { return &OrderRepository{db: tx} }

// HasOrders reports whether the user has any order that wasn't cancelled (for first-order coupons).
func (r *OrderRepository) HasOrders(ctx context.Context, userID uuid.UUID) (bool, error) {
	var has bool
	err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE user_id = $1 AND status <> 'cancelled')`,
		userID).Scan(&has)
	return has, err
}

func (r *OrderRepository) FindByIdempotencyKey(ctx context.Context, userID uuid.UUID, key string) (*model.Order, error) {
	o, err := getOne[model.Order](ctx, r.db, `SELECT `+orderCols+` FROM orders WHERE user_id = $1 AND idempotency_key = $2`,
		userID, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return o, err
}

// TakeStock decrements stock only if enough is left; false means someone else got there first.
func (r *OrderRepository) TakeStock(ctx context.Context, variantID uuid.UUID, qty int) (bool, error) {
	tag, err := r.db.Exec(ctx, `UPDATE product_variants SET stock = stock - $2
		WHERE id = $1 AND stock >= $2 AND is_active`, variantID, qty)
	return tag.RowsAffected() == 1, err
}

// Restock puts an order's items back, one variant at a time in id order (same lock order as TakeStock).
func (r *OrderRepository) Restock(ctx context.Context, orderID uuid.UUID) error {
	rows, err := r.db.Query(ctx, `SELECT variant_id, sum(qty)::int FROM order_items WHERE order_id = $1
		GROUP BY variant_id ORDER BY variant_id`, orderID)
	if err != nil {
		return err
	}
	type line struct {
		id  uuid.UUID
		qty int
	}
	lines, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (line, error) {
		var l line
		return l, row.Scan(&l.id, &l.qty)
	})
	if err != nil {
		return err
	}
	for _, l := range lines {
		if _, err := r.db.Exec(ctx, `UPDATE product_variants SET stock = stock + $2 WHERE id = $1`, l.id, l.qty); err != nil {
			return err
		}
	}
	return nil
}

func (r *OrderRepository) NextOrderNumber(ctx context.Context) (string, error) {
	var n string
	err := r.db.QueryRow(ctx, `SELECT 'RT' || nextval('order_number_seq')`).Scan(&n)
	return n, err
}

func (r *OrderRepository) Insert(ctx context.Context, o *model.Order, idempotencyKey string) (*model.Order, error) {
	return getOne[model.Order](ctx, r.db, `
		INSERT INTO orders (order_number, user_id, payment_method, source, placed_by, idempotency_key, shipping_address,
			ship_state_code, item_count, mrp_total_paise, item_discount_paise, subtotal_paise, coupon_id, coupon_code,
			coupon_discount_paise, shipping_fee_paise, cod_fee_paise, taxable_value_paise, gst_paise, cgst_paise,
			sgst_paise, igst_paise, total_paise, charges)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24)
		RETURNING `+orderCols,
		o.OrderNumber, o.UserID, o.PaymentMethod, o.Source, o.PlacedBy, idempotencyKey, o.ShippingAddress,
		o.ShipStateCode, o.ItemCount, o.MRPTotalPaise, o.ItemDiscountPaise, o.SubtotalPaise, o.CouponID, o.CouponCode,
		o.CouponDiscountPaise, o.ShippingFeePaise, o.CODFeePaise, o.TaxableValuePaise, o.GSTPaise, o.CGSTPaise,
		o.SGSTPaise, o.IGSTPaise, o.TotalPaise, o.Charges)
}

func (r *OrderRepository) InsertItems(ctx context.Context, orderID uuid.UUID, items []model.OrderItem) error {
	for i, it := range items {
		if _, err := r.db.Exec(ctx, `
			INSERT INTO order_items (order_id, position, variant_id, product_id, name, sku, size, color, image_url,
				hsn_code, is_returnable, qty, mrp_paise, unit_price_paise, subtotal_paise, coupon_discount_paise,
				taxable_value_paise, gst_rate_bps, gst_paise, cgst_paise, sgst_paise, igst_paise, total_paise)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23)`,
			orderID, i, it.VariantID, it.ProductID, it.Name, it.SKU, it.Size, it.Color, it.ImageURL, it.HSNCode,
			it.IsReturnable, it.Qty, it.MRPPaise, it.UnitPricePaise, it.SubtotalPaise, it.CouponDiscountPaise,
			it.TaxableValuePaise, it.GSTRateBps, it.GSTPaise, it.CGSTPaise, it.SGSTPaise, it.IGSTPaise, it.TotalPaise); err != nil {
			return err
		}
	}
	return nil
}

func (r *OrderRepository) InsertEvent(ctx context.Context, orderID uuid.UUID, from *string, to string, note *string, actor *uuid.UUID) error {
	_, err := r.db.Exec(ctx, `INSERT INTO order_events (order_id, from_status, to_status, note, actor_id)
		VALUES ($1, $2, $3, $4, $5)`, orderID, from, to, note, actor)
	return err
}

func (r *OrderRepository) InsertRedemption(ctx context.Context, couponID, userID, orderID uuid.UUID, discount int64) error {
	_, err := r.db.Exec(ctx, `INSERT INTO coupon_redemptions (coupon_id, user_id, order_id, discount_paise)
		VALUES ($1, $2, $3, $4)`, couponID, userID, orderID, discount)
	return err
}

// DeleteRedemption frees the coupon use of a cancelled order.
func (r *OrderRepository) DeleteRedemption(ctx context.Context, orderID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `DELETE FROM coupon_redemptions WHERE order_id = $1`, orderID)
	return err
}

func (r *OrderRepository) Get(ctx context.Context, id uuid.UUID) (*model.Order, error) {
	return getOne[model.Order](ctx, r.db, `SELECT `+orderCols+` FROM orders WHERE id = $1`, id)
}

func (r *OrderRepository) Lock(ctx context.Context, id uuid.UUID) (*model.Order, error) {
	return getOne[model.Order](ctx, r.db, `SELECT `+orderCols+` FROM orders WHERE id = $1 FOR UPDATE`, id)
}

func (r *OrderRepository) Items(ctx context.Context, orderID uuid.UUID) ([]model.OrderItem, error) {
	return getAll[model.OrderItem](ctx, r.db, `SELECT `+orderItemCols+` FROM order_items WHERE order_id = $1
		ORDER BY position`, orderID)
}

func (r *OrderRepository) Events(ctx context.Context, orderID uuid.UUID) ([]model.OrderEvent, error) {
	return getAll[model.OrderEvent](ctx, r.db, `SELECT id, from_status, to_status, note, actor_id, created_at
		FROM order_events WHERE order_id = $1 ORDER BY id`, orderID)
}

func (r *OrderRepository) Invoice(ctx context.Context, orderID uuid.UUID) (*model.Invoice, error) {
	inv, err := getOne[model.Invoice](ctx, r.db, `SELECT id, order_id, number, fy, issued_at FROM invoices
		WHERE order_id = $1`, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return inv, err
}

// Transition moves an order to status and stamps the matching timestamp. Shipping details
// and the cancel reason are only written when given.
func (r *OrderRepository) Transition(ctx context.Context, id uuid.UUID, status string, courier, awb, tracking, cancelReason *string) (*model.Order, error) {
	return getOne[model.Order](ctx, r.db, `
		UPDATE orders SET status = $2::text,
			confirmed_at = CASE WHEN $2::text = 'confirmed' THEN now() ELSE confirmed_at END,
			packed_at = CASE WHEN $2::text = 'packed' THEN now() ELSE packed_at END,
			shipped_at = CASE WHEN $2::text = 'shipped' THEN now() ELSE shipped_at END,
			delivered_at = CASE WHEN $2::text = 'delivered' THEN now() ELSE delivered_at END,
			cancelled_at = CASE WHEN $2::text = 'cancelled' THEN now() ELSE cancelled_at END,
			payment_status = CASE WHEN $2::text = 'delivered' THEN 'paid' ELSE payment_status END,
			courier_name = COALESCE($3, courier_name), awb = COALESCE($4, awb),
			tracking_url = COALESCE($5, tracking_url), cancel_reason = COALESCE($6, cancel_reason)
		WHERE id = $1 RETURNING `+orderCols, id, status, courier, awb, tracking, cancelReason)
}

func (r *OrderRepository) SetPaymentStatus(ctx context.Context, id uuid.UUID, status string) error {
	_, err := r.db.Exec(ctx, `UPDATE orders SET payment_status = $2 WHERE id = $1`, id, status)
	return err
}

func (r *OrderRepository) SetNotes(ctx context.Context, id uuid.UUID, notes *string) (*model.Order, error) {
	return getOne[model.Order](ctx, r.db, `UPDATE orders SET admin_notes = $2 WHERE id = $1 RETURNING `+orderCols, id, notes)
}

func (r *OrderRepository) AddSold(ctx context.Context, orderID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE products p SET sold_count = sold_count + s.qty
		FROM (SELECT product_id, sum(qty) AS qty FROM order_items WHERE order_id = $1 GROUP BY product_id) s
		WHERE p.id = s.product_id`, orderID)
	return err
}

func (r *OrderRepository) AddRTO(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE users SET rto_count = rto_count + 1 WHERE id = $1`, userID)
	return err
}

// NextDocNumber returns the next gapless number for kind in a financial year. The row stays
// locked until the transaction ends, so a rollback gives the number back.
func (r *OrderRepository) NextDocNumber(ctx context.Context, kind, fy string) (int64, error) {
	var n int64
	err := r.db.QueryRow(ctx, `
		INSERT INTO doc_sequences (kind, fy, last_value) VALUES ($1, $2, 1)
		ON CONFLICT (kind, fy) DO UPDATE SET last_value = doc_sequences.last_value + 1
		RETURNING last_value`, kind, fy).Scan(&n)
	return n, err
}

func (r *OrderRepository) InsertInvoice(ctx context.Context, orderID uuid.UUID, number, fy string) error {
	_, err := r.db.Exec(ctx, `INSERT INTO invoices (order_id, number, fy) VALUES ($1, $2, $3)`, orderID, number, fy)
	return err
}

func (r *OrderRepository) ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]model.OrderSummary, error) {
	return getAll[model.OrderSummary](ctx, r.db, `
		SELECT o.id, o.order_number, o.status, o.total_paise, o.item_count, o.created_at,
			(SELECT i.image_url FROM order_items i WHERE i.order_id = o.id ORDER BY i.position LIMIT 1) AS image_url,
			count(*) OVER () AS total
		FROM orders o WHERE o.user_id = $1
		ORDER BY o.created_at DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
}

type AdminOrderFilter struct {
	Status   string
	Q        string // order number, phone or name
	From, To string // YYYY-MM-DD, India time, inclusive
	Pincode  string
	Courier  string
	Source   string
	Flagged  bool
	Oldest   bool // oldest first (COD confirmation queue)
	Limit    int
	Offset   int
}

func (r *OrderRepository) AdminList(ctx context.Context, f AdminOrderFilter) ([]model.AdminOrderRow, error) {
	var a sqlArgs
	where := []string{"true"}
	if f.Status != "" {
		where = append(where, "o.status = "+a.add(f.Status))
	}
	if f.Q != "" {
		q := strings.TrimSpace(f.Q)
		like := a.add("%" + likeEscape(q) + "%")
		where = append(where, "(o.order_number = "+a.add(strings.ToUpper(q))+" OR u.phone LIKE "+like+
			" OR o.shipping_address->>'phone' LIKE "+like+" OR o.shipping_address->>'name' ILIKE "+like+")")
	}
	if f.From != "" {
		where = append(where, "o.created_at >= ("+a.add(f.From)+"::date)::timestamp AT TIME ZONE 'Asia/Kolkata'")
	}
	if f.To != "" {
		where = append(where, "o.created_at < ("+a.add(f.To)+"::date + 1)::timestamp AT TIME ZONE 'Asia/Kolkata'")
	}
	if f.Pincode != "" {
		where = append(where, "o.shipping_address->>'pincode' = "+a.add(f.Pincode))
	}
	if f.Courier != "" {
		where = append(where, "o.courier_name ILIKE "+a.add(likeEscape(f.Courier)))
	}
	if f.Source != "" {
		where = append(where, "o.source = "+a.add(f.Source))
	}
	if f.Flagged {
		where = append(where, "u.rto_count > 0")
	}
	order := "o.created_at DESC"
	if f.Oldest {
		order = "o.created_at ASC"
	}
	return getAll[model.AdminOrderRow](ctx, r.db, `
		SELECT o.id, o.order_number, o.status, o.payment_status, o.source, o.total_paise, o.item_count,
			o.shipping_address->>'name' AS customer_name, o.shipping_address->>'phone' AS customer_phone,
			o.shipping_address->>'city' AS city, o.shipping_address->>'pincode' AS pincode,
			o.courier_name, o.awb, u.rto_count, u.rto_count > 0 AS flagged, o.created_at,
			count(*) OVER () AS total
		FROM orders o JOIN users u ON u.id = o.user_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY `+order+`, o.id
		LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}
