package router

import (
	"net/http"

	"reet/backend/internal/handler"
)

func registerShopRoutes(r *Routes) {
	h, mw := r.H.Shop, r.MW
	auth := mw.Auth.RequireAuth

	r.API.GET("/store-info", handler.Handle(h.Handler, h.StoreInfo, http.StatusOK, &handler.EmptyRequest{}))
	r.API.GET("/coupons/available", handler.Handle(h.Handler, h.AvailableCoupons, http.StatusOK, &handler.EmptyRequest{}))
	r.API.POST("/cart/preview", handler.Handle(h.Handler, h.PreviewCart, http.StatusOK, &handler.PreviewCartRequest{}))

	r.API.GET("/cart", handler.Handle(h.Handler, h.Cart, http.StatusOK, &handler.EmptyRequest{}), auth)
	r.API.PATCH("/cart/items", handler.Handle(h.Handler, h.UpdateCart, http.StatusOK, &handler.UpdateCartRequest{}), auth)
	r.API.DELETE("/cart/items/:variantId", handler.Handle(h.Handler, h.RemoveFromCart, http.StatusOK, &handler.VariantParamRequest{}), auth)
	r.API.POST("/checkout/quote", handler.Handle(h.Handler, h.Quote, http.StatusOK, &handler.QuoteRequest{}), auth)

	r.API.GET("/wishlist", handler.Handle(h.Handler, h.Wishlist, http.StatusOK, &handler.PageRequest{}), auth)
	r.API.POST("/wishlist", handler.HandleNoContent(h.Handler, h.AddToWishlist, http.StatusNoContent, &handler.WishlistRequest{}), auth)
	r.API.DELETE("/wishlist/:productId", handler.HandleNoContent(h.Handler, h.RemoveFromWishlist, http.StatusNoContent, &handler.WishlistRequest{}), auth)

	managers := mw.Auth.RequireRole(rolesManagers...)
	r.Admin.GET("/coupons", handler.Handle(h.Handler, h.ListCoupons, http.StatusOK, &handler.EmptyRequest{}), managers)
	r.Admin.POST("/coupons", handler.Handle(h.Handler, h.SaveCoupon, http.StatusCreated, &handler.CouponRequest{}), managers)
	r.Admin.PUT("/coupons/:id", handler.Handle(h.Handler, h.SaveCoupon, http.StatusOK, &handler.CouponRequest{}), managers)

	super := mw.Auth.RequireRole(rolesSuper...)
	r.Admin.GET("/settings", handler.Handle(h.Handler, h.GetSettings, http.StatusOK, &handler.EmptyRequest{}), super)
	r.Admin.PUT("/settings", handler.Handle(h.Handler, h.SaveSettings, http.StatusOK, &handler.SettingsRequest{}), super)
}
