package router

import (
	"net/http"

	"reet/backend/internal/handler"
)

const htmlType = "text/html; charset=utf-8"

func registerOrderRoutes(r *Routes) {
	h, mw := r.H.Orders, r.MW
	auth := mw.Auth.RequireAuth

	r.API.POST("/orders", handler.Handle(h.Handler, h.Place, http.StatusCreated, &handler.PlaceOrderRequest{}), auth)
	r.API.GET("/orders", handler.Handle(h.Handler, h.List, http.StatusOK, &handler.PageRequest{}), auth)
	r.API.GET("/orders/:id", handler.Handle(h.Handler, h.Get, http.StatusOK, &handler.IDRequest{}), auth)
	r.API.POST("/orders/:id/cancel", handler.Handle(h.Handler, h.Cancel, http.StatusOK, &handler.CancelOrderRequest{}), auth)
	r.API.GET("/orders/:id/invoice", handler.HandleFile(h.Handler, h.Invoice, http.StatusOK, &handler.IDRequest{}, "", htmlType), auth)

	ops := mw.Auth.RequireRole(rolesOrders...)
	r.Admin.GET("/orders", handler.Handle(h.Handler, h.AdminList, http.StatusOK, &handler.AdminOrdersRequest{}), ops)
	r.Admin.POST("/orders", handler.Handle(h.Handler, h.PlaceManual, http.StatusCreated, &handler.ManualOrderRequest{}), ops)
	r.Admin.GET("/orders/cod-queue", handler.Handle(h.Handler, h.CODQueue, http.StatusOK, &handler.PageRequest{}), ops)
	r.Admin.GET("/orders/print", handler.HandleFile(h.Handler, h.Print, http.StatusOK, &handler.PrintOrdersRequest{}, "", htmlType), ops)
	r.Admin.GET("/orders/:id", handler.Handle(h.Handler, h.AdminGet, http.StatusOK, &handler.IDRequest{}), ops)
	r.Admin.POST("/orders/:id/transition", handler.Handle(h.Handler, h.Transition, http.StatusOK, &handler.TransitionRequest{}), ops)
	r.Admin.PATCH("/orders/:id/notes", handler.Handle(h.Handler, h.SetNotes, http.StatusOK, &handler.OrderNotesRequest{}), ops)
}
