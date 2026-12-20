package model

import (
	"time"

	"github.com/google/uuid"
)

const (
	ProductDraft    = "draft"
	ProductActive   = "active"
	ProductArchived = "archived"
)

type Category struct {
	Base
	ParentID    *uuid.UUID  `json:"parentId" db:"parent_id"`
	Name        string      `json:"name" db:"name"`
	Slug        string      `json:"slug" db:"slug"`
	Description *string     `json:"description" db:"description"`
	ImageURL    *string     `json:"imageUrl" db:"image_url"`
	Position    int         `json:"position" db:"position"`
	IsActive    bool        `json:"isActive" db:"is_active"`
	Children    []*Category `json:"children,omitempty" db:"-"`
}

// SizeChartTable is what the product page renders: a header row and one row per size.
type SizeChartTable struct {
	Columns []string   `json:"columns" validate:"min=2,max=12,dive,min=1,max=30"`
	Rows    [][]string `json:"rows" validate:"min=1,max=20,dive,dive,max=30"`
}

type SizeChart struct {
	Base
	Name  string         `json:"name" db:"name"`
	Chart SizeChartTable `json:"chart" db:"chart"`
}

type Product struct {
	Base
	Name            string              `json:"name" db:"name"`
	Slug            string              `json:"slug" db:"slug"`
	Description     string              `json:"description" db:"description"`
	CategoryID      uuid.UUID           `json:"categoryId" db:"category_id"`
	SizeChartID     *uuid.UUID          `json:"sizeChartId" db:"size_chart_id"`
	HSNCode         string              `json:"hsnCode" db:"hsn_code"`
	Status          string              `json:"status" db:"status"`
	Attributes      map[string][]string `json:"attributes" db:"attributes"`
	Care            *string             `json:"care" db:"care"`
	SetContents     *string             `json:"setContents" db:"set_contents"`
	CountryOfOrigin string              `json:"countryOfOrigin" db:"country_of_origin"`
	IsReturnable    bool                `json:"isReturnable" db:"is_returnable"`
	RatingAvg       float64             `json:"ratingAvg" db:"rating_avg"`
	RatingCount     int                 `json:"ratingCount" db:"rating_count"`
	SoldCount       int                 `json:"soldCount" db:"sold_count"`
}

type Variant struct {
	Base
	ProductID  uuid.UUID `json:"productId" db:"product_id"`
	SKU        string    `json:"sku" db:"sku"`
	Size       string    `json:"size" db:"size"`
	Color      string    `json:"color" db:"color"`
	MRPPaise   int64     `json:"mrpPaise" db:"mrp_paise"`
	PricePaise int64     `json:"pricePaise" db:"price_paise"`
	Stock      int       `json:"stock" db:"stock"`
	WeightG    int       `json:"weightG" db:"weight_g"`
	IsActive   bool      `json:"isActive" db:"is_active"`
	Position   int       `json:"position" db:"position"`
}

type ProductImage struct {
	ID        uuid.UUID `json:"id" db:"id"`
	ProductID uuid.UUID `json:"-" db:"product_id"`
	URL       string    `json:"url" db:"url"`
	Color     *string   `json:"color" db:"color"`
	Alt       *string   `json:"alt" db:"alt"`
	Position  int       `json:"position" db:"position"`
}

// AdminProduct is the full product as staff edit it: every variant (with stock) and image.
type AdminProduct struct {
	Product
	Variants []Variant      `json:"variants"`
	Images   []ProductImage `json:"images"`
}

// ProductCard is one tile on a listing page. Price and MRP belong to the cheapest variant
// that matched the filters.
type ProductCard struct {
	ID          uuid.UUID `json:"id" db:"id"`
	Name        string    `json:"name" db:"name"`
	Slug        string    `json:"slug" db:"slug"`
	ImageURL    *string   `json:"imageUrl" db:"image_url"`
	PricePaise  int64     `json:"pricePaise" db:"price_paise"`
	MRPPaise    int64     `json:"mrpPaise" db:"mrp_paise"`
	DiscountPct int       `json:"discountPct" db:"-"`
	Colors      []string  `json:"colors" db:"colors"`
	InStock     bool      `json:"inStock" db:"in_stock"`
	RatingAvg   float64   `json:"ratingAvg" db:"rating_avg"`
	RatingCount int       `json:"ratingCount" db:"rating_count"`
	Total       int       `json:"-" db:"total"`
}

