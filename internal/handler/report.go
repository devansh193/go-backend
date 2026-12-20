package handler

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/middleware"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

type ReportHandler struct {
	Handler
	reports *service.ReportService
}

func NewReportHandler(s *server.Server, services *service.Services) *ReportHandler {
	return &ReportHandler{Handler: NewHandler(s), reports: services.Reports}
}

// Dashboard returns sales for today, the last 7 and 30 days (orders placed, by IST day, without
// cancelled orders or exchange replacements), a 30-day daily series, the work waiting in each
// queue, and the RTO rate of orders shipped in the last 30 days.
func (h *ReportHandler) Dashboard(c echo.Context, _ *EmptyRequest) (*model.Dashboard, error) {
	return h.reports.Dashboard(c.Request().Context(), time.Now())
}

type DateRangeRequest struct {
	From string `query:"from" validate:"omitempty,datetime=2006-01-02"` // IST date; default the 1st of this month
	To   string `query:"to" validate:"omitempty,datetime=2006-01-02"`   // IST date, inclusive; default today
}

func (r *DateRangeRequest) Validate() error { return validation.Struct(r) }

func (r *DateRangeRequest) dates() (service.DateRange, error) {
	return service.NewDateRange(r.From, r.To, time.Now())
}

// SalesReport returns orders, units, discounts, fees, GST and totals for each day of the range
// (at most a year), by the day orders were placed.
func (h *ReportHandler) SalesReport(c echo.Context, req *DateRangeRequest) (*model.SalesReport, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.Sales(c.Request().Context(), r)
}

// ProductReport returns the 200 best-selling products of the range by revenue, with units asked
// back in returns and current stock.
func (h *ReportHandler) ProductReport(c echo.Context, req *DateRangeRequest) (*model.ProductReport, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.Products(c.Request().Context(), r)
}

// ReturnReport returns return and exchange requests of the range by reason, the return rate and
// the refunds paid.
func (h *ReportHandler) ReturnReport(c echo.Context, req *DateRangeRequest) (*model.ReturnReport, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.Returns(c.Request().Context(), r)
}

// RTOReport returns how many orders shipped in the range came back undelivered, by courier and
// for the 50 worst pincodes. Orders still in transit are left out.
func (h *ReportHandler) RTOReport(c echo.Context, req *DateRangeRequest) (*model.RTOReport, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.RTO(c.Request().Context(), r)
}

// SalesRegister downloads every line of every GST invoice issued in the range as CSV (rupees),
// shipping and COD fees included. Invoices of orders cancelled after packing show status cancelled.
func (h *ReportHandler) SalesRegister(c echo.Context, req *DateRangeRequest) ([]byte, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.SalesRegister(c.Request().Context(), r)
}

// B2CS downloads GSTR-1 table 7 (B2C small) for the range as CSV in the GST offline tool's b2cs
// layout: taxable value by place of supply and rate, net of credit notes.
func (h *ReportHandler) B2CS(c echo.Context, req *DateRangeRequest) ([]byte, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.B2CS(c.Request().Context(), r)
}

// HSNSummary downloads GSTR-1 table 12 for the range as CSV in the offline tool's hsn layout,
// net of credit notes.
func (h *ReportHandler) HSNSummary(c echo.Context, req *DateRangeRequest) ([]byte, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.HSNSummary(c.Request().Context(), r)
}

// CreditNoteRegister downloads every line of every credit note issued in the range as CSV, with
// the invoice each one reduces.
func (h *ReportHandler) CreditNoteRegister(c echo.Context, req *DateRangeRequest) ([]byte, error) {
	r, err := req.dates()
	if err != nil {
		return nil, err
	}
	return h.reports.CreditNoteRegister(c.Request().Context(), r)
}

type AuditLogRequest struct {
	ActorID string `query:"actorId" validate:"omitempty,uuid"`
	Method  string `query:"method" validate:"omitempty,oneof=POST PUT PATCH DELETE"`
	Q       string `query:"q" validate:"max=100"` // part of the path, e.g. /orders/
	DateRangeRequest
	Page  int `query:"page" validate:"min=0,max=1000"`
	Limit int `query:"limit" validate:"min=0,max=200"`
}

