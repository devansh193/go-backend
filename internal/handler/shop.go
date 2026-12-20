package handler

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/model"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

type ShopHandler struct {
	Handler
	shop     *service.ShopService
	coupons  *service.CouponService
	settings *service.SettingsService
}

func NewShopHandler(s *server.Server, services *service.Services) *ShopHandler {
	return &ShopHandler{Handler: NewHandler(s), shop: services.Shop, coupons: services.Coupons, settings: services.Settings}
}

// ---- cart ----

type CartItemInput struct {
	VariantID uuid.UUID `json:"variantId" validate:"required"`
	Qty       int       `json:"qty" validate:"min=0,max=10"`
}

type UpdateCartRequest struct {
	Items []CartItemInput `json:"items" validate:"required,min=1,max=50,dive"`
	Merge bool            `json:"merge"` // guest bag after login: keep the larger quantity
}

func (r *UpdateCartRequest) Validate() error { return validation.Struct(r) }

type PreviewCartRequest struct {
	Items []CartItemInput `json:"items" validate:"max=50,dive"`
}

func (r *PreviewCartRequest) Validate() error { return validation.Struct(r) }

func cartItems(in []CartItemInput) []service.CartItem {
	out := make([]service.CartItem, len(in))
	for i, it := range in {
		out[i] = service.CartItem{VariantID: it.VariantID, Qty: it.Qty}
	}
	return out
}

// Cart returns the saved bag, priced without an address or coupon.
func (h *ShopHandler) Cart(c echo.Context, _ *EmptyRequest) (*service.Quote, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.shop.Cart(c.Request().Context(), uid)
}

// PreviewCart prices a guest's bag, kept on the device, without logging in. Unknown variants are
// dropped.
func (h *ShopHandler) PreviewCart(c echo.Context, req *PreviewCartRequest) (*service.Quote, error) {
	return h.shop.Preview(c.Request().Context(), cartItems(req.Items))
}

// UpdateCart sets quantities in the saved bag (qty 0 removes a line). Send merge: true for the
// guest bag after login: existing lines keep the larger quantity.
func (h *ShopHandler) UpdateCart(c echo.Context, req *UpdateCartRequest) (*service.Quote, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.shop.UpdateCart(c.Request().Context(), uid, cartItems(req.Items), req.Merge)
}

type VariantParamRequest struct {
	VariantID uuid.UUID `param:"variantId" validate:"required"`
}

func (r *VariantParamRequest) Validate() error { return validation.Struct(r) }

// RemoveFromCart removes one variant from the saved bag.
func (h *ShopHandler) RemoveFromCart(c echo.Context, req *VariantParamRequest) (*service.Quote, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.shop.UpdateCart(c.Request().Context(), uid, []service.CartItem{{VariantID: req.VariantID}}, false)
}

// ---- checkout ----

type QuoteRequest struct {
	AddressID  uuid.UUID `json:"addressId" validate:"required"`
	CouponCode string    `json:"couponCode" validate:"max=20"`
}

func (r *QuoteRequest) Validate() error { return validation.Struct(r) }

// Quote prices the saved bag for delivery to one of the user's addresses, with an optional coupon:
// GST, shipping and COD fees, and whether delivery and COD are available. Pass totalPaise to Place
// as expectedTotalPaise.
func (h *ShopHandler) Quote(c echo.Context, req *QuoteRequest) (*service.Quote, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.shop.Quote(c.Request().Context(), uid, req.AddressID, req.CouponCode)
}

// AvailableCoupons lists live coupons that are marked to be shown to shoppers.
func (h *ShopHandler) AvailableCoupons(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.PublicCoupon], error) {
	return listOf(h.shop.AvailableCoupons(c.Request().Context()))
}

// StoreInfo returns the public store details: legal name, GSTIN, address, customer care and
// grievance officer.
func (h *ShopHandler) StoreInfo(c echo.Context, _ *EmptyRequest) (*model.StoreInfo, error) {
	return h.settings.StoreInfo(c.Request().Context())
}

// ---- wishlist ----

type PageRequest struct {
	Page  int `query:"page" validate:"min=0,max=1000"`
	Limit int `query:"limit" validate:"min=0,max=60"`
}

func (r *PageRequest) Validate() error { return validation.Struct(r) }

// Wishlist lists the user's wishlisted products.
func (h *ShopHandler) Wishlist(c echo.Context, req *PageRequest) (*model.PaginatedResponse[model.ProductCard], error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.shop.Wishlist(c.Request().Context(), uid, req.Page, req.Limit)
}