// StoreVariant is a variant as shoppers see it: no exact stock, just availability.
type StoreVariant struct {
	ID          uuid.UUID `json:"id"`
	SKU         string    `json:"sku"`
	Size        string    `json:"size"`
	Color       string    `json:"color"`
	MRPPaise    int64     `json:"mrpPaise"`
	PricePaise  int64     `json:"pricePaise"`
	DiscountPct int       `json:"discountPct"`
	InStock     bool      `json:"inStock"`
	OnlyLeft    *int      `json:"onlyLeft,omitempty"` // set when 1-5 units remain
}

type Breadcrumb struct {
	Name string `json:"name" db:"name"`
	Slug string `json:"slug" db:"slug"`
}

// ProductPage is the storefront product detail page.
type ProductPage struct {
	ID              uuid.UUID           `json:"id"`
	Name            string              `json:"name"`
	Slug            string              `json:"slug"`
	Description     string              `json:"description"`
	Attributes      map[string][]string `json:"attributes"`
	Care            *string             `json:"care"`
	SetContents     *string             `json:"setContents"`
	CountryOfOrigin string              `json:"countryOfOrigin"`
	IsReturnable    bool                `json:"isReturnable"`
	RatingAvg       float64             `json:"ratingAvg"`
	RatingCount     int                 `json:"ratingCount"`
	Breadcrumbs     []Breadcrumb        `json:"breadcrumbs"`
	Variants        []StoreVariant      `json:"variants"`
	Images          []ProductImage      `json:"images"`
	SizeChart       *SizeChartTable     `json:"sizeChart"`
	Legal           LegalInfo           `json:"legal"`
}

type FacetValue struct {
	Value string `json:"value" db:"value"`
	Count int    `json:"count" db:"count"`
}

type Facets struct {
	Sizes         []FacetValue            `json:"sizes"`
	Colors        []FacetValue            `json:"colors"`
	Attributes    map[string][]FacetValue `json:"attributes"`
	MinPricePaise int64                   `json:"minPricePaise"`
	MaxPricePaise int64                   `json:"maxPricePaise"`
}

type Suggestion struct {
	Type string `json:"type" db:"type"` // product or category
	Name string `json:"name" db:"name"`
	Slug string `json:"slug" db:"slug"`
}

type LowStockItem struct {
	VariantID   uuid.UUID `json:"variantId" db:"variant_id"`
	ProductID   uuid.UUID `json:"productId" db:"product_id"`
	ProductName string    `json:"productName" db:"product_name"`
	SKU         string    `json:"sku" db:"sku"`
	Size        string    `json:"size" db:"size"`
	Color       string    `json:"color" db:"color"`
	Stock       int       `json:"stock" db:"stock"`
	UpdatedAt   time.Time `json:"updatedAt" db:"updated_at"`
}

// AdminProductRow is one line in the admin product list.
type AdminProductRow struct {
	ID            uuid.UUID `json:"id" db:"id"`
	Name          string    `json:"name" db:"name"`
	Slug          string    `json:"slug" db:"slug"`
	Status        string    `json:"status" db:"status"`
	CategoryName  string    `json:"categoryName" db:"category_name"`
	VariantCount  int       `json:"variantCount" db:"variant_count"`
	TotalStock    int       `json:"totalStock" db:"total_stock"`
	MinPricePaise *int64    `json:"minPricePaise" db:"min_price_paise"`
	ImageURL      *string   `json:"imageUrl" db:"image_url"`
	UpdatedAt     time.Time `json:"updatedAt" db:"updated_at"`
	Total         int       `json:"-" db:"total"`
}

// DiscountPct is the whole-number percentage off MRP, rounded half up.
func DiscountPct(mrp, price int64) int {
	if mrp <= 0 || price >= mrp {
		return 0
	}
	return int((200*(mrp-price) + mrp) / (2 * mrp))
}
