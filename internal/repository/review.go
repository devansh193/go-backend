package repository

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/model"
)

type ReviewRepository struct{ db DBTX }

func (r *ReviewRepository) WithTx(tx pgx.Tx) *ReviewRepository { return &ReviewRepository{db: tx} }

const reviewCols = `r.id, r.rating, r.title, r.body, r.fit, r.size_bought, r.photos, r.reply, r.created_at,
	COALESCE(NULLIF(split_part(trim(u.name), ' ', 1), ''), 'Reet customer') AS author_name`

// ActiveProductID finds a product shoppers can see by slug.
func (r *ReviewRepository) ActiveProductID(ctx context.Context, slug string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRow(ctx, `SELECT id FROM products WHERE slug = $1 AND status = 'active'`, slug).Scan(&id)
	return id, err
}

// DeliveredSize is the size of the customer's latest delivered purchase of the product;
// pgx.ErrNoRows if they never received one.
func (r *ReviewRepository) DeliveredSize(ctx context.Context, userID, productID uuid.UUID) (string, error) {
	var size string
	err := r.db.QueryRow(ctx, `
		SELECT oi.size FROM order_items oi JOIN orders o ON o.id = oi.order_id
		WHERE o.user_id = $1 AND oi.product_id = $2 AND o.status = 'delivered'
		ORDER BY o.delivered_at DESC LIMIT 1`, userID, productID).Scan(&size)
	return size, err
}

// Insert adds a pending review; pgx.ErrNoRows if the customer already reviewed the product.
func (r *ReviewRepository) Insert(ctx context.Context, userID, productID uuid.UUID, rating int, title, body, fit *string,
	size string, photos []string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRow(ctx, `
		INSERT INTO reviews (user_id, product_id, rating, title, body, fit, size_bought, photos)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (product_id, user_id) DO NOTHING RETURNING id`,
		userID, productID, rating, title, body, fit, size, photos).Scan(&id)
	return id, err
}

type ReviewFilter struct {
	ProductID  *uuid.UUID
	Status     string
	Rating     int
	WithPhotos bool
	Limit      int
	Offset     int
}

func (f ReviewFilter) where(a *sqlArgs) string {
	w := []string{"true"}
	if f.ProductID != nil {
		w = append(w, "r.product_id = "+a.add(*f.ProductID))
	}
	if f.Status != "" {
		w = append(w, "r.status = "+a.add(f.Status))
	}
	if f.Rating > 0 {
		w = append(w, "r.rating = "+a.add(f.Rating))
	}
	if f.WithPhotos {
		w = append(w, "cardinality(r.photos) > 0")
	}
	return strings.Join(w, " AND ")
}

// List is the storefront list: approved reviews of one product, newest first.
func (r *ReviewRepository) List(ctx context.Context, f ReviewFilter) ([]model.Review, error) {
	var a sqlArgs
	f.Status = model.ReviewApproved
	w := f.where(&a)
	return getAll[model.Review](ctx, r.db, `
		SELECT `+reviewCols+`, count(*) OVER () AS total
		FROM reviews r JOIN users u ON u.id = r.user_id
		WHERE `+w+` ORDER BY r.created_at DESC, r.id
		LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}

type ratingRow struct {
	Rating int     `db:"rating"`
	Fit    *string `db:"fit"`
	Count  int     `db:"count"`
}

// Summary counts approved reviews by stars and fit.
func (r *ReviewRepository) Summary(ctx context.Context, productID uuid.UUID) (model.ReviewSummary, error) {
	rows, err := getAll[ratingRow](ctx, r.db, `
		SELECT rating, fit, count(*)::int AS count FROM reviews
		WHERE product_id = $1 AND status = 'approved' GROUP BY rating, fit`, productID)
	s := model.ReviewSummary{Stars: map[string]int{"1": 0, "2": 0, "3": 0, "4": 0, "5": 0},
		Fit: map[string]int{"runs_small": 0, "true_to_size": 0, "runs_large": 0}}
	sum := 0
	for _, row := range rows {
		s.RatingCount += row.Count
		sum += row.Rating * row.Count
		s.Stars[strconv.Itoa(row.Rating)] += row.Count
		if row.Fit != nil {
			s.Fit[*row.Fit] += row.Count
		}
	}
	if s.RatingCount > 0 {
		s.RatingAvg = math.Round(float64(sum)*100/float64(s.RatingCount)) / 100 // as products.rating_avg
	}
	return s, err
}

const adminReviewSelect = `SELECT ` + reviewCols + `, r.status, r.product_id, p.name AS product_name,
		u.phone AS customer_phone, count(*) OVER () AS total
	FROM reviews r JOIN users u ON u.id = r.user_id JOIN products p ON p.id = r.product_id`

// AdminList lists reviews in any status; the pending queue runs oldest first.
func (r *ReviewRepository) AdminList(ctx context.Context, f ReviewFilter) ([]model.AdminReview, error) {
	var a sqlArgs
	w := f.where(&a)
	order := "r.created_at DESC"
	if f.Status == model.ReviewPending {
		order = "r.created_at"
	}
	return getAll[model.AdminReview](ctx, r.db, adminReviewSelect+` WHERE `+w+` ORDER BY `+order+`, r.id
		LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}

func (r *ReviewRepository) AdminGet(ctx context.Context, id uuid.UUID) (*model.AdminReview, error) {
	return getOne[model.AdminReview](ctx, r.db, adminReviewSelect+` WHERE r.id = $1`, id)
}

// Moderate sets the status and/or reply (nil leaves it, "" removes the reply) and returns the product.
func (r *ReviewRepository) Moderate(ctx context.Context, id uuid.UUID, status, reply *string) (uuid.UUID, error) {
	var productID uuid.UUID
	err := r.db.QueryRow(ctx, `
		UPDATE reviews SET status = COALESCE($2, status),
			reply = CASE WHEN $3::text IS NULL THEN reply ELSE NULLIF($3, '') END
		WHERE id = $1 RETURNING product_id`, id, status, reply).Scan(&productID)
	return productID, err
}

// Rerate recomputes the product's rating from its approved reviews.
func (r *ReviewRepository) Rerate(ctx context.Context, productID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `
		UPDATE products p SET rating_avg = COALESCE(s.avg, 0), rating_count = s.n
		FROM (SELECT round(avg(rating), 2)::float8 AS avg, count(*)::int AS n
			FROM reviews WHERE product_id = $1 AND status = 'approved') s
		WHERE p.id = $1`, productID)
	return err
}
