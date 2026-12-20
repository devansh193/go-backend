package handler

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/errs"
	"reet/backend/internal/lib/storage"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

type CatalogHandler struct {
	Handler
	catalog *service.CatalogService
}

func NewCatalogHandler(s *server.Server, catalog *service.CatalogService) *CatalogHandler {
	return &CatalogHandler{Handler: NewHandler(s), catalog: catalog}
}

// ---- storefront ----

type ListProductsRequest struct {
	Q           string   `query:"q" validate:"max=100"`
	Category    string   `query:"category" validate:"omitempty,slug,max=100"`
	Size        []string `query:"size" validate:"max=20,dive,max=20"`
	Color       []string `query:"color" validate:"max=20,dive,max=30"`
	MinPrice    int64    `query:"minPrice" validate:"min=0"`
	MaxPrice    int64    `query:"maxPrice" validate:"min=0"`
	MinDiscount int      `query:"minDiscount" validate:"min=0,max=95"`
	InStock     bool     `query:"inStock"`
	Collection  string   `query:"collection" validate:"omitempty,slug,max=100"`
	Sort        string   `query:"sort" validate:"omitempty,oneof=relevance new price_asc price_desc discount popular featured"` // featured: a collection's own order, its default
	Page        int      `query:"page" validate:"min=0,max=1000"`
	Limit       int      `query:"limit" validate:"min=0,max=60"`
}

func (r *ListProductsRequest) Validate() error {
	r.Size, r.Color = splitCSV(r.Size), splitCSV(r.Color)
	return validation.Struct(r)
}

// splitCSV accepts both ?size=S&size=M and ?size=S,M.
func splitCSV(vals []string) []string {
	var out []string
	for _, v := range vals {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// attrFilters reads ?attr[fabric]=cotton,silk&attr[occasion]=festive.
func attrFilters(c echo.Context) map[string][]string {
	out := map[string][]string{}
	for key, vals := range c.QueryParams() {
		name, ok := strings.CutPrefix(key, "attr[")
		if !ok || !strings.HasSuffix(name, "]") || len(out) >= 10 {
			continue
		}
		name = strings.ToLower(strings.TrimSuffix(name, "]"))
		for _, v := range splitCSV(vals) {
			out[name] = append(out[name], strings.ToLower(v))
		}
	}
	return out
}

func (r *ListProductsRequest) filter(c echo.Context) repository.ProductFilter {
	return repository.ProductFilter{
		Q: strings.TrimSpace(r.Q), CategorySlug: r.Category, Sizes: r.Size, Colors: r.Color,
		MinPrice: r.MinPrice, MaxPrice: r.MaxPrice, MinDiscount: r.MinDiscount, InStock: r.InStock,
		Attrs: attrFilters(c), Sort: r.Sort, Collection: r.Collection,
	}
}

// CategoryTree lists active categories nested under their parents.
func (h *CatalogHandler) CategoryTree(c echo.Context, _ *EmptyRequest) (*model.ListResponse[*model.Category], error) {
	return listOf(h.catalog.CategoryTree(c.Request().Context()))
}

// ListProducts lists active products as cards, with search, filters and sorting. Prices are in
// paise. category is a slug and includes its subcategories. size and color take repeated keys or
// a comma list (size=S&size=M or size=S,M). Attribute filters use attr[name]=value, for example
// attr[fabric]=cotton,silk&attr[occasion]=festive, up to 10 attributes.
func (h *CatalogHandler) ListProducts(c echo.Context, req *ListProductsRequest) (*model.PaginatedResponse[model.ProductCard], error) {
	return h.catalog.ListProducts(c.Request().Context(), req.filter(c), req.Page, req.Limit)
}

// Facets lists the sizes, colours, attributes and price range available under the same filters as
// ListProducts.
func (h *CatalogHandler) Facets(c echo.Context, req *ListProductsRequest) (*model.Facets, error) {
	return h.catalog.Facets(c.Request().Context(), req.filter(c))
}

type SlugRequest struct {
	Slug string `param:"slug" validate:"required,slug,max=100"`
}

func (r *SlugRequest) Validate() error { return validation.Struct(r) }

// ProductPage returns one product with its variants and stock, images, size chart and legal
// details.
func (h *CatalogHandler) ProductPage(c echo.Context, req *SlugRequest) (*model.ProductPage, error) {
	return h.catalog.ProductPage(c.Request().Context(), req.Slug)
}

type SuggestRequest struct {
	Q string `query:"q" validate:"max=100"`
}

func (r *SuggestRequest) Validate() error { return validation.Struct(r) }

// Suggest returns search suggestions as the shopper types.
func (h *CatalogHandler) Suggest(c echo.Context, req *SuggestRequest) (*model.ListResponse[model.Suggestion], error) {
	return listOf(h.catalog.Suggest(c.Request().Context(), req.Q))
}

// ---- admin: categories and size charts ----

// AdminCategories lists all categories, inactive ones included, as a flat list.
func (h *CatalogHandler) AdminCategories(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.Category], error) {
	return listOf(h.catalog.AdminCategories(c.Request().Context()))
}

type CategoryRequest struct {
	ID          uuid.UUID  `param:"id"`
	ParentID    *uuid.UUID `json:"parentId"`
	Name        string     `json:"name" validate:"required,min=2,max=80"`
	Slug        string     `json:"slug" validate:"required,slug,max=80"`
	Description *string    `json:"description" validate:"omitempty,max=2000"`
	ImageURL    *string    `json:"imageUrl" validate:"omitempty,url,max=500"`
	Position    int        `json:"position" validate:"min=0,max=10000"`
	IsActive    *bool      `json:"isActive"`
}

func (r *CategoryRequest) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Slug = strings.TrimSpace(r.Slug); r.Slug == "" {
		r.Slug = validation.Slugify(r.Name)
	}
	return validation.Struct(r)
}

