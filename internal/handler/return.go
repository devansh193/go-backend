package handler

import (
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/lib/storage"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

type ReturnHandler struct {
	Handler
	returns *service.ReturnService
	catalog *service.CatalogService
}

func NewReturnHandler(s *server.Server, services *service.Services) *ReturnHandler {
	return &ReturnHandler{Handler: NewHandler(s), returns: services.Returns, catalog: services.Catalog}
}

// ---- customer ----

type ReturnItemRequest struct {
	OrderItemID       uuid.UUID  `json:"orderItemId" validate:"required"`
	Qty               int        `json:"qty" validate:"required,min=1,max=100"`
	ExchangeVariantID *uuid.UUID `json:"exchangeVariantId"` // exchanges: another size or colour of the same product
}

type CreateReturnRequest struct {
	ID          uuid.UUID           `param:"id" validate:"required"`
	Type        string              `json:"type" validate:"required,oneof=return exchange"`
	Reason      string              `json:"reason" validate:"required,oneof=size_too_small size_too_large damaged wrong_item not_as_described quality changed_mind"`
	Comment     *string             `json:"comment" validate:"omitempty,max=1000"`
	Photos      []string            `json:"photos" validate:"max=5,dive,url,max=500"` // publicUrl values from POST /uploads/presign
	RefundUPIID *string             `json:"refundUpiId" validate:"omitempty,upi"`     // required for returns
	Items       []ReturnItemRequest `json:"items" validate:"required,min=1,max=50,dive"`
}

func (r *CreateReturnRequest) Validate() error {
	if r.RefundUPIID != nil {
		upi := strings.ToLower(strings.TrimSpace(*r.RefundUPIID))
		r.RefundUPIID = &upi
	}
	return validation.Struct(r)
}

// Create asks to return or exchange items of a delivered order within the return window (see
// returnUntil and each item's returnableQty on the order). Returns refund what the pieces were
// paid for to refundUpiId once they pass quality check; shipping and COD fees are not refunded.
// Exchanges ship another size or colour of the same product for free. One request per order can
// wait for review at a time.
func (h *ReturnHandler) Create(c echo.Context, req *CreateReturnRequest) (*model.ReturnDetail, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	items := make([]service.ReturnItemInput, len(req.Items))
	for i, it := range req.Items {
		items[i] = service.ReturnItemInput{OrderItemID: it.OrderItemID, Qty: it.Qty, ExchangeVariantID: it.ExchangeVariantID}
	}
	return h.returns.Request(c.Request().Context(), service.ReturnRequestInput{UserID: uid, OrderID: req.ID,
		Type: req.Type, Reason: req.Reason, Comment: req.Comment, Photos: req.Photos, RefundUPIID: req.RefundUPIID,
		Items: items})
}

// List lists the customer's returns and exchanges, newest first.
func (h *ReturnHandler) List(c echo.Context, req *PageRequest) (*model.PaginatedResponse[model.ReturnRow], error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.returns.List(c.Request().Context(), uid, req.Page, req.Limit)
}

// Get returns one of the customer's returns with its items, timeline and credit note.
func (h *ReturnHandler) Get(c echo.Context, req *IDRequest) (*model.ReturnDetail, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.returns.Get(c.Request().Context(), uid, req.ID)
}

// CreditNote renders the GST credit note as printable HTML, once the refund is sent.
func (h *ReturnHandler) CreditNote(c echo.Context, req *IDRequest) ([]byte, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.returns.CreditNoteHTML(c.Request().Context(), &uid, req.ID)
}

type PhotoPresignRequest struct {
	ContentType string `json:"contentType" validate:"required,oneof=image/jpeg image/png image/webp"`
	Purpose     string `json:"purpose" validate:"omitempty,oneof=returns reviews"` // default returns
}

func (r *PhotoPresignRequest) Validate() error {
	if r.Purpose == "" {
		r.Purpose = "returns"
	}
	return validation.Struct(r)
}

// PresignPhoto returns a one-time form for uploading a return or review photo straight to storage
// (JPEG, PNG or WebP, up to 5 MB). Send the returned publicUrl in the return's or review's photos.
func (h *ReturnHandler) PresignPhoto(c echo.Context, req *PhotoPresignRequest) (*storage.Upload, error) {
	return h.catalog.PresignImage(c.Request().Context(), req.Purpose, req.ContentType)
}

// ---- admin ----

type AdminReturnsRequest struct {
	Status string `query:"status" validate:"omitempty,oneof=requested approved rejected pickup_scheduled received qc_passed qc_failed refunded exchanged"`
	Type   string `query:"type" validate:"omitempty,oneof=return exchange"`
	Q      string `query:"q" validate:"max=100"` // return number, order number or phone
	Page   int    `query:"page" validate:"min=0,max=1000"`
	Limit  int    `query:"limit" validate:"min=0,max=200"`
}

func (r *AdminReturnsRequest) Validate() error { return validation.Struct(r) }

// AdminList lists returns oldest first, so the queue is worked in order. status=requested is the
// review queue; status=qc_passed is waiting for a refund.
func (h *ReturnHandler) AdminList(c echo.Context, req *AdminReturnsRequest) (*model.PaginatedResponse[model.ReturnRow], error) {
	return h.returns.AdminList(c.Request().Context(), repository.AdminReturnFilter{Status: req.Status, Type: req.Type,
		Q: req.Q}, req.Page, req.Limit)
}

// AdminGet returns any return with its items, timeline, staff notes, credit note and customer.
func (h *ReturnHandler) AdminGet(c echo.Context, req *IDRequest) (*model.ReturnDetail, error) {
	return h.returns.AdminGet(c.Request().Context(), req.ID)
}

type ReturnTransitionRequest struct {
	ID              uuid.UUID `param:"id" validate:"required"`
	To              string    `json:"to" validate:"required,oneof=approved rejected pickup_scheduled received qc_passed qc_failed"`
	Note            *string   `json:"note" validate:"omitempty,max=500"`            // staff only
	RejectionReason *string   `json:"rejectionReason" validate:"omitempty,max=300"` // shown to the customer
	ReverseCourier  *string   `json:"reverseCourier" validate:"omitempty,max=50"`
	ReverseAWB      *string   `json:"reverseAwb" validate:"omitempty,max=40"`
}

func (r *ReturnTransitionRequest) Validate() error { return validation.Struct(r) }

// Transition moves a return: requested → approved or rejected; approved → pickup_scheduled (needs
// reverseCourier and reverseAwb) or straight to received when the customer sent it back; received →
// qc_passed or qc_failed. rejected and qc_failed need rejectionReason. qc_passed restocks the pieces;
// for an exchange it also books a free replacement order (status exchanged), or, if the new size sold
// out, leaves the return at qc_passed to be refunded instead.
func (h *ReturnHandler) Transition(c echo.Context, req *ReturnTransitionRequest) (*model.ReturnDetail, error) {
	actor, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.returns.Transition(c.Request().Context(), service.ReturnTransitionInput{ID: req.ID, To: req.To,
		Note: req.Note, RejectionReason: req.RejectionReason, ReverseCourier: req.ReverseCourier,
		ReverseAWB: req.ReverseAWB, Actor: &actor})
}

type RefundRequest struct {
	ID          uuid.UUID `param:"id" validate:"required"`
	UTR         string    `json:"utr" validate:"required,alphanum,min=6,max=30"` // UPI reference of the payout
	RefundUPIID *string   `json:"refundUpiId" validate:"omitempty,upi"`          // when the customer's is missing or wrong
}

func (r *RefundRequest) Validate() error {
	if r.RefundUPIID != nil {
		upi := strings.ToLower(strings.TrimSpace(*r.RefundUPIID))
		r.RefundUPIID = &upi
	}
	return validation.Struct(r)
}

// Refund records the UPI payout of a return that passed quality check: pay refundAmountPaise to
// the customer's UPI ID first, then send its UTR. Issues the GST credit note. The order is marked
// refunded once all of it is refunded.
func (h *ReturnHandler) Refund(c echo.Context, req *RefundRequest) (*model.ReturnDetail, error) {
	actor, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.returns.Refund(c.Request().Context(), service.RefundInput{ID: req.ID, UTR: req.UTR, UPIID: req.RefundUPIID,
		Actor: &actor})
}

// AdminCreditNote renders any refunded return's GST credit note as printable HTML.
func (h *ReturnHandler) AdminCreditNote(c echo.Context, req *IDRequest) ([]byte, error) {
	return h.returns.CreditNoteHTML(c.Request().Context(), nil, req.ID)
}
