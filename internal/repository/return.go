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
	returnCols = `r.id, r.created_at, r.updated_at, r.return_number, r.order_id, o.order_number, r.user_id, r.type,
		r.status, r.reason, r.comment, r.photos, r.refund_upi_id, r.refund_amount_paise, r.refund_utr,
		r.reverse_courier, r.reverse_awb, r.rejection_reason, r.replacement_order_id, r.refunded_at`
	returnFrom = ` FROM returns r JOIN orders o ON o.id = r.order_id`
	returnRow  = `SELECT r.id, r.return_number, r.order_id, o.order_number, r.type, r.status, r.reason,
			r.refund_amount_paise, r.created_at, o.shipping_address->>'name' AS customer_name, u.phone AS customer_phone,
			(SELECT sum(ri.qty) FROM return_items ri WHERE ri.return_id = r.id)::int AS item_count,
			(SELECT oi.image_url FROM return_items ri JOIN order_items oi ON oi.id = ri.order_item_id
				WHERE ri.return_id = r.id ORDER BY oi.position LIMIT 1) AS image_url,
			count(*) OVER () AS total
		FROM returns r JOIN orders o ON o.id = r.order_id JOIN users u ON u.id = r.user_id`
)

type ReturnRepository struct{ db DBTX }

func (r *ReturnRepository) WithTx(tx pgx.Tx) *ReturnRepository { return &ReturnRepository{db: tx} }

// ReturnedQty counts, per order line, the pieces already in a return that wasn't rejected.
func (r *ReturnRepository) ReturnedQty(ctx context.Context, orderID uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := r.db.Query(ctx, `SELECT ri.order_item_id, sum(ri.qty)::int
		FROM return_items ri JOIN returns rt ON rt.id = ri.return_id
		WHERE rt.order_id = $1 AND rt.status <> 'rejected' GROUP BY ri.order_item_id`, orderID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]int{}
	var id uuid.UUID
	var n int
	_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { out[id] = n; return nil })
	return out, err
}

// HasOpen reports whether the order has a return still waiting for a decision.
func (r *ReturnRepository) HasOpen(ctx context.Context, orderID uuid.UUID) (bool, error) {
	var open bool
	err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM returns WHERE order_id = $1 AND status = 'requested')`,
		orderID).Scan(&open)
	return open, err
}

func (r *ReturnRepository) NextNumber(ctx context.Context) (string, error) {
	var n string
	err := r.db.QueryRow(ctx, `SELECT 'RET' || nextval('return_number_seq')`).Scan(&n)
	return n, err
}

func (r *ReturnRepository) Insert(ctx context.Context, ret *model.Return) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRow(ctx, `
		INSERT INTO returns (return_number, order_id, user_id, type, reason, comment, photos, refund_upi_id, refund_amount_paise)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		ret.ReturnNumber, ret.OrderID, ret.UserID, ret.Type, ret.Reason, ret.Comment, ret.Photos, ret.RefundUPIID,
		ret.RefundAmountPaise).Scan(&id)
	return id, err
}

