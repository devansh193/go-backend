package router

import (
	"net/http"

	"reet/backend/internal/handler"
)

func registerContentRoutes(r *Routes) {
	h, mw := r.H.Content, r.MW

	r.API.GET("/home", handler.Handle(h.Handler, h.Home, http.StatusOK, &handler.EmptyRequest{}))
	r.API.GET("/pages/:slug", handler.Handle(h.Handler, h.Page, http.StatusOK, &handler.SlugRequest{}))
	r.API.GET("/collections/:slug", handler.Handle(h.Handler, h.Collection, http.StatusOK, &handler.SlugRequest{}))

	cms := mw.Auth.RequireRole(rolesCatalog...)
	a := r.Admin
	a.GET("/pages", handler.Handle(h.Handler, h.ListPages, http.StatusOK, &handler.EmptyRequest{}), cms)
	a.POST("/pages", handler.Handle(h.Handler, h.SavePage, http.StatusCreated, &handler.SavePageRequest{}), cms)
	a.PUT("/pages/:id", handler.Handle(h.Handler, h.SavePage, http.StatusOK, &handler.SavePageRequest{}), cms)
	a.DELETE("/pages/:id", handler.HandleNoContent(h.Handler, h.DeletePage, http.StatusNoContent, &handler.IDRequest{}), cms)

	a.GET("/banners", handler.Handle(h.Handler, h.ListBanners, http.StatusOK, &handler.EmptyRequest{}), cms)
	a.POST("/banners", handler.Handle(h.Handler, h.SaveBanner, http.StatusCreated, &handler.BannerRequest{}), cms)
	a.PUT("/banners/:id", handler.Handle(h.Handler, h.SaveBanner, http.StatusOK, &handler.BannerRequest{}), cms)
	a.DELETE("/banners/:id", handler.HandleNoContent(h.Handler, h.DeleteBanner, http.StatusNoContent, &handler.IDRequest{}), cms)

	a.GET("/collections", handler.Handle(h.Handler, h.ListCollections, http.StatusOK, &handler.EmptyRequest{}), cms)
	a.POST("/collections", handler.Handle(h.Handler, h.SaveCollection, http.StatusCreated, &handler.CollectionRequest{}), cms)
	a.GET("/collections/:id", handler.Handle(h.Handler, h.GetCollection, http.StatusOK, &handler.IDRequest{}), cms)
	a.PUT("/collections/:id", handler.Handle(h.Handler, h.SaveCollection, http.StatusOK, &handler.CollectionRequest{}), cms)
	a.DELETE("/collections/:id", handler.HandleNoContent(h.Handler, h.DeleteCollection, http.StatusNoContent, &handler.IDRequest{}), cms)
}
