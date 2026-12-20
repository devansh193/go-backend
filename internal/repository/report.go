package repository

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"reet/backend/internal/model"
)

// ReportRepository reads the dashboard, reports, GST exports, customers and the audit log.
// Date ranges are [from, to) instants; day buckets are IST calendar days.
type ReportRepository struct{ db DBTX }

const istDay = `(%s AT TIME ZONE 'Asia/Kolkata')::date`

func dayOf(col string) string { return strings.Replace(istDay, "%s", col, 1) }

// SalesDays has one row per IST day from firstDay to lastDay (YYYY-MM-DD), even days with no
// orders. Cancelled orders only count in cancelled; ₹0 exchange replacements are left out.
func (r *ReportRepository) SalesDays(ctx context.Context, from, to time.Time, firstDay, lastDay string) ([]model.SalesDay, error) {
	return getAll[model.SalesDay](ctx, r.db, `
		WITH o AS (
			SELECT `+dayOf("created_at")+` AS d, (status <> 'cancelled') AS live, * FROM orders
			WHERE created_at >= $1 AND created_at < $2 AND payment_method <> 'exchange'
		)
		SELECT to_char(g, 'YYYY-MM-DD') AS day,
			count(o.id) FILTER (WHERE o.live)::int AS orders,
			COALESCE(sum(o.item_count) FILTER (WHERE o.live), 0)::int AS units,
			COALESCE(sum(o.mrp_total_paise) FILTER (WHERE o.live), 0)::bigint AS mrp_paise,
			COALESCE(sum(o.item_discount_paise) FILTER (WHERE o.live), 0)::bigint AS item_discount_paise,
			COALESCE(sum(o.coupon_discount_paise) FILTER (WHERE o.live), 0)::bigint AS coupon_discount_paise,
			COALESCE(sum(o.shipping_fee_paise + o.cod_fee_paise) FILTER (WHERE o.live), 0)::bigint AS fees_paise,
			COALESCE(sum(o.gst_paise) FILTER (WHERE o.live), 0)::bigint AS gst_paise,
			COALESCE(sum(o.total_paise) FILTER (WHERE o.live), 0)::bigint AS total_paise,
			count(o.id) FILTER (WHERE NOT o.live)::int AS cancelled
		FROM generate_series($3::date, $4::date, interval '1 day') g
		LEFT JOIN o ON o.d = g::date
		GROUP BY g ORDER BY g`, from, to, firstDay, lastDay)
}

func (r *ReportRepository) Queues(ctx context.Context) (*model.DashboardQueues, error) {
	return getOne[model.DashboardQueues](ctx, r.db, `SELECT
		(SELECT count(*) FROM orders WHERE status = 'placed')::int AS cod_to_confirm,
		(SELECT count(*) FROM orders WHERE status = 'confirmed')::int AS to_pack,
		(SELECT count(*) FROM orders WHERE status = 'packed')::int AS to_ship,
		(SELECT count(*) FROM orders WHERE status IN ('shipped', 'out_for_delivery'))::int AS in_transit,
		(SELECT count(*) FROM returns WHERE status IN ('requested', 'approved', 'pickup_scheduled', 'received'))::int AS open_returns,
		(SELECT count(*) FROM returns WHERE status = 'qc_passed')::int AS refunds_due,
		(SELECT count(*) FROM reviews WHERE status = 'pending')::int AS pending_reviews,
		(SELECT count(*) FROM grievances WHERE status <> 'resolved')::int AS open_grievances,
		(SELECT count(*) FROM grievances WHERE status <> 'resolved' AND created_at < now() - interval '25 days')::int AS overdue_grievances,
		(SELECT count(*) FROM product_variants v JOIN products p ON p.id = v.product_id
			WHERE v.is_active AND p.status = 'active' AND v.stock <= 5)::int AS low_stock_variants`)
}

// RTO groups orders shipped in [from, to) that have an outcome (delivered or returned to origin).
// by is "", "courier" or "pincode".
func (r *ReportRepository) RTO(ctx context.Context, from, to time.Time, by string, limit int) ([]model.RTORow, error) {
	key, place, join := "'all'", "NULL::text", ""
	switch by {
	case "courier":
		key = "o.courier_name"
	case "pincode":
		key = "o.shipping_address->>'pincode'"
		place = "pc.district || ', ' || pc.state"
		join = "LEFT JOIN pincodes pc ON pc.pincode = o.shipping_address->>'pincode'"
	}
	return getAll[model.RTORow](ctx, r.db, `
		SELECT `+key+` AS key, `+place+` AS place, count(*)::int AS shipped,
			count(*) FILTER (WHERE o.status = 'delivered')::int AS delivered,
			count(*) FILTER (WHERE o.status IN ('rto', 'rto_received'))::int AS rto
		FROM orders o `+join+`
		WHERE o.shipped_at >= $1 AND o.shipped_at < $2 AND o.status IN ('delivered', 'rto', 'rto_received')
		GROUP BY 1, 2 ORDER BY rto DESC, shipped DESC, key LIMIT $3`, from, to, limit)
}

