package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"reet/backend/internal/errs"
	"reet/backend/internal/lib/storage"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
	"reet/backend/internal/validation"
)

type CatalogService struct {
	server   *server.Server
	repo     *repository.CatalogRepository
	storage  *storage.Client
	settings *SettingsService
}

func NewCatalogService(s *server.Server, repos *repository.Repositories, settings *SettingsService) *CatalogService {
	return &CatalogService{server: s, repo: repos.Catalog, storage: storage.New(s.Config.Storage), settings: settings}
}

const (
	pgForeignKeyViolation = "23503"
	pgCheckViolation      = "23514"
)

func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func notFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.NewNotFoundError(what+" not found", true, nil)
	}
	return err
}

// ---- categories ----

// CategoryTree returns active categories nested under their parents.
func (s *CatalogService) CategoryTree(ctx context.Context) ([]*model.Category, error) {
	flat, err := s.repo.ListCategories(ctx, true)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]*model.Category, len(flat))
	for i := range flat {
		byID[flat[i].ID] = &flat[i]
	}
	roots := []*model.Category{}
	for i := range flat {
		c := &flat[i]
		if c.ParentID == nil {
			roots = append(roots, c)
		} else if parent, ok := byID[*c.ParentID]; ok {
			parent.Children = append(parent.Children, c)
		} // a child of an inactive parent is hidden with it
	}
	return roots, nil
}

func (s *CatalogService) AdminCategories(ctx context.Context) ([]model.Category, error) {
	return s.repo.ListCategories(ctx, false)
}

func (s *CatalogService) SaveCategory(ctx context.Context, c *model.Category) (*model.Category, error) {
	if c.ID == uuid.Nil {
		return s.repo.CreateCategory(ctx, c)
	}
	if c.ParentID != nil {
		loop, err := s.repo.InSubtree(ctx, c.ID, *c.ParentID)
		if err != nil {
			return nil, err
		}
		if loop {
			return nil, errs.BadRequest("CATEGORY_LOOP", "A category can't be moved under itself or its own subcategory")
		}
	}
	saved, err := s.repo.UpdateCategory(ctx, c)
	return saved, notFound(err, "Category")
}

func (s *CatalogService) DeleteCategory(ctx context.Context, id uuid.UUID) error {
	ok, err := s.repo.DeleteCategory(ctx, id)
	if pgCode(err) == pgForeignKeyViolation {
		return errs.NewConflictError("CATEGORY_IN_USE", "Move its products and subcategories first, or mark it inactive")
	}
	if err == nil && !ok {
		return errs.NewNotFoundError("Category not found", true, nil)
	}
	return err
}

// ---- size charts ----

func (s *CatalogService) ListSizeCharts(ctx context.Context) ([]model.SizeChart, error) {
	return s.repo.ListSizeCharts(ctx)
}

func (s *CatalogService) SaveSizeChart(ctx context.Context, c *model.SizeChart) (*model.SizeChart, error) {
	for i, row := range c.Chart.Rows {
		if len(row) != len(c.Chart.Columns) {
			return nil, errs.BadRequest("SIZE_CHART_INVALID",
				fmt.Sprintf("Row %d has %d cells but there are %d columns", i+1, len(row), len(c.Chart.Columns)))
		}
	}
	saved, err := s.repo.SaveSizeChart(ctx, c)
	return saved, notFound(err, "Size chart")
}

func (s *CatalogService) DeleteSizeChart(ctx context.Context, id uuid.UUID) error {
	ok, err := s.repo.DeleteSizeChart(ctx, id)
	if err == nil && !ok {
		return errs.NewNotFoundError("Size chart not found", true, nil)
	}
	return err
}

// ---- products (admin) ----

var (
	hsnRegex     = regexp.MustCompile(`^[0-9]{4,8}$`)
	attrKeyRegex = regexp.MustCompile(`^[a-z][a-z_]{1,29}$`)
)

