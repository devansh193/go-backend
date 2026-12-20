package router

import (
	"net/http"

	echoMiddleware "github.com/labstack/echo/v4/middleware"

	"reet/backend/internal/handler"
)

func registerCatalogRoutes(r *Routes) {
	h, mw := r.H.Catalog, r.MW

	r.API.GET("/categories", handler.Handle(h.Handler, h.CategoryTree, http.StatusOK, &handler.EmptyRequest{}))
	r.API.GET("/products", handler.Handle(h.Handler, h.ListProducts, http.StatusOK, &handler.ListProductsRequest{}))
	r.API.GET("/products/facets", handler.Handle(h.Handler, h.Facets, http.StatusOK, &handler.ListProductsRequest{}))
	r.API.GET("/products/:slug", handler.Handle(h.Handler, h.ProductPage, http.StatusOK, &handler.SlugRequest{}))
	r.API.GET("/search/suggest", handler.Handle(h.Handler, h.Suggest, http.StatusOK, &handler.SuggestRequest{}))

	catalog := mw.Auth.RequireRole(rolesCatalog...)
	a := r.Admin
	a.GET("/categories", handler.Handle(h.Handler, h.AdminCategories, http.StatusOK, &handler.EmptyRequest{}), catalog)
	a.POST("/categories", handler.Handle(h.Handler, h.SaveCategory, http.StatusCreated, &handler.CategoryRequest{}), catalog)
	a.PUT("/categories/:id", handler.Handle(h.Handler, h.SaveCategory, http.StatusOK, &handler.CategoryRequest{}), catalog)
	a.DELETE("/categories/:id", handler.HandleNoContent(h.Handler, h.DeleteCategory, http.StatusNoContent, &handler.IDRequest{}), catalog)

	a.GET("/size-charts", handler.Handle(h.Handler, h.ListSizeCharts, http.StatusOK, &handler.EmptyRequest{}), catalog)
	a.POST("/size-charts", handler.Handle(h.Handler, h.SaveSizeChart, http.StatusCreated, &handler.SizeChartRequest{}), catalog)
	a.PUT("/size-charts/:id", handler.Handle(h.Handler, h.SaveSizeChart, http.StatusOK, &handler.SizeChartRequest{}), catalog)
	a.DELETE("/size-charts/:id", handler.HandleNoContent(h.Handler, h.DeleteSizeChart, http.StatusNoContent, &handler.IDRequest{}), catalog)

	a.GET("/products", handler.Handle(h.Handler, h.AdminListProducts, http.StatusOK, &handler.AdminListProductsRequest{}), catalog)
	a.POST("/products", handler.Handle(h.Handler, h.SaveProduct, http.StatusCreated, &handler.ProductRequest{}), catalog)
	a.GET("/products/:id", handler.Handle(h.Handler, h.AdminGetProduct, http.StatusOK, &handler.IDRequest{}), catalog)
	a.PUT("/products/:id", handler.Handle(h.Handler, h.SaveProduct, http.StatusOK, &handler.ProductRequest{}), catalog)
	a.POST("/products/import", h.ImportProducts, catalog, echoMiddleware.BodyLimit("5M"))

	a.PATCH("/variants/:id/stock", handler.Handle(h.Handler, h.SetStock, http.StatusOK, &handler.StockRequest{}), catalog)
	a.GET("/inventory/low-stock", handler.Handle(h.Handler, h.LowStock, http.StatusOK, &handler.LowStockRequest{}), catalog)
	a.POST("/uploads/presign", handler.Handle(h.Handler, h.PresignUpload, http.StatusOK, &handler.PresignRequest{}), catalog)
}