// ProductSales: units and revenue from orders placed in the period, units asked back in returns
// requested in the period (rejected ones left out), top 200 by revenue.
func (r *ReportRepository) ProductSales(ctx context.Context, from, to time.Time) ([]model.ProductSales, error) {
	return getAll[model.ProductSales](ctx, r.db, `
		WITH sold AS (
			SELECT oi.product_id, sum(oi.qty)::int AS units, sum(oi.total_paise)::bigint AS revenue_paise
			FROM order_items oi JOIN orders o ON o.id = oi.order_id
			WHERE o.created_at >= $1 AND o.created_at < $2 AND o.status <> 'cancelled' AND o.payment_method <> 'exchange'
			GROUP BY oi.product_id
		), back AS (
			SELECT oi.product_id, sum(ri.qty)::int AS returned_units
			FROM return_items ri JOIN returns rt ON rt.id = ri.return_id JOIN order_items oi ON oi.id = ri.order_item_id
			WHERE rt.created_at >= $1 AND rt.created_at < $2 AND rt.status NOT IN ('rejected', 'qc_failed')
			GROUP BY oi.product_id
		)
		SELECT p.id AS product_id, p.name, COALESCE(s.units, 0) AS units, COALESCE(s.revenue_paise, 0) AS revenue_paise,
			COALESCE(b.returned_units, 0) AS returned_units,
			(SELECT COALESCE(sum(v.stock), 0)::int FROM product_variants v WHERE v.product_id = p.id AND v.is_active) AS stock
		FROM sold s FULL JOIN back b ON b.product_id = s.product_id
		JOIN products p ON p.id = COALESCE(s.product_id, b.product_id)
		ORDER BY revenue_paise DESC, units DESC, p.name LIMIT 200`, from, to)
}

type ReturnTotals struct {
	Returns       int   `db:"returns"`
	Exchanges     int   `db:"exchanges"`
	Rejected      int   `db:"rejected"`
	UnitsReturned int   `db:"units_returned"`
	UnitsSold     int   `db:"units_sold"`
	RefundedPaise int64 `db:"refunded_paise"`
}

func (r *ReportRepository) ReturnTotals(ctx context.Context, from, to time.Time) (*ReturnTotals, error) {
	return getOne[ReturnTotals](ctx, r.db, `SELECT
		count(*) FILTER (WHERE type = 'return')::int AS returns,
		count(*) FILTER (WHERE type = 'exchange')::int AS exchanges,
		count(*) FILTER (WHERE status IN ('rejected', 'qc_failed'))::int AS rejected,
		(SELECT COALESCE(sum(ri.qty), 0) FROM return_items ri JOIN returns rt ON rt.id = ri.return_id
			WHERE rt.created_at >= $1 AND rt.created_at < $2 AND rt.status NOT IN ('rejected', 'qc_failed'))::int AS units_returned,
		(SELECT COALESCE(sum(item_count), 0) FROM orders WHERE created_at >= $1 AND created_at < $2
			AND status <> 'cancelled' AND payment_method <> 'exchange')::int AS units_sold,
		(SELECT COALESCE(sum(refund_amount_paise), 0) FROM returns WHERE refunded_at >= $1 AND refunded_at < $2)::bigint AS refunded_paise
		FROM returns WHERE created_at >= $1 AND created_at < $2`, from, to)
}

func (r *ReportRepository) ReturnReasons(ctx context.Context, from, to time.Time) ([]model.ReasonCount, error) {
	return getAll[model.ReasonCount](ctx, r.db, `
		SELECT rt.reason, count(DISTINCT rt.id)::int AS returns, sum(ri.qty)::int AS units, sum(ri.total_paise)::bigint AS amount_paise
		FROM returns rt JOIN return_items ri ON ri.return_id = rt.id
		WHERE rt.created_at >= $1 AND rt.created_at < $2
		GROUP BY rt.reason ORDER BY units DESC, rt.reason`, from, to)
}

// ---- GST ----