// normalizeProduct trims input, fills the slug from the name and lower-cases attributes so
// facets group cleanly.
func normalizeProduct(p *model.Product, vs []model.Variant, imgs []model.ProductImage) {
	p.Name = strings.TrimSpace(p.Name)
	p.Slug = strings.TrimSpace(p.Slug)
	if p.Slug == "" {
		p.Slug = validation.Slugify(p.Name)
	}
	p.HSNCode = strings.TrimSpace(p.HSNCode)
	p.Description = strings.TrimSpace(p.Description)
	if p.CountryOfOrigin = strings.TrimSpace(p.CountryOfOrigin); p.CountryOfOrigin == "" {
		p.CountryOfOrigin = "India"
	}
	attrs := make(map[string][]string, len(p.Attributes))
	for k, vals := range p.Attributes {
		k = strings.ToLower(strings.TrimSpace(k))
		seen := map[string]bool{}
		for _, v := range vals {
			v = strings.ToLower(strings.TrimSpace(v))
			if v != "" && !seen[v] {
				seen[v] = true
				attrs[k] = append(attrs[k], v)
			}
		}
	}
	p.Attributes = attrs
	for i := range vs {
		vs[i].SKU = strings.TrimSpace(vs[i].SKU)
		vs[i].Size = strings.TrimSpace(vs[i].Size)
		vs[i].Color = strings.TrimSpace(vs[i].Color)
		vs[i].Position = i
	}
	for i := range imgs {
		imgs[i].URL = strings.TrimSpace(imgs[i].URL)
	}
}

// productProblems checks everything the API and the CSV import must agree on.
func productProblems(p *model.Product, vs []model.Variant, imgs []model.ProductImage) []errs.FieldError {
	var out []errs.FieldError
	bad := func(field, msg string) { out = append(out, errs.FieldError{Field: field, Error: msg}) }

	if n := len(p.Name); n < 2 || n > 200 {
		bad("name", "must be 2-200 characters")
	}
	if !validation.IsSlug(p.Slug) || len(p.Slug) > 100 {
		bad("slug", "must be lower-case letters, digits and single hyphens (set one if the name has no English letters)")
	} else if p.Slug == "facets" {
		bad("slug", "is reserved: GET /products/facets uses it")
	}
	if !hsnRegex.MatchString(p.HSNCode) {
		bad("hsnCode", "must be a 4-8 digit HSN code")
	}
	if len(p.Description) > 10000 {
		bad("description", "must be at most 10000 characters")
	}
	switch p.Status {
	case model.ProductDraft, model.ProductActive, model.ProductArchived:
	case "":
		// import only: keep the current status
	default:
		bad("status", "must be draft, active or archived")
	}
	if len(p.Attributes) > 20 {
		bad("attributes", "at most 20 attributes")
	}
	for k, vals := range p.Attributes {
		if !attrKeyRegex.MatchString(k) {
			bad("attributes."+k, "keys are lower-case letters and underscores, e.g. fabric, sleeve_length")
		}
		if len(vals) == 0 || len(vals) > 10 {
			bad("attributes."+k, "needs 1-10 values")
		}
		for _, v := range vals {
			if len(v) > 50 {
				bad("attributes."+k, "values must be at most 50 characters")
				break
			}
		}
	}

	if len(vs) == 0 || len(vs) > 100 {
		bad("variants", "needs 1-100 variants")
	}
	skus, combos, active := map[string]bool{}, map[string]bool{}, 0
	for i, v := range vs {
		f := fmt.Sprintf("variants[%d].", i)
		if !validation.IsSKU(v.SKU) {
			bad(f+"sku", "must be 2-64 letters, digits, '.', '_' or '-'")
		} else if skus[v.SKU] {
			bad(f+"sku", "SKU "+v.SKU+" is repeated")
		}
		skus[v.SKU] = true
		if v.Size == "" || len(v.Size) > 20 {
			bad(f+"size", "must be 1-20 characters")
		}
		if v.Color == "" || len(v.Color) > 30 {
			bad(f+"color", "must be 1-30 characters")
		}
		combo := strings.ToLower(v.Size + "\x00" + v.Color)
		if combos[combo] {
			bad(f+"size", v.Size+" / "+v.Color+" is repeated")
		}
		combos[combo] = true
		if v.MRPPaise <= 0 || v.PricePaise <= 0 {
			bad(f+"pricePaise", "MRP and price must be above zero")
		} else if v.PricePaise > v.MRPPaise {
			bad(f+"pricePaise", "price can't be above MRP")
		}
		if v.Stock < 0 {
			bad(f+"stock", "can't be negative")
		}
		if v.WeightG < 0 || v.WeightG > 20000 {
			bad(f+"weightG", "must be 0-20000 grams")
		}
		if v.IsActive {
			active++
		}
	}
	if p.Status == model.ProductActive && active == 0 {
		bad("status", "an active product needs at least one active variant")
	}

	if len(imgs) > 20 {
		bad("images", "at most 20 images")
	}
	for i, im := range imgs {
		if u, err := url.Parse(im.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad(fmt.Sprintf("images[%d].url", i), "must be an http(s) URL")
		}
	}
	return out
}

