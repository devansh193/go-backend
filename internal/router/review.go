package router

import (
	"net/http"

	"reet/backend/internal/handler"
)

func registerReviewRoutes(r *Routes) {
	h, mw := r.H.Reviews, r.MW
	auth := mw.Auth.RequireAuth

	r.API.GET("/products/:slug/reviews", handler.Handle(h.Handler, h.List, http.StatusOK, &handler.ListReviewsRequest{}))
	r.API.POST("/products/:slug/reviews", handler.Handle(h.Handler, h.Create, http.StatusCreated, &handler.CreateReviewRequest{}), auth)
	r.API.POST("/variants/:id/notify-me", handler.HandleNoContent(h.Handler, h.NotifyMe, http.StatusNoContent, &handler.IDRequest{}), auth)

	catalog := mw.Auth.RequireRole(rolesCatalog...)
	r.Admin.GET("/reviews", handler.Handle(h.Handler, h.AdminList, http.StatusOK, &handler.AdminReviewsRequest{}), catalog)
	r.Admin.PATCH("/reviews/:id", handler.Handle(h.Handler, h.Moderate, http.StatusOK, &handler.ModerateReviewRequest{}), catalog)
}
