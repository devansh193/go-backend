package repository

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/model"
)

const (
	categoryCols  = `id, created_at, updated_at, parent_id, name, slug, description, image_url, position, is_active`
	sizeChartCols = `id, created_at, updated_at, name, chart`
	productCols   = `id, created_at, updated_at, name, slug, description, category_id, size_chart_id, hsn_code,
		status, attributes, care, set_contents, country_of_origin, is_returnable, rating_avg, rating_count, sold_count`
	variantCols = `id, created_at, updated_at, product_id, sku, size, color, mrp_paise, price_paise, stock,
		weight_g, is_active, position`
	imageCols = `id, product_id, url, color, alt, position`
)

type CatalogRepository struct{ db DBTX }

func (r *CatalogRepository) WithTx(tx pgx.Tx) *CatalogRepository { return &CatalogRepository{db: tx} }

// ---- categories ----

func (r *CatalogRepository) ListCategories(ctx context.Context, activeOnly bool) ([]model.Category, error) {
	return getAll[model.Category](ctx, r.db, `SELECT `+categoryCols+` FROM categories
		WHERE is_active OR NOT $1 ORDER BY position, name`, activeOnly)
}

func (r *CatalogRepository) CreateCategory(ctx context.Context, c *model.Category) (*model.Category, error) {
	return getOne[model.Category](ctx, r.db, `
		INSERT INTO categories (parent_id, name, slug, description, image_url, position, is_active)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+categoryCols,
		c.ParentID, c.Name, c.Slug, c.Description, c.ImageURL, c.Position, c.IsActive)
}

func (r *CatalogRepository) UpdateCategory(ctx context.Context, c *model.Category) (*model.Category, error) {
	return getOne[model.Category](ctx, r.db, `
		UPDATE categories SET parent_id = $2, name = $3, slug = $4, description = $5, image_url = $6,
			position = $7, is_active = $8
		WHERE id = $1 RETURNING `+categoryCols,
		c.ID, c.ParentID, c.Name, c.Slug, c.Description, c.ImageURL, c.Position, c.IsActive)
}

func (r *CatalogRepository) DeleteCategory(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM categories WHERE id = $1`, id)
	return tag.RowsAffected() == 1, err
}

// InSubtree reports whether candidate is root or one of its descendants.
func (r *CatalogRepository) InSubtree(ctx context.Context, root, candidate uuid.UUID) (bool, error) {
	var found bool
	err := r.db.QueryRow(ctx, `
		WITH RECURSIVE sub AS (
			SELECT id FROM categories WHERE id = $1
			UNION ALL
			SELECT c.id FROM categories c JOIN sub ON c.parent_id = sub.id
		) SELECT EXISTS (SELECT 1 FROM sub WHERE id = $2)`, root, candidate).Scan(&found)
	return found, err
}