func invalidProduct(problems []errs.FieldError) error {
	code := "PRODUCT_INVALID"
	return errs.NewBadRequestError("Fix the highlighted fields", true, &code, problems, nil)
}

// SaveProduct creates (p.ID nil) or replaces a product with its variants and images in one
// transaction. Variants left out are deactivated; existing variants keep their stock (use
// SetStock or the CSV import to change it).
func (s *CatalogService) SaveProduct(ctx context.Context, p *model.Product, vs []model.Variant, imgs []model.ProductImage) (*model.AdminProduct, error) {
	if p.Status == "" {
		p.Status = model.ProductDraft
	}
	normalizeProduct(p, vs, imgs)
	if problems := productProblems(p, vs, imgs); len(problems) > 0 {
		return nil, invalidProduct(problems)
	}

	var id uuid.UUID
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		var saved *model.Product
		var err error
		if p.ID == uuid.Nil {
			saved, err = repo.InsertProduct(ctx, p)
		} else {
			saved, err = repo.UpdateProduct(ctx, p)
		}
		if err != nil {
			return notFound(err, "Product")
		}
		id = saved.ID
		skus := make([]string, len(vs))
		for i := range vs {
			skus[i] = vs[i].SKU
			ok, err := repo.UpsertVariant(ctx, id, &vs[i], false)
			if err != nil {
				return err
			}
			if !ok {
				return errs.NewConflictError("SKU_TAKEN", "SKU "+vs[i].SKU+" already belongs to another product")
			}
		}
		if err := repo.DeactivateVariantsExcept(ctx, id, skus); err != nil {
			return err
		}
		return repo.ReplaceImages(ctx, id, imgs)
	})
	if err != nil {
		return nil, err
	}
	return s.AdminGetProduct(ctx, id)
}

func (s *CatalogService) AdminGetProduct(ctx context.Context, id uuid.UUID) (*model.AdminProduct, error) {
	p, err := s.repo.GetProduct(ctx, id)
	if err != nil {
		return nil, notFound(err, "Product")
	}
	out := &model.AdminProduct{Product: *p}
	if out.Variants, err = s.repo.ListVariants(ctx, id, false); err != nil {
		return nil, err
	}
	out.Images, err = s.repo.ListImages(ctx, id)
	return out, err
}

func (s *CatalogService) AdminListProducts(ctx context.Context, f repository.AdminProductFilter, page, limit int) (*model.PaginatedResponse[model.AdminProductRow], error) {
	page, f.Limit, f.Offset = paginate(page, limit, 50, 200)
	rows, err := s.repo.AdminListProducts(ctx, f)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, f.Limit, total), nil
}

// SetStock sets a variant's stock (stock) or adjusts it (delta, e.g. -2 for damaged pieces).
func (s *CatalogService) SetStock(ctx context.Context, id uuid.UUID, stock, delta *int) (*model.Variant, error) {
	v, err := s.repo.SetStock(ctx, id, stock, delta)
	if pgCode(err) == pgCheckViolation {
		return nil, errs.BadRequest("STOCK_NEGATIVE", "Stock can't go below zero")
	}
	return v, notFound(err, "Variant")
}

func (s *CatalogService) LowStock(ctx context.Context, threshold int) ([]model.LowStockItem, error) {
	return s.repo.LowStock(ctx, threshold)
}

