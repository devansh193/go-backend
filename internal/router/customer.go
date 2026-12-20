package router

import (
	"net/http"

	"reet/backend/internal/handler"
)

func registerCustomerRoutes(r *Routes) {
	h, mw := r.H.Reports, r.MW
	staff := mw.Auth.RequireRole(rolesCustomers...)

	r.Admin.GET("/customers", handler.Handle(h.Handler, h.Customers, http.StatusOK, &handler.CustomersRequest{}), staff)
	r.Admin.GET("/customers/:id", handler.Handle(h.Handler, h.Customer, http.StatusOK, &handler.IDRequest{}), staff)
	r.Admin.PATCH("/customers/:id", handler.Handle(h.Handler, h.UpdateCustomer, http.StatusOK, &handler.UpdateCustomerRequest{}), staff)
}