type WishlistRequest struct {
	ProductID uuid.UUID `json:"productId" param:"productId" validate:"required"`
}

func (r *WishlistRequest) Validate() error { return validation.Struct(r) }

// AddToWishlist adds a product to the wishlist.
func (h *ShopHandler) AddToWishlist(c echo.Context, req *WishlistRequest) error {
	uid, err := currentUserID(c)
	if err != nil {
		return err
	}
	return h.shop.AddToWishlist(c.Request().Context(), uid, req.ProductID)
}

// RemoveFromWishlist removes a product from the wishlist.
func (h *ShopHandler) RemoveFromWishlist(c echo.Context, req *WishlistRequest) error {
	uid, err := currentUserID(c)
	if err != nil {
		return err
	}
	return h.shop.RemoveFromWishlist(c.Request().Context(), uid, req.ProductID)
}

// ---- admin: coupons and settings ----

// ListCoupons lists every coupon.
func (h *ShopHandler) ListCoupons(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.Coupon], error) {
	return listOf(h.coupons.List(c.Request().Context()))
}

type CouponRequest struct {
	ID               uuid.UUID  `param:"id"`
	Code             string     `json:"code" validate:"required,alphanum,min=3,max=20"`
	Description      *string    `json:"description" validate:"omitempty,max=200"`
	Type             string     `json:"type" validate:"required,oneof=flat percent"`
	Value            int64      `json:"value" validate:"min=1"` // paise for flat, whole percent for percent
	MaxDiscountPaise *int64     `json:"maxDiscountPaise" validate:"omitempty,min=1"`
	MinCartPaise     int64      `json:"minCartPaise" validate:"min=0"`
	StartsAt         *time.Time `json:"startsAt"`
	EndsAt           *time.Time `json:"endsAt"`
	UsageLimit       *int       `json:"usageLimit" validate:"omitempty,min=0"`   // null or 0 = unlimited
	PerUserLimit     *int       `json:"perUserLimit" validate:"omitempty,min=0"` // null = 1, 0 = unlimited
	FirstOrderOnly   bool       `json:"firstOrderOnly"`
	CategoryID       *uuid.UUID `json:"categoryId"`
	IsListed         bool       `json:"isListed"`
	IsActive         *bool      `json:"isActive"`
}

func (r *CouponRequest) Validate() error {
	r.Code = strings.ToUpper(strings.TrimSpace(r.Code))
	return validation.Struct(r)
}

// SaveCoupon creates a coupon, or replaces the one named in the path. value is paise for flat
// coupons and a whole percent for percent coupons.
func (h *ShopHandler) SaveCoupon(c echo.Context, req *CouponRequest) (*model.Coupon, error) {
	cp := &model.Coupon{Code: req.Code, Description: req.Description, Type: req.Type, Value: req.Value,
		MaxDiscountPaise: req.MaxDiscountPaise, MinCartPaise: req.MinCartPaise, StartsAt: time.Now(), EndsAt: req.EndsAt,
		FirstOrderOnly: req.FirstOrderOnly, CategoryID: req.CategoryID, IsListed: req.IsListed,
		IsActive: req.IsActive == nil || *req.IsActive}
	cp.ID = req.ID
	if req.StartsAt != nil {
		cp.StartsAt = *req.StartsAt
	}
	if req.UsageLimit != nil && *req.UsageLimit > 0 {
		cp.UsageLimit = req.UsageLimit
	}
	one := 1
	switch {
	case req.PerUserLimit == nil:
		cp.PerUserLimit = &one
	case *req.PerUserLimit > 0:
		cp.PerUserLimit = req.PerUserLimit
	}
	return h.coupons.Save(c.Request().Context(), cp)
}

// GetSettings returns all store settings.
func (h *ShopHandler) GetSettings(c echo.Context, _ *EmptyRequest) (model.Settings, error) {
	return h.settings.Get(c.Request().Context())
}

type SettingsRequest struct {
	model.Settings
}

func (r *SettingsRequest) Validate() error { return validation.Struct(r) }

// SaveSettings saves the store settings. stateCode is required and the GSTIN must start with it;
// checkout stays blocked until it is set.
func (h *ShopHandler) SaveSettings(c echo.Context, req *SettingsRequest) (model.Settings, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return model.Settings{}, err
	}
	return h.settings.Save(c.Request().Context(), uid, req.Settings)
}
