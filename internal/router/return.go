package router

import (
	"net/http"
	"time"

	"reet/backend/internal/handler"
)

func registerReturnRoutes(r *Routes) {
	h, mw := r.H.Returns, r.MW
	auth := mw.Auth.RequireAuth

	r.API.POST("/orders/:id/returns", handler.Handle(h.Handler, h.Create, http.StatusCreated, &handler.CreateReturnRequest{}), auth)
	r.API.GET("/returns", handler.Handle(h.Handler, h.List, http.StatusOK, &handler.PageRequest{}), auth)
	r.API.GET("/returns/:id", handler.Handle(h.Handler, h.Get, http.StatusOK, &handler.IDRequest{}), auth)
	r.API.GET("/returns/:id/credit-note", handler.HandleFile(h.Handler, h.CreditNote, http.StatusOK, &handler.IDRequest{}, "", htmlType), auth)
	r.API.POST("/uploads/presign", handler.Handle(h.Handler, h.PresignPhoto, http.StatusOK, &handler.PhotoPresignRequest{}), auth,
		mw.RateLimit.PerIP("photo_presign", 60, time.Hour))

	ops := mw.Auth.RequireRole(rolesOrders...)
	r.Admin.GET("/returns", handler.Handle(h.Handler, h.AdminList, http.StatusOK, &handler.AdminReturnsRequest{}), ops)
	r.Admin.GET("/returns/:id", handler.Handle(h.Handler, h.AdminGet, http.StatusOK, &handler.IDRequest{}), ops)
	r.Admin.POST("/returns/:id/transition", handler.Handle(h.Handler, h.Transition, http.StatusOK, &handler.ReturnTransitionRequest{}), ops)
	r.Admin.POST("/returns/:id/refund", handler.Handle(h.Handler, h.Refund, http.StatusOK, &handler.RefundRequest{}), ops)
	r.Admin.GET("/returns/:id/credit-note", handler.HandleFile(h.Handler, h.AdminCreditNote, http.StatusOK, &handler.IDRequest{}, "", htmlType), ops)
}