// SaveCategory creates a category, or replaces the one named in the path.
func (h *CatalogHandler) SaveCategory(c echo.Context, req *CategoryRequest) (*model.Category, error) {
	cat := &model.Category{ParentID: req.ParentID, Name: req.Name, Slug: req.Slug, Description: req.Description,
		ImageURL: req.ImageURL, Position: req.Position, IsActive: req.IsActive == nil || *req.IsActive}
	cat.ID = req.ID
	return h.catalog.SaveCategory(c.Request().Context(), cat)
}

// DeleteCategory deletes a category. It fails while products or subcategories still use it.
func (h *CatalogHandler) DeleteCategory(c echo.Context, req *IDRequest) error {
	return h.catalog.DeleteCategory(c.Request().Context(), req.ID)
}

// ListSizeCharts lists all size charts.
func (h *CatalogHandler) ListSizeCharts(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.SizeChart], error) {
	return listOf(h.catalog.ListSizeCharts(c.Request().Context()))
}

type SizeChartRequest struct {
	ID    uuid.UUID            `param:"id"`
	Name  string               `json:"name" validate:"required,min=2,max=80"`
	Chart model.SizeChartTable `json:"chart"`
}

func (r *SizeChartRequest) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	return validation.Struct(r)
}

// SaveSizeChart creates a size chart, or replaces the one named in the path. Every row needs one
// cell per column.
func (h *CatalogHandler) SaveSizeChart(c echo.Context, req *SizeChartRequest) (*model.SizeChart, error) {
	chart := &model.SizeChart{Name: req.Name, Chart: req.Chart}
	chart.ID = req.ID
	return h.catalog.SaveSizeChart(c.Request().Context(), chart)
}

// DeleteSizeChart deletes a size chart. Products that used it are left without one.
func (h *CatalogHandler) DeleteSizeChart(c echo.Context, req *IDRequest) error {
	return h.catalog.DeleteSizeChart(c.Request().Context(), req.ID)
}

// ---- admin: products and stock ----

type AdminListProductsRequest struct {
	Q          string `query:"q" validate:"max=100"`
	Status     string `query:"status" validate:"omitempty,oneof=draft active archived"`
	CategoryID string `query:"categoryId" validate:"omitempty,uuid"`
	Page       int    `query:"page" validate:"min=0"`
	Limit      int    `query:"limit" validate:"min=0,max=200"`
}

func (r *AdminListProductsRequest) Validate() error { return validation.Struct(r) }

// AdminListProducts lists products in any status, with search and status and category filters.
func (h *CatalogHandler) AdminListProducts(c echo.Context, req *AdminListProductsRequest) (*model.PaginatedResponse[model.AdminProductRow], error) {
	f := repository.AdminProductFilter{Q: strings.TrimSpace(req.Q), Status: req.Status}
	if req.CategoryID != "" {
		id := uuid.MustParse(req.CategoryID) // validated above
		f.CategoryID = &id
	}
	return h.catalog.AdminListProducts(c.Request().Context(), f, req.Page, req.Limit)
}

// AdminGetProduct returns a product with all its variants and images, for editing.
func (h *CatalogHandler) AdminGetProduct(c echo.Context, req *IDRequest) (*model.AdminProduct, error) {
	return h.catalog.AdminGetProduct(c.Request().Context(), req.ID)
}

type VariantInput struct {
	SKU        string `json:"sku"`
	Size       string `json:"size"`
	Color      string `json:"color"`
	MRPPaise   int64  `json:"mrpPaise"`
	PricePaise int64  `json:"pricePaise"`
	Stock      int    `json:"stock"` // used only when the variant is new
	WeightG    int    `json:"weightG"`
	IsActive   *bool  `json:"isActive"`
}

type ImageInput struct {
	URL   string  `json:"url"`
	Color *string `json:"color"`
	Alt   *string `json:"alt" validate:"omitempty,max=200"`
}