// GSTLine is one taxable line of an invoice (an item, or the shipping / COD fee) or of a credit note.
type GSTLine struct {
	DocNumber    string `db:"doc_number"`
	DocDate      string `db:"doc_date"`
	OrderNumber  string `db:"order_number"`
	OrderStatus  string `db:"order_status"`
	Customer     string `db:"customer"`
	StateCode    string `db:"state_code"`
	HSN          string `db:"hsn"`
	Description  string `db:"description"`
	Qty          int    `db:"qty"`
	RateBps      int    `db:"rate_bps"`
	Taxable      int64  `db:"taxable"`
	CGST         int64  `db:"cgst"`
	SGST         int64  `db:"sgst"`
	IGST         int64  `db:"igst"`
	Total        int64  `db:"total"`
	RefDoc       string `db:"ref_doc"`  // credit notes: the invoice they reduce
	RefDate      string `db:"ref_date"` //
	ReturnNumber string `db:"return_number"`
}

const docDate = `to_char(%s AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD')`

func dateOf(col string) string { return strings.Replace(docDate, "%s", col, 1) }

// InvoiceLines lists every line of invoices issued in [from, to). Fees are taxed with the order's
// highest-rate item (composite supply), so they carry that item's HSN, with qty 0 (not pieces).
func (r *ReportRepository) InvoiceLines(ctx context.Context, from, to time.Time) ([]GSTLine, error) {
	head := `SELECT i.number AS doc_number, ` + dateOf("i.issued_at") + ` AS doc_date, o.order_number, o.status AS order_status,
		o.shipping_address->>'name' AS customer, o.ship_state_code AS state_code, `
	tail := `, '' AS ref_doc, '' AS ref_date, '' AS return_number
		FROM invoices i JOIN orders o ON o.id = i.order_id`
	where := ` WHERE i.issued_at >= $1 AND i.issued_at < $2`
	return getAll[GSTLine](ctx, r.db, `
		SELECT doc_number, doc_date, order_number, order_status, customer, state_code, hsn, description, qty, rate_bps,
			taxable, cgst, sgst, igst, total, ref_doc, ref_date, return_number FROM (
			`+head+`oi.hsn_code AS hsn, oi.name AS description, oi.qty, oi.gst_rate_bps AS rate_bps,
				oi.taxable_value_paise AS taxable, oi.cgst_paise AS cgst, oi.sgst_paise AS sgst, oi.igst_paise AS igst,
				oi.total_paise AS total, oi.position AS pos`+tail+`
			JOIN order_items oi ON oi.order_id = o.id`+where+`
			UNION ALL
			`+head+`(SELECT p.hsn_code FROM order_items p WHERE p.order_id = o.id ORDER BY p.gst_rate_bps DESC, p.position LIMIT 1) AS hsn,
				CASE c->>'kind' WHEN 'cod' THEN 'Cash on delivery fee' ELSE 'Shipping fee' END AS description, 0 AS qty,
				(c->>'gstRateBps')::int AS rate_bps, (c->>'taxableValuePaise')::bigint AS taxable,
				(c->>'cgstPaise')::bigint AS cgst, (c->>'sgstPaise')::bigint AS sgst, (c->>'igstPaise')::bigint AS igst,
				(c->>'amountPaise')::bigint AS total, 1000 AS pos`+tail+`
			CROSS JOIN LATERAL jsonb_array_elements(o.charges) c`+where+` AND (c->>'amountPaise')::bigint > 0
		) l ORDER BY doc_number, pos`, from, to)
}

// CreditNoteLines lists every returned line of credit notes issued in [from, to).
func (r *ReportRepository) CreditNoteLines(ctx context.Context, from, to time.Time) ([]GSTLine, error) {
	return getAll[GSTLine](ctx, r.db, `
		SELECT cn.number AS doc_number, `+dateOf("cn.issued_at")+` AS doc_date, o.order_number, o.status AS order_status,
			o.shipping_address->>'name' AS customer, o.ship_state_code AS state_code, oi.hsn_code AS hsn, oi.name AS description,
			ri.qty, oi.gst_rate_bps AS rate_bps, ri.taxable_value_paise AS taxable, ri.cgst_paise AS cgst,
			ri.sgst_paise AS sgst, ri.igst_paise AS igst, ri.total_paise AS total,
			COALESCE(i.number, '') AS ref_doc, COALESCE(`+dateOf("i.issued_at")+`, '') AS ref_date, rt.return_number
		FROM credit_notes cn JOIN returns rt ON rt.id = cn.return_id JOIN orders o ON o.id = rt.order_id
		JOIN return_items ri ON ri.return_id = rt.id JOIN order_items oi ON oi.id = ri.order_item_id
		LEFT JOIN invoices i ON i.order_id = o.id
		WHERE cn.issued_at >= $1 AND cn.issued_at < $2
		ORDER BY cn.number, oi.position`, from, to)
}

// ---- customers ----

type CustomerFilter struct {
	Phone   string // digits, matched anywhere in the number
	Text    string // name or email
	Blocked *bool
	Sort    string // recent (default), spent, orders, rto
	Limit   int
	Offset  int
}

