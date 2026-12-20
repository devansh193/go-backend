package repository

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/model"
)

// ContentRepository holds pages, banners and collections.
type ContentRepository struct{ db DBTX }

func (r *ContentRepository) WithTx(tx pgx.Tx) *ContentRepository { return &ContentRepository{db: tx} }

// ---- pages ----

const pageCols = `id, slug, title, body, is_published, created_at, updated_at`

func (r *ContentRepository) ListPages(ctx context.Context) ([]model.Page, error) {
	return getAll[model.Page](ctx, r.db, `SELECT `+pageCols+` FROM pages ORDER BY slug`)
}

func (r *ContentRepository) PublishedPage(ctx context.Context, slug string) (*model.Page, error) {
	return getOne[model.Page](ctx, r.db, `SELECT `+pageCols+` FROM pages WHERE slug = $1 AND is_published`, slug)
}

func (r *ContentRepository) SavePage(ctx context.Context, p *model.Page) (*model.Page, error) {
	if p.ID == uuid.Nil {
		return getOne[model.Page](ctx, r.db, `INSERT INTO pages (slug, title, body, is_published) VALUES ($1, $2, $3, $4)
			RETURNING `+pageCols, p.Slug, p.Title, p.Body, p.IsPublished)
	}
	return getOne[model.Page](ctx, r.db, `UPDATE pages SET slug = $2, title = $3, body = $4, is_published = $5
		WHERE id = $1 RETURNING `+pageCols, p.ID, p.Slug, p.Title, p.Body, p.IsPublished)
}

func (r *ContentRepository) DeletePage(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM pages WHERE id = $1`, id)
	return tag.RowsAffected() == 1, err
}

// ---- banners ----

const bannerCols = `id, title, image_url, mobile_image_url, link_url, position, starts_at, ends_at, is_active,
	created_at, updated_at`

func (r *ContentRepository) ListBanners(ctx context.Context) ([]model.Banner, error) {
	return getAll[model.Banner](ctx, r.db, `SELECT `+bannerCols+` FROM banners ORDER BY position, created_at`)
}

// LiveBanners are active and inside their schedule now.
func (r *ContentRepository) LiveBanners(ctx context.Context) ([]model.Banner, error) {
	return getAll[model.Banner](ctx, r.db, `SELECT `+bannerCols+` FROM banners
		WHERE is_active AND (starts_at IS NULL OR starts_at <= now()) AND (ends_at IS NULL OR ends_at > now())
		ORDER BY position, created_at`)
}

func (r *ContentRepository) SaveBanner(ctx context.Context, b *model.Banner) (*model.Banner, error) {
	args := []any{b.Title, b.ImageURL, b.MobileImageURL, b.LinkURL, b.Position, b.StartsAt, b.EndsAt, b.IsActive}
	if b.ID == uuid.Nil {
		return getOne[model.Banner](ctx, r.db, `INSERT INTO banners
			(title, image_url, mobile_image_url, link_url, position, starts_at, ends_at, is_active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+bannerCols, args...)
	}
	return getOne[model.Banner](ctx, r.db, `UPDATE banners SET title = $1, image_url = $2, mobile_image_url = $3,
		link_url = $4, position = $5, starts_at = $6, ends_at = $7, is_active = $8
		WHERE id = $9 RETURNING `+bannerCols, append(args, b.ID)...)
}

func (r *ContentRepository) DeleteBanner(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM banners WHERE id = $1`, id)
	return tag.RowsAffected() == 1, err
}

// ---- collections ----

const collectionSelect = `SELECT c.id, c.slug, c.name, c.description, c.image_url, c.is_active, c.show_on_home,
		c.position, c.created_at, c.updated_at,
		COALESCE((SELECT array_agg(cp.product_id ORDER BY cp.position) FROM collection_products cp
			WHERE cp.collection_id = c.id), '{}') AS product_ids,
		(SELECT count(*)::int FROM collection_products cp WHERE cp.collection_id = c.id) AS product_count
	FROM collections c`

func (r *ContentRepository) ListCollections(ctx context.Context) ([]model.Collection, error) {
	return getAll[model.Collection](ctx, r.db, collectionSelect+` ORDER BY c.position, c.name`)
}

func (r *ContentRepository) GetCollection(ctx context.Context, id uuid.UUID) (*model.Collection, error) {
	return getOne[model.Collection](ctx, r.db, collectionSelect+` WHERE c.id = $1`, id)
}

func (r *ContentRepository) ActiveCollection(ctx context.Context, slug string) (*model.Collection, error) {
	return getOne[model.Collection](ctx, r.db, collectionSelect+` WHERE c.slug = $1 AND c.is_active`, slug)
}

func (r *ContentRepository) HomeCollections(ctx context.Context) ([]model.Collection, error) {
	return getAll[model.Collection](ctx, r.db, collectionSelect+` WHERE c.is_active AND c.show_on_home
		ORDER BY c.position, c.name`)
}

func (r *ContentRepository) SaveCollection(ctx context.Context, c *model.Collection) (uuid.UUID, error) {
	args := []any{c.Slug, c.Name, c.Description, c.ImageURL, c.IsActive, c.ShowOnHome, c.Position}
	id := c.ID
	var err error
	if id == uuid.Nil {
		err = r.db.QueryRow(ctx, `INSERT INTO collections (slug, name, description, image_url, is_active, show_on_home, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, args...).Scan(&id)
	} else {
		err = r.db.QueryRow(ctx, `UPDATE collections SET slug = $1, name = $2, description = $3, image_url = $4,
			is_active = $5, show_on_home = $6, position = $7 WHERE id = $8 RETURNING id`, append(args, id)...).Scan(&id)
	}
	return id, err
}

// SetCollectionProducts replaces the collection's products, in the given order.
func (r *ContentRepository) SetCollectionProducts(ctx context.Context, id uuid.UUID, productIDs []uuid.UUID) error {
	if _, err := r.db.Exec(ctx, `DELETE FROM collection_products WHERE collection_id = $1`, id); err != nil {
		return err
	}
	_, err := r.db.Exec(ctx, `INSERT INTO collection_products (collection_id, product_id, position)
		SELECT $1, p, n FROM unnest($2::uuid[]) WITH ORDINALITY AS t(p, n)`, id, productIDs)
	return err
}

func (r *ContentRepository) DeleteCollection(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM collections WHERE id = $1`, id)
	return tag.RowsAffected() == 1, err
}
