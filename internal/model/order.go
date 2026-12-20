package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	OrderPlaced         = "placed"
	OrderConfirmed      = "confirmed"
	OrderPacked         = "packed"
	OrderShipped        = "shipped"
	OrderOutForDelivery = "out_for_delivery"
	OrderDelivered      = "delivered"
	OrderCancelled      = "cancelled"
	OrderRTO            = "rto"          // returned to origin: courier couldn't deliver (COD refused, unreachable)
	OrderRTOReceived    = "rto_received" // the returned parcel is back in the warehouse
)

// Charge is a fee (shipping, cod) with its GST split.
type Charge struct {
	Kind              string `json:"kind"`
	AmountPaise       int64  `json:"amountPaise"`
	TaxableValuePaise int64  `json:"taxableValuePaise"`
	GSTRateBps        int64  `json:"gstRateBps"`
	GSTPaise          int64  `json:"gstPaise"`
	CGSTPaise         int64  `json:"cgstPaise"`
	SGSTPaise         int64  `json:"sgstPaise"`
	IGSTPaise         int64  `json:"igstPaise"`
}

type ShippingAddress struct {
	Name     string  `json:"name"`
	Phone    string  `json:"phone"`
	Line1    string  `json:"line1"`
	Line2    *string `json:"line2"`
	Landmark *string `json:"landmark"`
	City     string  `json:"city"`
	State    string  `json:"state"`
	Pincode  string  `json:"pincode"`
}

type Order struct {
	Base
	OrderNumber         string          `json:"orderNumber" db:"order_number"`
	UserID              uuid.UUID       `json:"userId" db:"user_id"`
	Status              string          `json:"status" db:"status"`
	PaymentMethod       string          `json:"paymentMethod" db:"payment_method"`
	PaymentStatus       string          `json:"paymentStatus" db:"payment_status"`
	Source              string          `json:"source" db:"source"`
	PlacedBy            *uuid.UUID      `json:"-" db:"placed_by"`
	ShippingAddress     ShippingAddress `json:"shippingAddress" db:"shipping_address"`
	ShipStateCode       string          `json:"shipStateCode" db:"ship_state_code"`
	ItemCount           int             `json:"itemCount" db:"item_count"`
	MRPTotalPaise       int64           `json:"mrpTotalPaise" db:"mrp_total_paise"`
	ItemDiscountPaise   int64           `json:"itemDiscountPaise" db:"item_discount_paise"`
	SubtotalPaise       int64           `json:"subtotalPaise" db:"subtotal_paise"`
	CouponID            *uuid.UUID      `json:"-" db:"coupon_id"`
	CouponCode          *string         `json:"couponCode" db:"coupon_code"`
	CouponDiscountPaise int64           `json:"couponDiscountPaise" db:"coupon_discount_paise"`
	ShippingFeePaise    int64           `json:"shippingFeePaise" db:"shipping_fee_paise"`
	CODFeePaise         int64           `json:"codFeePaise" db:"cod_fee_paise"`
	TaxableValuePaise   int64           `json:"taxableValuePaise" db:"taxable_value_paise"`
	GSTPaise            int64           `json:"gstPaise" db:"gst_paise"`
	CGSTPaise           int64           `json:"cgstPaise" db:"cgst_paise"`
	SGSTPaise           int64           `json:"sgstPaise" db:"sgst_paise"`
	IGSTPaise           int64           `json:"igstPaise" db:"igst_paise"`
	TotalPaise          int64           `json:"totalPaise" db:"total_paise"`
	Charges             []Charge        `json:"charges" db:"charges"`
	CourierName         *string         `json:"courierName" db:"courier_name"`
	AWB                 *string         `json:"awb" db:"awb"`
	TrackingURL         *string         `json:"trackingUrl" db:"tracking_url"`
	CancelReason        *string         `json:"cancelReason" db:"cancel_reason"`
	AdminNotes          *string         `json:"adminNotes,omitempty" db:"admin_notes"`
	ConfirmedAt         *time.Time      `json:"confirmedAt" db:"confirmed_at"`
	PackedAt            *time.Time      `json:"packedAt" db:"packed_at"`
	ShippedAt           *time.Time      `json:"shippedAt" db:"shipped_at"`
	DeliveredAt         *time.Time      `json:"deliveredAt" db:"delivered_at"`
	CancelledAt         *time.Time      `json:"cancelledAt" db:"cancelled_at"`
}