func (r *AuditLogRequest) Validate() error { return validation.Struct(r) }

// AuditLog lists every change staff made through the admin API, newest first, with who made it
// and the request body. Without dates it covers everything.
func (h *ReportHandler) AuditLog(c echo.Context, req *AuditLogRequest) (*model.PaginatedResponse[model.AuditEntry], error) {
	f := repository.AuditFilter{Method: req.Method, Q: strings.TrimSpace(req.Q), Limit: req.Limit}
	if id, err := uuid.Parse(req.ActorID); err == nil {
		f.ActorID = &id
	}
	if req.From != "" || req.To != "" {
		r, err := req.dates()
		if err != nil {
			return nil, err
		}
		f.From, f.To = &r.From, &r.To
	}
	return h.reports.AuditLog(c.Request().Context(), f, req.Page)
}

// ---- customers ----

type CustomersRequest struct {
	Q       string `query:"q" validate:"max=100"` // phone digits, name or email
	Blocked *bool  `query:"blocked"`
	Sort    string `query:"sort" validate:"omitempty,oneof=recent spent orders rto"`
	Page    int    `query:"page" validate:"min=0,max=1000"`
	Limit   int    `query:"limit" validate:"min=0,max=200"`
}

func (r *CustomersRequest) Validate() error { return validation.Struct(r) }

// masked hides customers' phone numbers from order_ops, who see the phone on each order when
// they need to call.
func masked(c echo.Context) bool { return middleware.GetUserRole(c) == model.RoleOrderOps }

// Customers lists customers with their order count, delivered spend and RTO count, most recent
// buyers first. Phone numbers are masked for order_ops.
func (h *ReportHandler) Customers(c echo.Context, req *CustomersRequest) (*model.PaginatedResponse[model.CustomerRow], error) {
	f := repository.CustomerFilter{Blocked: req.Blocked, Sort: req.Sort, Limit: req.Limit}
	q := strings.TrimSpace(req.Q)
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, q)
	if digits != "" && strings.Trim(q, "+0123456789 -") == "" {
		f.Phone = digits
	} else {
		f.Text = q
	}
	page, err := h.reports.Customers(c.Request().Context(), f, req.Page)
	if err == nil && masked(c) {
		for i := range page.Data {
			page.Data[i].Phone = service.MaskPhone(page.Data[i].Phone)
		}
	}
	return page, err
}

// Customer returns one customer with addresses, their last 20 orders, returns, open complaints
// and staff notes.
func (h *ReportHandler) Customer(c echo.Context, req *IDRequest) (*model.CustomerDetail, error) {
	return h.maskDetail(c)(h.reports.Customer(c.Request().Context(), req.ID))
}

type UpdateCustomerRequest struct {
	ID         uuid.UUID `param:"id" validate:"required"`
	IsBlocked  *bool     `json:"isBlocked"`
	StaffNotes *string   `json:"staffNotes" validate:"omitempty,max=5000"` // "" clears them
}

func (r *UpdateCustomerRequest) Validate() error {
	if r.StaffNotes != nil {
		t := strings.TrimSpace(*r.StaffNotes)
		r.StaffNotes = &t
	}
	return validation.Struct(r)
}

// UpdateCustomer blocks or unblocks a customer and/or sets private staff notes. A blocked
// customer is signed out everywhere and can't log in or order.
func (h *ReportHandler) UpdateCustomer(c echo.Context, req *UpdateCustomerRequest) (*model.CustomerDetail, error) {
	return h.maskDetail(c)(h.reports.UpdateCustomer(c.Request().Context(), req.ID, req.IsBlocked, req.StaffNotes))
}

func (h *ReportHandler) maskDetail(c echo.Context) func(*model.CustomerDetail, error) (*model.CustomerDetail, error) {
	return func(d *model.CustomerDetail, err error) (*model.CustomerDetail, error) {
		if err == nil && masked(c) {
			d.Phone = service.MaskPhone(d.Phone)
			for i := range d.Addresses {
				d.Addresses[i].Phone = service.MaskPhone(d.Addresses[i].Phone)
			}
		}
		return d, err
	}
}