// Subtree returns id and every category below it.
func (r *CatalogRepository) Subtree(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	rows, err := r.db.Query(ctx, `
		WITH RECURSIVE sub AS (
			SELECT id FROM categories WHERE id = $1
			UNION ALL
			SELECT c.id FROM categories c JOIN sub ON c.parent_id = sub.id
		) SELECT id FROM sub`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Breadcrumbs returns the path from the top-level category down to id.
func (r *CatalogRepository) Breadcrumbs(ctx context.Context, id uuid.UUID) ([]model.Breadcrumb, error) {
	return getAll[model.Breadcrumb](ctx, r.db, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, name, slug, 0 AS depth FROM categories WHERE id = $1
			UNION ALL
			SELECT c.id, c.parent_id, c.name, c.slug, up.depth + 1 FROM categories c JOIN up ON c.id = up.parent_id
		) SELECT name, slug FROM up ORDER BY depth DESC`, id)
}

// ---- size charts ----

func (r *CatalogRepository) ListSizeCharts(ctx context.Context) ([]model.SizeChart, error) {
	return getAll[model.SizeChart](ctx, r.db, `SELECT `+sizeChartCols+` FROM size_charts ORDER BY name`)
}

func (r *CatalogRepository) GetSizeChart(ctx context.Context, id uuid.UUID) (*model.SizeChart, error) {
	return getOne[model.SizeChart](ctx, r.db, `SELECT `+sizeChartCols+` FROM size_charts WHERE id = $1`, id)
}

func (r *CatalogRepository) SaveSizeChart(ctx context.Context, c *model.SizeChart) (*model.SizeChart, error) {
	if c.ID == uuid.Nil {
		return getOne[model.SizeChart](ctx, r.db, `INSERT INTO size_charts (name, chart) VALUES ($1, $2)
			RETURNING `+sizeChartCols, c.Name, c.Chart)
	}
	return getOne[model.SizeChart](ctx, r.db, `UPDATE size_charts SET name = $2, chart = $3 WHERE id = $1
		RETURNING `+sizeChartCols, c.ID, c.Name, c.Chart)
}

func (r *CatalogRepository) DeleteSizeChart(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM size_charts WHERE id = $1`, id)
	return tag.RowsAffected() == 1, err
}

// ---- products (admin writes) ----

func (r *CatalogRepository) GetProduct(ctx context.Context, id uuid.UUID) (*model.Product, error) {
	return getOne[model.Product](ctx, r.db, `SELECT `+productCols+` FROM products WHERE id = $1`, id)
}

func (r *CatalogRepository) GetActiveProductBySlug(ctx context.Context, slug string) (*model.Product, error) {
	return getOne[model.Product](ctx, r.db, `SELECT `+productCols+` FROM products
		WHERE slug = $1 AND status = 'active'`, slug)
}

func (r *CatalogRepository) InsertProduct(ctx context.Context, p *model.Product) (*model.Product, error) {
	return getOne[model.Product](ctx, r.db, `
		INSERT INTO products (name, slug, description, category_id, size_chart_id, hsn_code, status, attributes,
			care, set_contents, country_of_origin, is_returnable)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING `+productCols,
		p.Name, p.Slug, p.Description, p.CategoryID, p.SizeChartID, p.HSNCode, p.Status, p.Attributes,
		p.Care, p.SetContents, p.CountryOfOrigin, p.IsReturnable)
}

func (r *CatalogRepository) UpdateProduct(ctx context.Context, p *model.Product) (*model.Product, error) {
	return getOne[model.Product](ctx, r.db, `
		UPDATE products SET name = $2, slug = $3, description = $4, category_id = $5, size_chart_id = $6,
			hsn_code = $7, status = $8, attributes = $9, care = $10, set_contents = $11,
			country_of_origin = $12, is_returnable = $13
		WHERE id = $1 RETURNING `+productCols,
		p.ID, p.Name, p.Slug, p.Description, p.CategoryID, p.SizeChartID, p.HSNCode, p.Status, p.Attributes,
		p.Care, p.SetContents, p.CountryOfOrigin, p.IsReturnable)
}

// UpsertProductBySlug is for CSV import. An empty Status keeps an existing product's status
// (new products start as draft), so a stock-only sheet can't unpublish live products.
func (r *CatalogRepository) UpsertProductBySlug(ctx context.Context, p *model.Product) (uuid.UUID, error) {
	var status *string
	if p.Status != "" {
		status = &p.Status
	}
	var id uuid.UUID
	err := r.db.QueryRow(ctx, `
		INSERT INTO products (name, slug, description, category_id, size_chart_id, hsn_code, status, attributes,
			care, set_contents, country_of_origin, is_returnable)
		VALUES ($1, $2, $3, $4, $5, $6, COALESCE($7::text, 'draft'), $8, $9, $10, $11, $12)
		ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, description = EXCLUDED.description,
			category_id = EXCLUDED.category_id, size_chart_id = EXCLUDED.size_chart_id, hsn_code = EXCLUDED.hsn_code,
			status = COALESCE($7::text, products.status), attributes = EXCLUDED.attributes, care = EXCLUDED.care,
			set_contents = EXCLUDED.set_contents, country_of_origin = EXCLUDED.country_of_origin,
			is_returnable = EXCLUDED.is_returnable
		RETURNING id`,
		p.Name, p.Slug, p.Description, p.CategoryID, p.SizeChartID, p.HSNCode, status, p.Attributes,
		p.Care, p.SetContents, p.CountryOfOrigin, p.IsReturnable).Scan(&id)
	return id, err
}

// UpsertVariant inserts or updates a variant by SKU. ok is false when the SKU already belongs
// to another product. Stock of an existing variant changes only when setStock is true: product
// edits must not overwrite stock that orders are decrementing concurrently.
func (r *CatalogRepository) UpsertVariant(ctx context.Context, productID uuid.UUID, v *model.Variant, setStock bool) (bool, error) {
	var id uuid.UUID
	err := r.db.QueryRow(ctx, `
		INSERT INTO product_variants (product_id, sku, size, color, mrp_paise, price_paise, stock, weight_g, is_active, position)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (sku) DO UPDATE SET size = EXCLUDED.size, color = EXCLUDED.color,
			mrp_paise = EXCLUDED.mrp_paise, price_paise = EXCLUDED.price_paise, weight_g = EXCLUDED.weight_g,
			is_active = EXCLUDED.is_active, position = EXCLUDED.position,
			stock = CASE WHEN $11::boolean THEN EXCLUDED.stock ELSE product_variants.stock END
		WHERE product_variants.product_id = EXCLUDED.product_id
		RETURNING id`,
		productID, v.SKU, v.Size, v.Color, v.MRPPaise, v.PricePaise, v.Stock, v.WeightG, v.IsActive, v.Position,
		setStock).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// DeactivateVariantsExcept hides variants dropped from a product edit. They are kept, not
// deleted, because carts and orders reference them.
func (r *CatalogRepository) DeactivateVariantsExcept(ctx context.Context, productID uuid.UUID, skus []string) error {
	_, err := r.db.Exec(ctx, `UPDATE product_variants SET is_active = false
		WHERE product_id = $1 AND is_active AND NOT (sku = ANY($2))`, productID, skus)
	return err
}

func (r *CatalogRepository) ListVariants(ctx context.Context, productID uuid.UUID, activeOnly bool) ([]model.Variant, error) {
	return getAll[model.Variant](ctx, r.db, `SELECT `+variantCols+` FROM product_variants
		WHERE product_id = $1 AND (is_active OR NOT $2) ORDER BY position, created_at`, productID, activeOnly)
}

func (r *CatalogRepository) ReplaceImages(ctx context.Context, productID uuid.UUID, imgs []model.ProductImage) error {
	if _, err := r.db.Exec(ctx, `DELETE FROM product_images WHERE product_id = $1`, productID); err != nil {
		return err
	}
	if len(imgs) == 0 {
		return nil
	}
	urls, colors, alts, pos := make([]string, len(imgs)), make([]*string, len(imgs)), make([]*string, len(imgs)), make([]int32, len(imgs))
	for i, im := range imgs {
		urls[i], colors[i], alts[i], pos[i] = im.URL, im.Color, im.Alt, int32(i)
	}
	_, err := r.db.Exec(ctx, `
		INSERT INTO product_images (product_id, url, color, alt, position)
		SELECT $1, u, c, a, p FROM unnest($2::text[], $3::text[], $4::text[], $5::int[]) AS t(u, c, a, p)`,
		productID, urls, colors, alts, pos)
	return err
}

func (r *CatalogRepository) ListImages(ctx context.Context, productID uuid.UUID) ([]model.ProductImage, error) {
	return getAll[model.ProductImage](ctx, r.db, `SELECT `+imageCols+` FROM product_images
		WHERE product_id = $1 ORDER BY position, id`, productID)
}

// SlugsWithoutActiveVariant returns active products among ids that have nothing to sell.
func (r *CatalogRepository) SlugsWithoutActiveVariant(ctx context.Context, ids []uuid.UUID) ([]string, error) {
	rows, err := r.db.Query(ctx, `SELECT slug FROM products p WHERE id = ANY($1) AND status = 'active'
		AND NOT EXISTS (SELECT 1 FROM product_variants v WHERE v.product_id = p.id AND v.is_active)`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetStock sets stock to an absolute value, or adds delta when stock is nil.
func (r *CatalogRepository) SetStock(ctx context.Context, id uuid.UUID, stock, delta *int) (*model.Variant, error) {
	return getOne[model.Variant](ctx, r.db, `UPDATE product_variants
		SET stock = COALESCE($2::int, stock + $3::int) WHERE id = $1 RETURNING `+variantCols, id, stock, delta)
}

func (r *CatalogRepository) LowStock(ctx context.Context, threshold int) ([]model.LowStockItem, error) {
	return getAll[model.LowStockItem](ctx, r.db, `
		SELECT v.id AS variant_id, p.id AS product_id, p.name AS product_name, v.sku, v.size, v.color, v.stock, v.updated_at
		FROM product_variants v JOIN products p ON p.id = v.product_id
		WHERE v.is_active AND p.status = 'active' AND v.stock <= $1
		ORDER BY v.stock, p.name, v.position LIMIT 500`, threshold)
}

type AdminProductFilter struct {
	Q          string
	Status     string
	CategoryID *uuid.UUID
	Limit      int
	Offset     int
}

func (r *CatalogRepository) AdminListProducts(ctx context.Context, f AdminProductFilter) ([]model.AdminProductRow, error) {
	var a sqlArgs
	where := []string{"true"}
	if f.Status != "" {
		where = append(where, "p.status = "+a.add(f.Status))
	}
	if f.CategoryID != nil {
		where = append(where, "p.category_id = "+a.add(*f.CategoryID))
	}
	if f.Q != "" {
		q := a.add("%" + likeEscape(f.Q) + "%")
		where = append(where, "(p.name ILIKE "+q+" OR EXISTS (SELECT 1 FROM product_variants s WHERE s.product_id = p.id AND s.sku ILIKE "+q+"))")
	}
	return getAll[model.AdminProductRow](ctx, r.db, `
		SELECT p.id, p.name, p.slug, p.status, c.name AS category_name,
			count(v.id) FILTER (WHERE v.is_active)::int AS variant_count,
			coalesce(sum(v.stock) FILTER (WHERE v.is_active), 0)::int AS total_stock,
			min(v.price_paise) FILTER (WHERE v.is_active) AS min_price_paise,
			(SELECT i.url FROM product_images i WHERE i.product_id = p.id ORDER BY i.position, i.id LIMIT 1) AS image_url,
			p.updated_at, count(*) OVER () AS total
		FROM products p
		JOIN categories c ON c.id = p.category_id
		LEFT JOIN product_variants v ON v.product_id = p.id
		WHERE `+strings.Join(where, " AND ")+`
		GROUP BY p.id, c.name
		ORDER BY p.updated_at DESC, p.id
		LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}

// ---- storefront reads ----

type ProductFilter struct {
	Q            string
	CategorySlug string
	Sizes        []string
	Colors       []string
	MinPrice     int64 // paise; 0 = no bound
	MaxPrice     int64
	MinDiscount  int
	Attrs        map[string][]string
	InStock      bool
	WishlistOf   *uuid.UUID // only products this user saved
	Collection   string     // only products in this active collection (slug)
	Sort         string
	Limit        int
	Offset       int
}

type sqlArgs []any

func (a *sqlArgs) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

// productWhere filters active products by category subtree, search text and attributes.
func productWhere(f ProductFilter, a *sqlArgs) string {
	where := []string{"p.status = 'active'"}
	if f.CategorySlug != "" {
		where = append(where, `p.category_id IN (
			WITH RECURSIVE t AS (
				SELECT id FROM categories WHERE slug = `+a.add(f.CategorySlug)+` AND is_active
				UNION ALL
				SELECT c.id FROM categories c JOIN t ON c.parent_id = t.id WHERE c.is_active
			) SELECT id FROM t)`)
	}
	if tsq := searchTSQuery(f.Q); tsq != "" {
		where = append(where, "(p.search_vector @@ to_tsquery('english', "+a.add(tsq)+") OR "+
			a.add(strings.ToLower(f.Q))+" <% lower(p.name))")
	}
	if f.WishlistOf != nil {
		where = append(where, "p.id IN (SELECT product_id FROM wishlist_items WHERE user_id = "+a.add(*f.WishlistOf)+")")
	}
	if f.Collection != "" {
		where = append(where, "p.id IN (SELECT cp.product_id FROM collection_products cp JOIN collections c ON c.id = cp.collection_id "+
			"WHERE c.slug = "+a.add(f.Collection)+" AND c.is_active)")
	}
	keys := make([]string, 0, len(f.Attrs))
	for k := range f.Attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		where = append(where, "p.attributes -> "+a.add(k)+"::text ?| "+a.add(f.Attrs[k])+"::text[]")
	}
	return strings.Join(where, " AND ")
}

// variantWhere filters the variants that can make a product match: one variant must satisfy
// size, colour, price, discount and stock together.
func variantWhere(f ProductFilter, a *sqlArgs) string {
	where := []string{"v.product_id = p.id", "v.is_active"}
	if len(f.Sizes) > 0 {
		where = append(where, "v.size = ANY("+a.add(f.Sizes)+")")
	}
	if len(f.Colors) > 0 {
		where = append(where, "v.color = ANY("+a.add(f.Colors)+")")
	}
	if f.MinPrice > 0 {
		where = append(where, "v.price_paise >= "+a.add(f.MinPrice))
	}
	if f.MaxPrice > 0 {
		where = append(where, "v.price_paise <= "+a.add(f.MaxPrice))
	}
	if f.MinDiscount > 0 {
		where = append(where, "(v.mrp_paise - v.price_paise) * 100 >= "+a.add(f.MinDiscount)+" * v.mrp_paise")
	}
	if f.InStock {
		where = append(where, "v.stock > 0")
	}
	return strings.Join(where, " AND ")
}

// ponytail: variant filters run as a LATERAL aggregate per product. Fine for a few thousand
// products; denormalise min price / in-stock onto products when listing gets slow.
func (r *CatalogRepository) ListProductCards(ctx context.Context, f ProductFilter) ([]model.ProductCard, error) {
	var a sqlArgs
	pw := productWhere(f, &a)
	vw := variantWhere(f, &a)

	order := "p.created_at DESC"
	switch f.Sort {
	case "price_asc":
		order = "m.price_paise ASC"
	case "price_desc":
		order = "m.price_paise DESC"
	case "discount":
		order = "m.max_discount DESC"
	case "popular":
		order = "p.sold_count DESC, p.rating_avg DESC"
	case "featured": // the order staff set in the collection
		order = "(SELECT cp.position FROM collection_products cp JOIN collections c ON c.id = cp.collection_id " +
			"WHERE c.slug = " + a.add(f.Collection) + " AND cp.product_id = p.id)"
	case "relevance":
		if tsq := searchTSQuery(f.Q); tsq != "" {
			order = "ts_rank(p.search_vector, to_tsquery('english', " + a.add(tsq) + ")) + word_similarity(" +
				a.add(strings.ToLower(f.Q)) + ", lower(p.name)) DESC, p.sold_count DESC"
		}
	}

	rows, err := getAll[model.ProductCard](ctx, r.db, `
		SELECT p.id, p.name, p.slug, p.rating_avg, p.rating_count,
			m.price_paise, m.mrp_paise, m.in_stock, m.colors,
			(SELECT i.url FROM product_images i WHERE i.product_id = p.id ORDER BY i.position, i.id LIMIT 1) AS image_url,
			count(*) OVER () AS total
		FROM products p
		JOIN LATERAL (
			SELECT min(v.price_paise) AS price_paise,
				(array_agg(v.mrp_paise ORDER BY v.price_paise))[1] AS mrp_paise,
				max((v.mrp_paise - v.price_paise) * 100 / v.mrp_paise) AS max_discount,
				bool_or(v.stock > 0) AS in_stock,
				array_agg(DISTINCT v.color) AS colors
			FROM product_variants v WHERE `+vw+`
		) m ON m.price_paise IS NOT NULL
		WHERE `+pw+`
		ORDER BY `+order+`, p.id
		LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
	for i := range rows {
		rows[i].DiscountPct = model.DiscountPct(rows[i].MRPPaise, rows[i].PricePaise)
	}
	return rows, err
}

// Facets lists filter options for the products matching category and search text.
func (r *CatalogRepository) Facets(ctx context.Context, f ProductFilter) (*model.Facets, error) {
	var a sqlArgs
	pw := productWhere(ProductFilter{Q: f.Q, CategorySlug: f.CategorySlug, Collection: f.Collection}, &a)
	out := &model.Facets{Attributes: map[string][]model.FacetValue{}}

	variantFacet := func(col string) ([]model.FacetValue, error) {
		return getAll[model.FacetValue](ctx, r.db, `
			SELECT v.`+col+` AS value, count(DISTINCT p.id)::int AS count
			FROM products p JOIN product_variants v ON v.product_id = p.id AND v.is_active
			WHERE `+pw+` GROUP BY v.`+col+` ORDER BY count DESC, value`, a...)
	}
	var err error
	if out.Sizes, err = variantFacet("size"); err != nil {
		return nil, err
	}
	sortSizes(out.Sizes)
	if out.Colors, err = variantFacet("color"); err != nil {
		return nil, err
	}

	type attrRow struct {
		Key   string `db:"key"`
		Value string `db:"value"`
		Count int    `db:"count"`
	}
	attrs, err := getAll[attrRow](ctx, r.db, `
		SELECT e.key, x.value, count(*)::int AS count
		FROM products p
		CROSS JOIN LATERAL jsonb_each(p.attributes) AS e(key, vals)
		CROSS JOIN LATERAL jsonb_array_elements_text(e.vals) AS x(value)
		WHERE `+pw+` GROUP BY e.key, x.value ORDER BY e.key, count DESC, x.value`, a...)
	if err != nil {
		return nil, err
	}
	for _, ar := range attrs {
		out.Attributes[ar.Key] = append(out.Attributes[ar.Key], model.FacetValue{Value: ar.Value, Count: ar.Count})
	}

	err = r.db.QueryRow(ctx, `
		SELECT coalesce(min(v.price_paise), 0), coalesce(max(v.price_paise), 0)
		FROM products p JOIN product_variants v ON v.product_id = p.id AND v.is_active
		WHERE `+pw, a...).Scan(&out.MinPricePaise, &out.MaxPricePaise)
	return out, err
}

func (r *CatalogRepository) Suggest(ctx context.Context, q string) ([]model.Suggestion, error) {
	like := "%" + likeEscape(q) + "%"
	return getAll[model.Suggestion](ctx, r.db, `
		(SELECT 'category' AS type, name, slug FROM categories
			WHERE is_active AND name ILIKE $1 ORDER BY position, name LIMIT 3)
		UNION ALL
		(SELECT 'product', name, slug FROM products
			WHERE status = 'active' AND (name ILIKE $1 OR $2 <% lower(name))
			ORDER BY word_similarity($2, lower(name)) DESC, sold_count DESC LIMIT 8)`, like, strings.ToLower(q))
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// searchSynonyms covers Hinglish and alternate spellings shoppers type.
var searchSynonyms = map[string][]string{
	"kurti": {"kurta"}, "kurta": {"kurti"}, "kurtis": {"kurta"}, "kurtas": {"kurti"},
	"saree": {"sari"}, "sari": {"saree"}, "sarees": {"sari"},
	"lehenga": {"lehnga", "lengha", "ghagra"}, "lehnga": {"lehenga"}, "lengha": {"lehenga"}, "ghagra": {"lehenga"},
	"dupatta": {"chunni", "chunri", "odhni"}, "chunni": {"dupatta"}, "chunri": {"dupatta"}, "odhni": {"dupatta"},
	"salwar": {"shalwar"}, "shalwar": {"salwar"},
	"churidar": {"chudidar"}, "chudidar": {"churidar"},
	"anarkali": {"anarkli"}, "anarkli": {"anarkali"},
	"palazzo": {"plazo", "palazzos"}, "plazo": {"palazzo"},
	"chikankari": {"chikan"}, "chikan": {"chikankari"},
	"bandhani": {"bandhej"}, "bandhej": {"bandhani"},
	"ajrakh": {"ajrak"}, "ajrak": {"ajrakh"},
	"kaftan": {"caftan"}, "caftan": {"kaftan"},
}

// searchTSQuery turns free text into a prefix-matching tsquery string such as
// "(kurti:* | kurta:*) & (cotton:*)". Only [a-z0-9] survives, so it is safe for to_tsquery.
func searchTSQuery(q string) string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	var groups []string
	for _, w := range words {
		if len(w) < 2 {
			continue
		}
		terms := append([]string{w}, searchSynonyms[w]...)
		for i := range terms {
			terms[i] += ":*"
		}
		groups = append(groups, "("+strings.Join(terms, " | ")+")")
		if len(groups) == 8 {
			break
		}
	}
	return strings.Join(groups, " & ")
}

var sizeRank = map[string]int{"XXS": 1, "XS": 2, "S": 3, "M": 4, "L": 5, "XL": 6, "XXL": 7, "2XL": 7,
	"XXXL": 8, "3XL": 8, "4XL": 9, "5XL": 10, "6XL": 11, "FREE SIZE": 50, "FREESIZE": 50}

// sortSizes orders letter sizes small to large, then numeric sizes, then anything else.
func sortSizes(vals []model.FacetValue) {
	key := func(s string) (int, float64, string) {
		u := strings.ToUpper(strings.TrimSpace(s))
		if r, ok := sizeRank[u]; ok {
			return 0, float64(r), u
		}
		if n, err := strconv.ParseFloat(u, 64); err == nil {
			return 1, n, u
		}
		return 2, 0, u
	}
	sort.SliceStable(vals, func(i, j int) bool {
		gi, ni, si := key(vals[i].Value)
		gj, nj, sj := key(vals[j].Value)
		if gi != gj {
			return gi < gj
		}
		if ni != nj {
			return ni < nj
		}
		return si < sj
	})
}