// PresignImage returns a one-time form for uploading an image straight to storage.
func (s *CatalogService) PresignImage(ctx context.Context, folder, contentType string) (*storage.Upload, error) {
	up, err := s.storage.PresignImage(ctx, folder, contentType)
	if errors.Is(err, storage.ErrNotConfigured) {
		return nil, &errs.HTTPError{Code: "STORAGE_NOT_CONFIGURED", Message: "Image uploads are not set up on this server",
			Status: http.StatusServiceUnavailable, Override: true}
	}
	return up, err
}

// ---- storefront ----

func (s *CatalogService) ListProducts(ctx context.Context, f repository.ProductFilter, page, limit int) (*model.PaginatedResponse[model.ProductCard], error) {
	if f.Sort == "" || f.Sort == "featured" && f.Collection == "" {
		f.Sort = "new"
		if strings.TrimSpace(f.Q) != "" {
			f.Sort = "relevance"
		} else if f.Collection != "" {
			f.Sort = "featured"
		}
	}
	page, f.Limit, f.Offset = paginate(page, limit, 24, 60)
	rows, err := s.repo.ListProductCards(ctx, f)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, f.Limit, total), nil
}

func (s *CatalogService) Facets(ctx context.Context, f repository.ProductFilter) (*model.Facets, error) {
	return s.repo.Facets(ctx, f)
}

func (s *CatalogService) ProductPage(ctx context.Context, slug string) (*model.ProductPage, error) {
	p, err := s.repo.GetActiveProductBySlug(ctx, slug)
	if err != nil {
		return nil, notFound(err, "Product")
	}
	vs, err := s.repo.ListVariants(ctx, p.ID, true)
	if err != nil {
		return nil, err
	}
	page := &model.ProductPage{
		ID: p.ID, Name: p.Name, Slug: p.Slug, Description: p.Description, Attributes: p.Attributes,
		Care: p.Care, SetContents: p.SetContents, CountryOfOrigin: p.CountryOfOrigin, IsReturnable: p.IsReturnable,
		RatingAvg: p.RatingAvg, RatingCount: p.RatingCount, Variants: make([]model.StoreVariant, len(vs)),
	}
	for i, v := range vs {
		sv := model.StoreVariant{ID: v.ID, SKU: v.SKU, Size: v.Size, Color: v.Color, MRPPaise: v.MRPPaise,
			PricePaise: v.PricePaise, DiscountPct: model.DiscountPct(v.MRPPaise, v.PricePaise), InStock: v.Stock > 0}
		if v.Stock > 0 && v.Stock <= 5 {
			n := v.Stock
			sv.OnlyLeft = &n
		}
		page.Variants[i] = sv
	}
	if page.Images, err = s.repo.ListImages(ctx, p.ID); err != nil {
		return nil, err
	}
	if page.Breadcrumbs, err = s.repo.Breadcrumbs(ctx, p.CategoryID); err != nil {
		return nil, err
	}
	if p.SizeChartID != nil {
		chart, err := s.repo.GetSizeChart(ctx, *p.SizeChartID)
		if err != nil {
			return nil, err
		}
		page.SizeChart = &chart.Chart
	}
	st, err := s.settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	page.Legal = model.LegalInfo{Manufacturer: st.Store.Manufacturer, CountryOfOrigin: p.CountryOfOrigin,
		CustomerCarePhone: st.Store.CustomerCarePhone, CustomerCareEmail: st.Store.CustomerCareEmail}
	if p.IsReturnable {
		page.Legal.ReturnWindowDays = st.Returns.WindowDays
	}
	return page, nil
}

func (s *CatalogService) Suggest(ctx context.Context, q string) ([]model.Suggestion, error) {
	if q = strings.TrimSpace(q); len(q) < 2 {
		return []model.Suggestion{}, nil
	}
	return s.repo.Suggest(ctx, q)
}

// paginate turns 1-based page/limit (0 = default) into page, limit, offset.
func paginate(page, limit, def, maxLimit int) (int, int, int) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = def
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	return page, limit, (page - 1) * limit
}

func pageOf[T any](rows []T, page, limit, total int) *model.PaginatedResponse[T] {
	return &model.PaginatedResponse[T]{Data: rows, Page: page, Limit: limit, Total: total,
		TotalPages: (total + limit - 1) / limit}
}
