package handler

import (
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/errs"
	"reet/backend/internal/middleware"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

type OrderHandler struct {
	Handler
	orders *service.OrderService
}

func NewOrderHandler(s *server.Server, services *service.Services) *OrderHandler {
	return &OrderHandler{Handler: NewHandler(s), orders: services.Orders}
}

// ---- customer ----

type PlaceOrderRequest struct {
	AddressID          uuid.UUID `json:"addressId" validate:"required"`
	CouponCode         string    `json:"couponCode" validate:"max=20"`
	IdempotencyKey     string    `json:"-" header:"Idempotency-Key" validate:"required,min=8,max=64"` // new key per checkout attempt
	ExpectedTotalPaise *int64    `json:"expectedTotalPaise" validate:"omitempty,min=0"`
}

func (r *PlaceOrderRequest) Validate() error { return validation.Struct(r) }

// Place turns the saved bag into a cash-on-delivery order in one transaction. Send a new
// Idempotency-Key header per checkout attempt: a retry with the same key returns the same order. Fails with
// 409 PRICE_CHANGED when expectedTotalPaise no longer matches, OUT_OF_STOCK when a line sold out,
// and CHECKOUT_BLOCKED when the quote has problems.
func (h *OrderHandler) Place(c echo.Context, req *PlaceOrderRequest) (*model.OrderDetail, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.orders.Place(c.Request().Context(), service.PlaceOrderInput{UserID: uid, AddressID: req.AddressID,
		CouponCode: req.CouponCode, IdempotencyKey: req.IdempotencyKey, ExpectedTotalPaise: req.ExpectedTotalPaise})
}

// List lists the customer's orders, newest first.
func (h *OrderHandler) List(c echo.Context, req *PageRequest) (*model.PaginatedResponse[model.OrderSummary], error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.orders.List(c.Request().Context(), uid, req.Page, req.Limit)
}

// Get returns one of the customer's orders with its items, timeline and invoice.
func (h *OrderHandler) Get(c echo.Context, req *IDRequest) (*model.OrderDetail, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.orders.Get(c.Request().Context(), uid, req.ID)
}

type CancelOrderRequest struct {
	ID     uuid.UUID `param:"id" validate:"required"`
	Reason *string   `json:"reason" validate:"omitempty,max=300"`
}

func (r *CancelOrderRequest) Validate() error { return validation.Struct(r) }

// Cancel cancels the customer's order while it is placed or confirmed. Stock goes back and the
// coupon use is freed.
func (h *OrderHandler) Cancel(c echo.Context, req *CancelOrderRequest) (*model.OrderDetail, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.orders.Transition(c.Request().Context(), service.TransitionInput{OrderID: req.ID, To: model.OrderCancelled,
		CancelReason: req.Reason, Actor: &uid, Customer: true})
}

// Invoice renders the GST invoice as printable HTML. It is available once the order is packed.
func (h *OrderHandler) Invoice(c echo.Context, req *IDRequest) ([]byte, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.orders.InvoiceHTML(c.Request().Context(), uid, req.ID)
}

// ---- admin ----

type AdminOrdersRequest struct {
	Status  string `query:"status" validate:"omitempty,oneof=placed confirmed packed shipped out_for_delivery delivered cancelled rto rto_received"`
	Q       string `query:"q" validate:"max=100"`
	From    string `query:"from" validate:"omitempty,datetime=2006-01-02"`
	To      string `query:"to" validate:"omitempty,datetime=2006-01-02"`
	Pincode string `query:"pincode" validate:"omitempty,pincode"`
	Courier string `query:"courier" validate:"max=50"`
	Source  string `query:"source" validate:"omitempty,oneof=web phone whatsapp"`
	Flagged bool   `query:"flagged"`
	Page    int    `query:"page" validate:"min=0,max=1000"`
	Limit   int    `query:"limit" validate:"min=0,max=200"`
}

func (r *AdminOrdersRequest) Validate() error { return validation.Struct(r) }

// AdminList lists orders with filters. flagged=true shows orders from customers with
// returned-to-origin orders.
func (h *OrderHandler) AdminList(c echo.Context, req *AdminOrdersRequest) (*model.PaginatedResponse[model.AdminOrderRow], error) {
	return h.orders.AdminList(c.Request().Context(), repository.AdminOrderFilter{Status: req.Status, Q: req.Q,
		From: req.From, To: req.To, Pincode: req.Pincode, Courier: req.Courier, Source: req.Source, Flagged: req.Flagged},
		req.Page, req.Limit)
}

// CODQueue lists placed orders waiting for a confirmation call, oldest first.
func (h *OrderHandler) CODQueue(c echo.Context, req *PageRequest) (*model.PaginatedResponse[model.AdminOrderRow], error) {
	return h.orders.AdminList(c.Request().Context(), repository.AdminOrderFilter{Status: model.OrderPlaced, Oldest: true},
		req.Page, req.Limit)
}

// AdminGet returns any order with its items, timeline, invoice, staff notes and customer.
func (h *OrderHandler) AdminGet(c echo.Context, req *IDRequest) (*model.OrderDetail, error) {
	return h.orders.AdminGet(c.Request().Context(), req.ID)
}

type TransitionRequest struct {
	ID           uuid.UUID `param:"id" validate:"required"`
	To           string    `json:"to" validate:"required,oneof=confirmed packed shipped out_for_delivery delivered cancelled rto rto_received"`
	Note         *string   `json:"note" validate:"omitempty,max=500"`
	CourierName  *string   `json:"courierName" validate:"omitempty,max=50"`
	AWB          *string   `json:"awb" validate:"omitempty,max=40"`
	TrackingURL  *string   `json:"trackingUrl" validate:"omitempty,url,startswith=https://,max=500"`
	CancelReason *string   `json:"cancelReason" validate:"omitempty,max=300"`
}

func (r *TransitionRequest) Validate() error { return validation.Struct(r) }

// Transition moves an order to its next status: placed → confirmed → packed → shipped →
// out_for_delivery → delivered. Orders can be cancelled up to packed (staff must give
// cancelReason), and shipped orders can go rto → rto_received. shipped needs courierName and awb.
// packed issues the invoice number.
func (h *OrderHandler) Transition(c echo.Context, req *TransitionRequest) (*model.OrderDetail, error) {
	actor, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.orders.Transition(c.Request().Context(), service.TransitionInput{OrderID: req.ID, To: req.To,
		Note: req.Note, CourierName: req.CourierName, AWB: req.AWB, TrackingURL: req.TrackingURL,
		CancelReason: req.CancelReason, Actor: &actor})
}

type OrderNotesRequest struct {
	ID    uuid.UUID `param:"id" validate:"required"`
	Notes *string   `json:"notes" validate:"omitempty,max=2000"`
}

func (r *OrderNotesRequest) Validate() error { return validation.Struct(r) }

// SetNotes saves staff notes on an order. Customers never see them.
func (h *OrderHandler) SetNotes(c echo.Context, req *OrderNotesRequest) (*model.OrderDetail, error) {
	return h.orders.SetNotes(c.Request().Context(), req.ID, req.Notes)
}

type PrintOrdersRequest struct {
	IDs string `query:"ids" validate:"required,max=4000"` // comma-separated order ids
}

func (r *PrintOrdersRequest) Validate() error { return validation.Struct(r) }

// Print renders invoices and packing slips for several orders as one printable HTML page.
func (h *OrderHandler) Print(c echo.Context, req *PrintOrdersRequest) ([]byte, error) {
	parts := strings.Split(req.IDs, ",")
	if len(parts) > 100 {
		return nil, errs.BadRequest("TOO_MANY", "Print up to 100 orders at a time")
	}
	ids := make([]uuid.UUID, 0, len(parts))
	for _, p := range parts {
		id, err := uuid.Parse(strings.TrimSpace(p))
		if err != nil {
			return nil, errs.BadRequest("INVALID_ID", "Invalid order id: "+p)
		}
		ids = append(ids, id)
	}
	return h.orders.PrintHTML(c.Request().Context(), ids)
}

type ManualOrderRequest struct {
	Phone          string          `json:"phone" validate:"required,in_phone"` // customer's account phone
	Name           string          `json:"name" validate:"required,min=2,max=100"`
	Address        AddressRequest  `json:"address" validate:"required"`
	Items          []CartItemInput `json:"items" validate:"required,min=1,max=50,dive"`
	CouponCode     string          `json:"couponCode" validate:"max=20"`
	Source         string          `json:"source" validate:"required,oneof=phone whatsapp"`
	IdempotencyKey string          `json:"-" header:"Idempotency-Key" validate:"required,min=8,max=64"` // new key per order
}

func (r *ManualOrderRequest) Validate() error {
	r.Phone = validation.NormalizePhone(r.Phone)
	r.Name = strings.TrimSpace(r.Name)
	r.Address.Phone = validation.NormalizePhone(r.Address.Phone)
	r.Address.Name = strings.TrimSpace(r.Address.Name)
	r.Address.Line1 = strings.TrimSpace(r.Address.Line1)
	return validation.Struct(r)
}

// PlaceManual books a phone or WhatsApp order for a customer, found or created by phone number. A
// saved address with the same pincode and first line is reused. Send a new Idempotency-Key header
// per order: a retry with the same key returns the same order.
func (h *OrderHandler) PlaceManual(c echo.Context, req *ManualOrderRequest) (*model.OrderDetail, error) {
	staff, err := uuid.Parse(middleware.GetUserID(c))
	if err != nil {
		return nil, errs.NewUnauthorizedError("Unauthorized", false)
	}
	a := req.Address
	return h.orders.PlaceManual(c.Request().Context(), staff, service.ManualOrderInput{
		Phone: req.Phone, Name: req.Name, CouponCode: req.CouponCode, Source: req.Source, IdempotencyKey: req.IdempotencyKey,
		Items: cartItems(req.Items),
		Address: model.Address{Name: a.Name, Phone: a.Phone, Line1: a.Line1, Line2: a.Line2, Landmark: a.Landmark,
			Pincode: a.Pincode, City: a.City, Type: a.Type},
	})
}