type OrderItem struct {
	ID                  uuid.UUID `json:"id" db:"id"`
	Position            int       `json:"-" db:"position"`
	VariantID           uuid.UUID `json:"variantId" db:"variant_id"`
	ProductID           uuid.UUID `json:"productId" db:"product_id"`
	Name                string    `json:"name" db:"name"`
	SKU                 string    `json:"sku" db:"sku"`
	Size                string    `json:"size" db:"size"`
	Color               string    `json:"color" db:"color"`
	ImageURL            *string   `json:"imageUrl" db:"image_url"`
	HSNCode             string    `json:"hsnCode" db:"hsn_code"`
	IsReturnable        bool      `json:"isReturnable" db:"is_returnable"`
	ReturnableQty       int       `json:"returnableQty" db:"-"` // pieces that can still be returned (customer order view)
	Qty                 int       `json:"qty" db:"qty"`
	MRPPaise            int64     `json:"mrpPaise" db:"mrp_paise"`
	UnitPricePaise      int64     `json:"unitPricePaise" db:"unit_price_paise"`
	SubtotalPaise       int64     `json:"subtotalPaise" db:"subtotal_paise"`
	CouponDiscountPaise int64     `json:"couponDiscountPaise" db:"coupon_discount_paise"`
	TaxableValuePaise   int64     `json:"taxableValuePaise" db:"taxable_value_paise"`
	GSTRateBps          int64     `json:"gstRateBps" db:"gst_rate_bps"`
	GSTPaise            int64     `json:"gstPaise" db:"gst_paise"`
	CGSTPaise           int64     `json:"cgstPaise" db:"cgst_paise"`
	SGSTPaise           int64     `json:"sgstPaise" db:"sgst_paise"`
	IGSTPaise           int64     `json:"igstPaise" db:"igst_paise"`
	TotalPaise          int64     `json:"totalPaise" db:"total_paise"`
}

type OrderEvent struct {
	ID         int64      `json:"-" db:"id"`
	FromStatus *string    `json:"fromStatus" db:"from_status"`
	ToStatus   string     `json:"toStatus" db:"to_status"`
	Note       *string    `json:"note,omitempty" db:"note"`
	ActorID    *uuid.UUID `json:"-" db:"actor_id"`
	CreatedAt  time.Time  `json:"createdAt" db:"created_at"`
}

type Invoice struct {
	ID       uuid.UUID `json:"id" db:"id"`
	OrderID  uuid.UUID `json:"-" db:"order_id"`
	Number   string    `json:"number" db:"number"`
	FY       string    `json:"fy" db:"fy"`
	IssuedAt time.Time `json:"issuedAt" db:"issued_at"`
}

// CustomerBrief is shown to staff on an order.
type CustomerBrief struct {
	ID       uuid.UUID `json:"id"`
	Phone    string    `json:"phone"`
	Name     *string   `json:"name"`
	RTOCount int       `json:"rtoCount"`
}

type OrderDetail struct {
	Order
	Items     []OrderItem  `json:"items"`
	Events    []OrderEvent `json:"events"`
	Invoice   *Invoice     `json:"invoice"`
	CanCancel bool         `json:"canCancel"` // the customer may still cancel
	// ReturnUntil is when returns close; null when the order can't be returned now.
	ReturnUntil *time.Time     `json:"returnUntil"`
	Customer    *CustomerBrief `json:"customer,omitempty"`
}

// OrderSummary is one row in "My orders".
type OrderSummary struct {
	ID          uuid.UUID `json:"id" db:"id"`
	OrderNumber string    `json:"orderNumber" db:"order_number"`
	Status      string    `json:"status" db:"status"`
	TotalPaise  int64     `json:"totalPaise" db:"total_paise"`
	ItemCount   int       `json:"itemCount" db:"item_count"`
	ImageURL    *string   `json:"imageUrl" db:"image_url"`
	CreatedAt   time.Time `json:"createdAt" db:"created_at"`
	Total       int       `json:"-" db:"total"`
}

// AdminOrderRow is one row in the staff order list.
type AdminOrderRow struct {
	ID            uuid.UUID `json:"id" db:"id"`
	OrderNumber   string    `json:"orderNumber" db:"order_number"`
	Status        string    `json:"status" db:"status"`
	PaymentStatus string    `json:"paymentStatus" db:"payment_status"`
	Source        string    `json:"source" db:"source"`
	TotalPaise    int64     `json:"totalPaise" db:"total_paise"`
	ItemCount     int       `json:"itemCount" db:"item_count"`
	CustomerName  string    `json:"customerName" db:"customer_name"`
	CustomerPhone string    `json:"customerPhone" db:"customer_phone"`
	City          string    `json:"city" db:"city"`
	Pincode       string    `json:"pincode" db:"pincode"`
	CourierName   *string   `json:"courierName" db:"courier_name"`
	AWB           *string   `json:"awb" db:"awb"`
	RTOCount      int       `json:"rtoCount" db:"rto_count"`
	Flagged       bool      `json:"flagged" db:"flagged"` // customer has had COD orders returned before
	CreatedAt     time.Time `json:"createdAt" db:"created_at"`
	Total         int       `json:"-" db:"total"`
}

// FormatRupees renders paise the Indian way: 12345678 → "₹1,23,456.78", 149900 → "₹1,499".
func FormatRupees(paise int64) string {
	sign := ""
	if paise < 0 {
		sign, paise = "-", -paise
	}
	s := strconv.FormatInt(paise/100, 10)
	if len(s) > 3 {
		head, tail := s[:len(s)-3], s[len(s)-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		s = strings.Join(append([]string{head}, groups...), ",") + "," + tail
	}
	if p := paise % 100; p != 0 {
		s += fmt.Sprintf(".%02d", p)
	}
	return sign + "₹" + s
}
