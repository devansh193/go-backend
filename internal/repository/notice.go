package repository

import (
	"context"

	"github.com/google/uuid"
)

// NoticeRepository holds back-in-stock alerts and abandoned-bag reminders.
type NoticeRepository struct{ db DBTX }

// VariantStock is the stock of a variant shoppers can see; pgx.ErrNoRows if it is hidden.
func (r *NoticeRepository) VariantStock(ctx context.Context, variantID uuid.UUID) (int, error) {
	var stock int
	err := r.db.QueryRow(ctx, `
		SELECT v.stock FROM product_variants v JOIN products p ON p.id = v.product_id
		WHERE v.id = $1 AND v.is_active AND p.status = 'active'`, variantID).Scan(&stock)
	return stock, err
}

// WatchStock subscribes the customer; asking again after an alert re-arms it.
func (r *NoticeRepository) WatchStock(ctx context.Context, userID, variantID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO stock_alerts (user_id, variant_id) VALUES ($1, $2)
		ON CONFLICT (user_id, variant_id) DO UPDATE SET notified_at = NULL, created_at = now()`, userID, variantID)
	return err
}

type StockAlert struct {
	Phone   string  `db:"phone"`
	Email   *string `db:"email"`
	Name    *string `db:"name"`
	Product string  `db:"product"`
	Slug    string  `db:"slug"`
	Size    string  `db:"size"`
	Color   string  `db:"color"`
}

// ClaimStockAlerts marks up to limit alerts whose size is back in stock as sent and returns them.
// The notified_at check in the UPDATE makes each alert go out once, even with several servers.
func (r *NoticeRepository) ClaimStockAlerts(ctx context.Context, limit int) ([]StockAlert, error) {
	return getAll[StockAlert](ctx, r.db, `
		WITH due AS (
			SELECT a.user_id, a.variant_id FROM stock_alerts a
			JOIN product_variants v ON v.id = a.variant_id JOIN products p ON p.id = v.product_id
			JOIN users u ON u.id = a.user_id
			WHERE a.notified_at IS NULL AND v.stock > 0 AND v.is_active AND p.status = 'active'
				AND u.deleted_at IS NULL AND NOT u.is_blocked
			ORDER BY a.created_at LIMIT $1
		)
		UPDATE stock_alerts a SET notified_at = now()
		FROM due, product_variants v, products p, users u
		WHERE a.user_id = due.user_id AND a.variant_id = due.variant_id AND a.notified_at IS NULL
			AND v.id = a.variant_id AND p.id = v.product_id AND u.id = a.user_id
		RETURNING u.phone, u.email, u.name, p.name AS product, p.slug, v.size, v.color`, limit)
}

type CartReminder struct {
	Phone string  `db:"phone"`
	Email *string `db:"email"`
	Name  *string `db:"name"`
	Items int     `db:"items"`
}

// ClaimCartReminders picks customers who opted in to marketing, left items in the bag 2 to 24
// hours ago, ordered nothing since, still have something in stock in it, and had no reminder
// in the last 3 days. It stamps users.cart_reminded_at and returns them.
func (r *NoticeRepository) ClaimCartReminders(ctx context.Context, limit int) ([]CartReminder, error) {
	return getAll[CartReminder](ctx, r.db, `
		WITH bags AS (
			SELECT ci.user_id, count(*)::int AS items, max(ci.updated_at) AS last
			FROM cart_items ci JOIN users u ON u.id = ci.user_id
			WHERE u.marketing_consent AND NOT u.is_blocked AND u.deleted_at IS NULL
				AND (u.cart_reminded_at IS NULL OR u.cart_reminded_at < now() - interval '3 days')
			GROUP BY ci.user_id
			HAVING max(ci.updated_at) BETWEEN now() - interval '24 hours' AND now() - interval '2 hours'
		), due AS (
			SELECT b.* FROM bags b
			WHERE NOT EXISTS (SELECT 1 FROM orders o WHERE o.user_id = b.user_id AND o.created_at >= b.last)
				AND EXISTS (SELECT 1 FROM cart_items ci JOIN product_variants v ON v.id = ci.variant_id
					JOIN products p ON p.id = v.product_id
					WHERE ci.user_id = b.user_id AND v.stock > 0 AND v.is_active AND p.status = 'active')
			ORDER BY b.last LIMIT $1
		)
		UPDATE users u SET cart_reminded_at = now() FROM due
		WHERE u.id = due.user_id AND (u.cart_reminded_at IS NULL OR u.cart_reminded_at < now() - interval '3 days')
		RETURNING u.phone, u.email, u.name, due.items`, limit)
}