const customerSelect = `SELECT u.id, u.name, u.phone, u.email, u.is_blocked, u.rto_count, u.created_at,
		count(o.id) FILTER (WHERE o.status <> 'cancelled')::int AS orders,
		COALESCE(sum(o.total_paise) FILTER (WHERE o.status = 'delivered'), 0)::bigint AS spent_paise,
		max(o.created_at) AS last_order_at`

func (r *ReportRepository) Customers(ctx context.Context, f CustomerFilter) ([]model.CustomerRow, error) {
	var a sqlArgs
	w := []string{"u.role = 'customer'", "u.deleted_at IS NULL"}
	if f.Phone != "" {
		w = append(w, "u.phone LIKE '%' || "+a.add(f.Phone)+" || '%'")
	}
	if f.Text != "" {
		p := a.add(f.Text)
		w = append(w, "(u.name ILIKE '%' || "+p+" || '%' OR u.email ILIKE '%' || "+p+" || '%')")
	}
	if f.Blocked != nil {
		w = append(w, "u.is_blocked = "+a.add(*f.Blocked))
	}
	order := "last_order_at DESC NULLS LAST"
	switch f.Sort {
	case "spent":
		order = "spent_paise DESC"
	case "orders":
		order = "orders DESC"
	case "rto":
		order = "u.rto_count DESC"
	}
	return getAll[model.CustomerRow](ctx, r.db, customerSelect+`, count(*) OVER () AS total
		FROM users u LEFT JOIN orders o ON o.user_id = u.id
		WHERE `+strings.Join(w, " AND ")+`
		GROUP BY u.id ORDER BY `+order+`, u.created_at DESC, u.id
		LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}

func (r *ReportRepository) Customer(ctx context.Context, id uuid.UUID) (*model.CustomerDetail, error) {
	return getOne[model.CustomerDetail](ctx, r.db, customerSelect+`, 0 AS total, u.marketing_consent, u.staff_notes,
			(SELECT count(*) FROM returns rt WHERE rt.user_id = u.id)::int AS returns,
			(SELECT count(*) FROM grievances g WHERE g.phone = u.phone AND g.status <> 'resolved')::int AS open_grievances
		FROM users u LEFT JOIN orders o ON o.user_id = u.id
		WHERE u.id = $1 AND u.role = 'customer' AND u.deleted_at IS NULL
		GROUP BY u.id`, id)
}

func (r *ReportRepository) CustomerOrders(ctx context.Context, id uuid.UUID, limit int) ([]model.CustomerOrder, error) {
	return getAll[model.CustomerOrder](ctx, r.db, `SELECT id, order_number, status, total_paise, item_count, created_at
		FROM orders WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2`, id, limit)
}

// UpdateCustomer sets the block flag and/or staff notes ("" clears them); pgx.ErrNoRows if the
// customer doesn't exist.
func (r *ReportRepository) UpdateCustomer(ctx context.Context, id uuid.UUID, blocked *bool, notes *string) error {
	var got uuid.UUID
	return r.db.QueryRow(ctx, `
		UPDATE users SET is_blocked = COALESCE($2, is_blocked),
			staff_notes = CASE WHEN $3::text IS NULL THEN staff_notes ELSE NULLIF($3, '') END
		WHERE id = $1 AND role = 'customer' AND deleted_at IS NULL RETURNING id`, id, blocked, notes).Scan(&got)
}

// ---- audit log ----

type AuditFilter struct {
	ActorID  *uuid.UUID
	Method   string
	Q        string // part of the path
	From, To *time.Time
	Limit    int
	Offset   int
}

func (r *ReportRepository) AuditLog(ctx context.Context, f AuditFilter) ([]model.AuditEntry, error) {
	var a sqlArgs
	w := []string{"true"}
	if f.ActorID != nil {
		w = append(w, "a.actor_id = "+a.add(*f.ActorID))
	}
	if f.Method != "" {
		w = append(w, "a.method = "+a.add(f.Method))
	}
	if f.Q != "" {
		w = append(w, "a.path ILIKE '%' || "+a.add(f.Q)+" || '%'")
	}
	if f.From != nil {
		w = append(w, "a.created_at >= "+a.add(*f.From))
	}
	if f.To != nil {
		w = append(w, "a.created_at < "+a.add(*f.To))
	}
	return getAll[model.AuditEntry](ctx, r.db, `
		SELECT a.id, a.actor_id, u.name AS actor_name, u.phone AS actor_phone, u.role AS actor_role, a.method, a.route,
			a.path, a.status, a.body, a.ip, a.created_at, count(*) OVER () AS total
		FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_id
		WHERE `+strings.Join(w, " AND ")+`
		ORDER BY a.id DESC LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}