// ProductRequest creates or fully replaces a product. Business rules (prices, SKUs, slug,
// attributes) are checked in the service so the CSV import applies the same ones.
type ProductRequest struct {
	ID              uuid.UUID           `param:"id"`
	Name            string              `json:"name"`
	Slug            string              `json:"slug"`
	Description     string              `json:"description"`
	CategoryID      uuid.UUID           `json:"categoryId" validate:"required"`
	SizeChartID     *uuid.UUID          `json:"sizeChartId"`
	HSNCode         string              `json:"hsnCode"`
	Status          string              `json:"status"`
	Attributes      map[string][]string `json:"attributes"`
	Care            *string             `json:"care" validate:"omitempty,max=1000"`
	SetContents     *string             `json:"setContents" validate:"omitempty,max=200"`
	CountryOfOrigin string              `json:"countryOfOrigin" validate:"max=60"`
	IsReturnable    *bool               `json:"isReturnable"`
	Variants        []VariantInput      `json:"variants"`
	Images          []ImageInput        `json:"images" validate:"dive"`
}

func (r *ProductRequest) Validate() error { return validation.Struct(r) }

// SaveProduct creates a product with its variants, or replaces the one named in the path. Variants
// left out are deactivated. Existing variants keep their stock: change stock with SetStock or the
// CSV import.
func (h *CatalogHandler) SaveProduct(c echo.Context, req *ProductRequest) (*model.AdminProduct, error) {
	p := &model.Product{Name: req.Name, Slug: req.Slug, Description: req.Description, CategoryID: req.CategoryID,
		SizeChartID: req.SizeChartID, HSNCode: req.HSNCode, Status: req.Status, Attributes: req.Attributes,
		Care: req.Care, SetContents: req.SetContents, CountryOfOrigin: req.CountryOfOrigin,
		IsReturnable: req.IsReturnable == nil || *req.IsReturnable}
	p.ID = req.ID
	vs := make([]model.Variant, len(req.Variants))
	for i, v := range req.Variants {
		vs[i] = model.Variant{SKU: v.SKU, Size: v.Size, Color: v.Color, MRPPaise: v.MRPPaise, PricePaise: v.PricePaise,
			Stock: v.Stock, WeightG: v.WeightG, IsActive: v.IsActive == nil || *v.IsActive}
	}
	imgs := make([]model.ProductImage, len(req.Images))
	for i, im := range req.Images {
		imgs[i] = model.ProductImage{URL: im.URL, Color: im.Color, Alt: im.Alt}
	}
	return h.catalog.SaveProduct(c.Request().Context(), p, vs, imgs)
}

type StockRequest struct {
	ID    uuid.UUID `param:"id" validate:"required"`
	Stock *int      `json:"stock" validate:"omitempty,min=0,max=100000"`
	Delta *int      `json:"delta" validate:"omitempty,min=-100000,max=100000"`
}

func (r *StockRequest) Validate() error {
	if (r.Stock == nil) == (r.Delta == nil) {
		return errs.BadRequest("STOCK_INPUT", "Send either stock (new count) or delta (change), not both")
	}
	return validation.Struct(r)
}

// SetStock sets a variant's stock (stock) or adjusts it (delta, such as -2 for damaged pieces).
func (h *CatalogHandler) SetStock(c echo.Context, req *StockRequest) (*model.Variant, error) {
	return h.catalog.SetStock(c.Request().Context(), req.ID, req.Stock, req.Delta)
}

type LowStockRequest struct {
	Threshold *int `query:"threshold" validate:"omitempty,min=0,max=1000"`
}

func (r *LowStockRequest) Validate() error { return validation.Struct(r) }

// LowStock lists active variants with stock at or below the threshold (default 5).
func (h *CatalogHandler) LowStock(c echo.Context, req *LowStockRequest) (*model.ListResponse[model.LowStockItem], error) {
	threshold := 5
	if req.Threshold != nil {
		threshold = *req.Threshold
	}
	return listOf(h.catalog.LowStock(c.Request().Context(), threshold))
}

type PresignRequest struct {
	ContentType string `json:"contentType" validate:"required,oneof=image/jpeg image/png image/webp"`
	Folder      string `json:"folder" validate:"required,oneof=products categories banners"`
}

func (r *PresignRequest) Validate() error { return validation.Struct(r) }

// PresignUpload returns a one-time form for uploading an image straight to storage (JPEG, PNG or
// WebP, up to 5 MB). Save the returned publicUrl on the product.
func (h *CatalogHandler) PresignUpload(c echo.Context, req *PresignRequest) (*storage.Upload, error) {
	return h.catalog.PresignImage(c.Request().Context(), req.Folder, req.ContentType)
}

// ImportProducts upserts products and variants by SKU from a CSV in the multipart field "file", one
// row per variant. Required columns: name, category (slug), hsn_code, sku, size, color, mrp, price
// (rupees), stock. The whole sheet is checked first and nothing is written if any row is wrong.
// Stock in the sheet replaces stock in the shop.
func (h *CatalogHandler) ImportProducts(c echo.Context) error {
	fh, err := c.FormFile("file")
	if err != nil {
		return errs.BadRequest("CSV_MISSING", "Upload a CSV in the 'file' field")
	}
	f, err := fh.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	res, err := h.catalog.ImportProducts(c.Request().Context(), f)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, res)
}