func (r *ReturnRepository) InsertItems(ctx context.Context, returnID uuid.UUID, items []model.ReturnItem) error {
	for _, it := range items {
		if _, err := r.db.Exec(ctx, `
			INSERT INTO return_items (return_id, order_item_id, qty, exchange_variant_id, taxable_value_paise,
				cgst_paise, sgst_paise, igst_paise, total_paise)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			returnID, it.OrderItemID, it.Qty, it.ExchangeVariantID, it.TaxableValuePaise, it.CGSTPaise, it.SGSTPaise,
			it.IGSTPaise, it.TotalPaise); err != nil {
			return err
		}
	}
	return nil
}

func (r *ReturnRepository) InsertEvent(ctx context.Context, returnID uuid.UUID, from *string, to string, note *string, actor *uuid.UUID) error {
	_, err := r.db.Exec(ctx, `INSERT INTO return_events (return_id, from_status, to_status, note, actor_id)
		VALUES ($1, $2, $3, $4, $5)`, returnID, from, to, note, actor)
	return err
}

func (r *ReturnRepository) Get(ctx context.Context, id uuid.UUID) (*model.Return, error) {
	return getOne[model.Return](ctx, r.db, `SELECT `+returnCols+returnFrom+` WHERE r.id = $1`, id)
}

func (r *ReturnRepository) Lock(ctx context.Context, id uuid.UUID) (*model.Return, error) {
	return getOne[model.Return](ctx, r.db, `SELECT `+returnCols+returnFrom+` WHERE r.id = $1 FOR UPDATE OF r`, id)
}

func (r *ReturnRepository) Items(ctx context.Context, returnID uuid.UUID) ([]model.ReturnItem, error) {
	return getAll[model.ReturnItem](ctx, r.db, `
		SELECT ri.order_item_id, ri.qty, oi.name, oi.sku, oi.size, oi.color, oi.image_url, oi.hsn_code, oi.variant_id,
			oi.gst_rate_bps, ri.exchange_variant_id, v.size AS exchange_size, v.color AS exchange_color,
			ri.taxable_value_paise, ri.cgst_paise, ri.sgst_paise, ri.igst_paise, ri.total_paise
		FROM return_items ri
		JOIN order_items oi ON oi.id = ri.order_item_id
		LEFT JOIN product_variants v ON v.id = ri.exchange_variant_id
		WHERE ri.return_id = $1 ORDER BY oi.position`, returnID)
}

func (r *ReturnRepository) Events(ctx context.Context, returnID uuid.UUID) ([]model.OrderEvent, error) {
	return getAll[model.OrderEvent](ctx, r.db, `SELECT id, from_status, to_status, note, actor_id, created_at
		FROM return_events WHERE return_id = $1 ORDER BY id`, returnID)
}

func (r *ReturnRepository) CreditNote(ctx context.Context, returnID uuid.UUID) (*model.CreditNote, error) {
	cn, err := getOne[model.CreditNote](ctx, r.db, `SELECT id, number, fy, issued_at FROM credit_notes
		WHERE return_id = $1`, returnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return cn, err
}

func (r *ReturnRepository) InsertCreditNote(ctx context.Context, returnID uuid.UUID, number, fy string) error {
	_, err := r.db.Exec(ctx, `INSERT INTO credit_notes (return_id, number, fy) VALUES ($1, $2, $3)`, returnID, number, fy)
	return err
}

// ReturnUpdate holds the fields a status change may fill; nil leaves a field as it is.
type ReturnUpdate struct {
	ReverseCourier, ReverseAWB, RejectionReason, RefundUTR, RefundUPIID *string
	ReplacementOrderID                                                  *uuid.UUID
}

func (r *ReturnRepository) SetStatus(ctx context.Context, id uuid.UUID, status string, u ReturnUpdate) error {
	_, err := r.db.Exec(ctx, `
		UPDATE returns SET status = $2::text,
			reverse_courier = COALESCE($3, reverse_courier), reverse_awb = COALESCE($4, reverse_awb),
			rejection_reason = COALESCE($5, rejection_reason), refund_utr = COALESCE($6, refund_utr),
			refund_upi_id = COALESCE($7, refund_upi_id), replacement_order_id = COALESCE($8, replacement_order_id),
			refunded_at = CASE WHEN $2::text = 'refunded' THEN now() ELSE refunded_at END
		WHERE id = $1`, id, status, u.ReverseCourier, u.ReverseAWB, u.RejectionReason, u.RefundUTR, u.RefundUPIID,
		u.ReplacementOrderID)
	return err
}

// Restock puts the returned pieces back on sale and takes them off the sold count. Variants are
// updated one at a time in id order, the lock order TakeStock uses.
func (r *ReturnRepository) Restock(ctx context.Context, returnID uuid.UUID) error {
	rows, err := r.db.Query(ctx, `SELECT oi.variant_id, oi.product_id, sum(ri.qty)::int
		FROM return_items ri JOIN order_items oi ON oi.id = ri.order_item_id
		WHERE ri.return_id = $1 GROUP BY oi.variant_id, oi.product_id ORDER BY oi.variant_id`, returnID)
	if err != nil {
		return err
	}
	type line struct {
		variant, product uuid.UUID
		qty              int
	}
	lines, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (line, error) {
		var l line
		return l, row.Scan(&l.variant, &l.product, &l.qty)
	})
	if err != nil {
		return err
	}
	for _, l := range lines {
		if _, err := r.db.Exec(ctx, `UPDATE product_variants SET stock = stock + $2 WHERE id = $1`, l.variant, l.qty); err != nil {
			return err
		}
		if _, err := r.db.Exec(ctx, `UPDATE products SET sold_count = greatest(sold_count - $2, 0) WHERE id = $1`,
			l.product, l.qty); err != nil {
			return err
		}
	}
	return nil
}

// FullyRefunded reports whether every piece of the order has been refunded.
func (r *ReturnRepository) FullyRefunded(ctx context.Context, orderID uuid.UUID) (bool, error) {
	var full bool
	err := r.db.QueryRow(ctx, `SELECT
		(SELECT coalesce(sum(ri.qty), 0) FROM return_items ri JOIN returns rt ON rt.id = ri.return_id
			WHERE rt.order_id = $1 AND rt.status = 'refunded')
		= (SELECT sum(qty) FROM order_items WHERE order_id = $1)`, orderID).Scan(&full)
	return full, err
}

func (r *ReturnRepository) ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]model.ReturnRow, error) {
	return getAll[model.ReturnRow](ctx, r.db, returnRow+` WHERE r.user_id = $1
		ORDER BY r.created_at DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
}

type AdminReturnFilter struct {
	Status string
	Type   string
	Q      string // return number, order number or phone
	Limit  int
	Offset int
}

// AdminList lists returns oldest first, so the queue is worked in order.
func (r *ReturnRepository) AdminList(ctx context.Context, f AdminReturnFilter) ([]model.ReturnRow, error) {
	var a sqlArgs
	where := []string{"true"}
	if f.Status != "" {
		where = append(where, "r.status = "+a.add(f.Status))
	}
	if f.Type != "" {
		where = append(where, "r.type = "+a.add(f.Type))
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		upper := a.add(strings.ToUpper(q))
		where = append(where, "(r.return_number = "+upper+" OR o.order_number = "+upper+
			" OR u.phone LIKE "+a.add("%"+likeEscape(q)+"%")+")")
	}
	return getAll[model.ReturnRow](ctx, r.db, returnRow+` WHERE `+strings.Join(where, " AND ")+`
		ORDER BY r.created_at, r.id LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}
