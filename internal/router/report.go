package router

import (
	"net/http"

	"reet/backend/internal/handler"
)

const csvType = "text/csv; charset=utf-8"

func registerReportRoutes(r *Routes) {
	h, mw := r.H.Reports, r.MW
	a := r.Admin

	a.GET("/dashboard", handler.Handle(h.Handler, h.Dashboard, http.StatusOK, &handler.EmptyRequest{}))

	managers := mw.Auth.RequireRole(rolesManagers...)
	a.GET("/reports/sales", handler.Handle(h.Handler, h.SalesReport, http.StatusOK, &handler.DateRangeRequest{}), managers)
	a.GET("/reports/products", handler.Handle(h.Handler, h.ProductReport, http.StatusOK, &handler.DateRangeRequest{}), managers)
	a.GET("/reports/returns", handler.Handle(h.Handler, h.ReturnReport, http.StatusOK, &handler.DateRangeRequest{}), managers)
	a.GET("/reports/rto", handler.Handle(h.Handler, h.RTOReport, http.StatusOK, &handler.DateRangeRequest{}), managers)

	a.GET("/exports/sales-register", handler.HandleFile(h.Handler, h.SalesRegister, http.StatusOK, &handler.DateRangeRequest{}, "sales-register.csv", csvType), managers)
	a.GET("/exports/gstr1-b2cs", handler.HandleFile(h.Handler, h.B2CS, http.StatusOK, &handler.DateRangeRequest{}, "gstr1-b2cs.csv", csvType), managers)
	a.GET("/exports/hsn-summary", handler.HandleFile(h.Handler, h.HSNSummary, http.StatusOK, &handler.DateRangeRequest{}, "hsn-summary.csv", csvType), managers)
	a.GET("/exports/credit-notes", handler.HandleFile(h.Handler, h.CreditNoteRegister, http.StatusOK, &handler.DateRangeRequest{}, "credit-notes.csv", csvType), managers)

	a.GET("/audit-logs", handler.Handle(h.Handler, h.AuditLog, http.StatusOK, &handler.AuditLogRequest{}), mw.Auth.RequireRole(rolesSuper...))
}
