package repository

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/model"
)

// ---- settings ----

type SettingsRepository struct{ db DBTX }

func (r *SettingsRepository) WithTx(tx pgx.Tx) *SettingsRepository {
	return &SettingsRepository{db: tx}
}

// All returns every stored section as raw JSON, keyed by section name.
func (r *SettingsRepository) All(ctx context.Context) (map[string][]byte, error) {
	rows, err := r.db.Query(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	var key string
	var val []byte
	_, err = pgx.ForEachRow(rows, []any{&key, &val}, func() error {
		out[key] = append([]byte(nil), val...)
		return nil
	})
	return out, err
}

func (r *SettingsRepository) Save(ctx context.Context, actor uuid.UUID, sections map[string]any) error {
	for key, val := range sections {
		if _, err := r.db.Exec(ctx, `
			INSERT INTO settings (key, value, updated_by) VALUES ($1, $2, $3)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now()`,
			key, val, actor); err != nil {
			return err
		}
	}
	return nil
}

// ---- cart ----

// cartLineCols joins a variant with its product; the image prefers one tagged with the variant's colour.
const cartLineCols = `v.id AS variant_id, p.id AS product_id, p.category_id, p.name, p.slug, p.hsn_code, p.is_returnable,
	v.sku, v.size, v.color, v.mrp_paise, v.price_paise, v.stock, (v.is_active AND p.status = 'active') AS available,
	(SELECT i.url FROM product_images i WHERE i.product_id = p.id AND (i.color IS NULL OR i.color = v.color)
		ORDER BY i.color IS NULL, i.position LIMIT 1) AS image_url`

type CartRepository struct{ db DBTX }

func (r *CartRepository) WithTx(tx pgx.Tx) *CartRepository { return &CartRepository{db: tx} }

func (r *CartRepository) Lines(ctx context.Context, userID uuid.UUID) ([]model.CartLine, error) {
	return getAll[model.CartLine](ctx, r.db, `SELECT c.qty, `+cartLineCols+`
		FROM cart_items c
		JOIN product_variants v ON v.id = c.variant_id
		JOIN products p ON p.id = v.product_id
		WHERE c.user_id = $1 ORDER BY c.created_at, v.sku`, userID)
}

// LinesFor prices variants that aren't in a saved cart (a guest's bag); qty is filled by the caller.
func (r *CartRepository) LinesFor(ctx context.Context, variantIDs []uuid.UUID) ([]model.CartLine, error) {
	return getAll[model.CartLine](ctx, r.db, `SELECT 0 AS qty, `+cartLineCols+`
		FROM product_variants v JOIN products p ON p.id = v.product_id
		WHERE v.id = ANY($1)`, variantIDs)
}

// Upsert sets quantities; with merge (a guest bag arriving after login) it keeps the larger quantity.
func (r *CartRepository) Upsert(ctx context.Context, userID uuid.UUID, variantIDs []uuid.UUID, qtys []int32, merge bool) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO cart_items (user_id, variant_id, qty)
		SELECT $1, v, q FROM unnest($2::uuid[], $3::int[]) AS t(v, q)
		ON CONFLICT (user_id, variant_id) DO UPDATE
		SET qty = CASE WHEN $4::boolean THEN GREATEST(cart_items.qty, EXCLUDED.qty) ELSE EXCLUDED.qty END`,
		userID, variantIDs, qtys, merge)
	return err
}

func (r *CartRepository) Remove(ctx context.Context, userID uuid.UUID, variantIDs []uuid.UUID) error {
	_, err := r.db.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1 AND variant_id = ANY($2)`, userID, variantIDs)
	return err
}

func (r *CartRepository) Count(ctx context.Context, userID uuid.UUID) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT count(*) FROM cart_items WHERE user_id = $1`, userID).Scan(&n)
	return n, err
}

func (r *CartRepository) Clear(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1`, userID)
	return err
}

// ---- wishlist ----

type WishlistRepository struct{ db DBTX }

