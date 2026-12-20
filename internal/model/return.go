package model

import (
	"time"

	"github.com/google/uuid"
)

const (
	ReturnTypeReturn   = "return"   // money back
	ReturnTypeExchange = "exchange" // another size or colour of the same product

	ReturnRequested       = "requested"
	ReturnApproved        = "approved"
	ReturnRejected        = "rejected"
	ReturnPickupScheduled = "pickup_scheduled"
	ReturnReceived        = "received"
	ReturnQCPassed        = "qc_passed"
	ReturnQCFailed        = "qc_failed"
	ReturnRefunded        = "refunded"
	ReturnExchanged       = "exchanged"

	PaymentExchange = "exchange" // a replacement order: nothing to collect, no invoice
)

// ReturnReasons are the reasons a customer can pick.
var ReturnReasons = []string{"size_too_small", "size_too_large", "damaged", "wrong_item", "not_as_described",
	"quality", "changed_mind"}

type Return struct {
	Base
	ReturnNumber       string     `json:"returnNumber" db:"return_number"`
	OrderID            uuid.UUID  `json:"orderId" db:"order_id"`
	OrderNumber        string     `json:"orderNumber" db:"order_number"`
	UserID             uuid.UUID  `json:"-" db:"user_id"`
	Type               string     `json:"type" db:"type"`
	Status             string     `json:"status" db:"status"`
	Reason             string     `json:"reason" db:"reason"`
	Comment            *string    `json:"comment" db:"comment"`
	Photos             []string   `json:"photos" db:"photos"`
	RefundUPIID        *string    `json:"refundUpiId" db:"refund_upi_id"`
	RefundAmountPaise  int64      `json:"refundAmountPaise" db:"refund_amount_paise"`
	RefundUTR          *string    `json:"refundUtr" db:"refund_utr"`
	ReverseCourier     *string    `json:"reverseCourier" db:"reverse_courier"`
	ReverseAWB         *string    `json:"reverseAwb" db:"reverse_awb"`
	RejectionReason    *string    `json:"rejectionReason" db:"rejection_reason"`
	ReplacementOrderID *uuid.UUID `json:"replacementOrderId" db:"replacement_order_id"`
	RefundedAt         *time.Time `json:"refundedAt" db:"refunded_at"`
}

// ReturnItem is a returned order line, with what the returned pieces were paid for.
type ReturnItem struct {
	OrderItemID       uuid.UUID  `json:"orderItemId" db:"order_item_id"`
	Qty               int        `json:"qty" db:"qty"`
	Name              string     `json:"name" db:"name"`
	SKU               string     `json:"sku" db:"sku"`
	Size              string     `json:"size" db:"size"`
	Color             string     `json:"color" db:"color"`
	ImageURL          *string    `json:"imageUrl" db:"image_url"`
	HSNCode           string     `json:"hsnCode" db:"hsn_code"`
	VariantID         uuid.UUID  `json:"-" db:"variant_id"`
	GSTRateBps        int64      `json:"gstRateBps" db:"gst_rate_bps"`
	ExchangeVariantID *uuid.UUID `json:"exchangeVariantId" db:"exchange_variant_id"`
	ExchangeSize      *string    `json:"exchangeSize" db:"exchange_size"`
	ExchangeColor     *string    `json:"exchangeColor" db:"exchange_color"`
	TaxableValuePaise int64      `json:"taxableValuePaise" db:"taxable_value_paise"`
	CGSTPaise         int64      `json:"cgstPaise" db:"cgst_paise"`
	SGSTPaise         int64      `json:"sgstPaise" db:"sgst_paise"`
	IGSTPaise         int64      `json:"igstPaise" db:"igst_paise"`
	TotalPaise        int64      `json:"totalPaise" db:"total_paise"`
}

type CreditNote struct {
	ID       uuid.UUID `json:"id" db:"id"`
	Number   string    `json:"number" db:"number"`
	FY       string    `json:"fy" db:"fy"`
	IssuedAt time.Time `json:"issuedAt" db:"issued_at"`
}

type ReturnDetail struct {
	Return
	Items      []ReturnItem   `json:"items"`
	Events     []OrderEvent   `json:"events"`
	CreditNote *CreditNote    `json:"creditNote"`
	Customer   *CustomerBrief `json:"customer,omitempty"`
}

// ReturnRow is one row in the return lists.
type ReturnRow struct {
	ID                uuid.UUID `json:"id" db:"id"`
	ReturnNumber      string    `json:"returnNumber" db:"return_number"`
	OrderID           uuid.UUID `json:"orderId" db:"order_id"`
	OrderNumber       string    `json:"orderNumber" db:"order_number"`
	Type              string    `json:"type" db:"type"`
	Status            string    `json:"status" db:"status"`
	Reason            string    `json:"reason" db:"reason"`
	ItemCount         int       `json:"itemCount" db:"item_count"`
	RefundAmountPaise int64     `json:"refundAmountPaise" db:"refund_amount_paise"`
	CustomerName      string    `json:"customerName" db:"customer_name"`
	CustomerPhone     string    `json:"customerPhone" db:"customer_phone"`
	ImageURL          *string   `json:"imageUrl" db:"image_url"`
	CreatedAt         time.Time `json:"createdAt" db:"created_at"`
	Total             int       `json:"-" db:"total"`
}