func (r *WishlistRepository) Add(ctx context.Context, userID, productID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `INSERT INTO wishlist_items (user_id, product_id) VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, userID, productID)
	return err
}

func (r *WishlistRepository) Remove(ctx context.Context, userID, productID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `DELETE FROM wishlist_items WHERE user_id = $1 AND product_id = $2`, userID, productID)
	return err
}

func (r *WishlistRepository) Count(ctx context.Context, userID uuid.UUID) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT count(*) FROM wishlist_items WHERE user_id = $1`, userID).Scan(&n)
	return n, err
}

// ---- coupons ----

const couponCols = `id, created_at, updated_at, code, description, type, value, max_discount_paise, min_cart_paise,
	starts_at, ends_at, usage_limit, per_user_limit, first_order_only, category_id, is_listed, is_active,
	(SELECT count(*) FROM coupon_redemptions r WHERE r.coupon_id = coupons.id)::int AS used_count`

type CouponRepository struct{ db DBTX }

func (r *CouponRepository) WithTx(tx pgx.Tx) *CouponRepository { return &CouponRepository{db: tx} }

func (r *CouponRepository) List(ctx context.Context) ([]model.Coupon, error) {
	return getAll[model.Coupon](ctx, r.db, `SELECT `+couponCols+` FROM coupons ORDER BY is_active DESC, created_at DESC`)
}

func (r *CouponRepository) GetByCode(ctx context.Context, code string) (*model.Coupon, error) {
	return getOne[model.Coupon](ctx, r.db, `SELECT `+couponCols+` FROM coupons WHERE code = $1`, code)
}

// LockByCode is GetByCode holding the coupon row until the transaction ends, so two orders
// can't both take the last use.
func (r *CouponRepository) LockByCode(ctx context.Context, code string) (*model.Coupon, error) {
	return getOne[model.Coupon](ctx, r.db, `SELECT `+couponCols+` FROM coupons WHERE code = $1 FOR UPDATE`, code)
}

// Listed returns coupons a shopper may browse: listed, active, in date and not used up.
func (r *CouponRepository) Listed(ctx context.Context) ([]model.Coupon, error) {
	return getAll[model.Coupon](ctx, r.db, `SELECT * FROM (SELECT `+couponCols+` FROM coupons
		WHERE is_listed AND is_active AND starts_at <= now() AND (ends_at IS NULL OR ends_at > now())) c
		WHERE usage_limit IS NULL OR used_count < usage_limit
		ORDER BY min_cart_paise, code`)
}

func (r *CouponRepository) Save(ctx context.Context, c *model.Coupon) (*model.Coupon, error) {
	args := []any{c.Code, c.Description, c.Type, c.Value, c.MaxDiscountPaise, c.MinCartPaise, c.StartsAt, c.EndsAt,
		c.UsageLimit, c.PerUserLimit, c.FirstOrderOnly, c.CategoryID, c.IsListed, c.IsActive}
	if c.ID == uuid.Nil {
		return getOne[model.Coupon](ctx, r.db, `
			INSERT INTO coupons (code, description, type, value, max_discount_paise, min_cart_paise, starts_at, ends_at,
				usage_limit, per_user_limit, first_order_only, category_id, is_listed, is_active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING `+couponCols, args...)
	}
	return getOne[model.Coupon](ctx, r.db, `
		UPDATE coupons SET code = $1, description = $2, type = $3, value = $4, max_discount_paise = $5,
			min_cart_paise = $6, starts_at = $7, ends_at = $8, usage_limit = $9, per_user_limit = $10,
			first_order_only = $11, category_id = $12, is_listed = $13, is_active = $14
		WHERE id = $15 RETURNING `+couponCols, append(args, c.ID)...)
}

func (r *CouponRepository) UserUses(ctx context.Context, couponID, userID uuid.UUID) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT count(*) FROM coupon_redemptions WHERE coupon_id = $1 AND user_id = $2`,
		couponID, userID).Scan(&n)
	return n, err
}
