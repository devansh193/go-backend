package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Sales figures count orders as placed (IST days), leaving out cancelled orders and ₹0
// exchange replacements.

type SalesPeriod struct {
	Orders        int   `json:"orders"`
	GrossPaise    int64 `json:"grossPaise"`
	AvgOrderPaise int64 `json:"avgOrderPaise"`
}

type DayPoint struct {
	Date       string `json:"date" db:"day"` // YYYY-MM-DD, IST
	Orders     int    `json:"orders" db:"orders"`
	GrossPaise int64  `json:"grossPaise" db:"gross_paise"`
}

type DashboardQueues struct {
	CODToConfirm      int `json:"codToConfirm" db:"cod_to_confirm"`
	ToPack            int `json:"toPack" db:"to_pack"`
	ToShip            int `json:"toShip" db:"to_ship"`
	InTransit         int `json:"inTransit" db:"in_transit"`
	OpenReturns       int `json:"openReturns" db:"open_returns"`
	RefundsDue        int `json:"refundsDue" db:"refunds_due"`
	PendingReviews    int `json:"pendingReviews" db:"pending_reviews"`
	OpenGrievances    int `json:"openGrievances" db:"open_grievances"`
	OverdueGrievances int `json:"overdueGrievances" db:"overdue_grievances"`
	LowStockVariants  int `json:"lowStockVariants" db:"low_stock_variants"` // active variants with 5 or fewer left
}

type Dashboard struct {
	Today       SalesPeriod     `json:"today"`
	Last7Days   SalesPeriod     `json:"last7Days"`
	Last30Days  SalesPeriod     `json:"last30Days"`
	Daily       []DayPoint      `json:"daily"` // last 30 days, oldest first, every day present
	Queues      DashboardQueues `json:"queues"`
	RTORatePct  float64         `json:"rtoRatePct"` // of orders shipped in the last 30 days that have an outcome
	GeneratedAt time.Time       `json:"generatedAt"`
}

// ---- reports ----

type SalesDay struct {
	Date                string `json:"date" db:"day"`
	Orders              int    `json:"orders" db:"orders"`
	Units               int    `json:"units" db:"units"`
	MRPPaise            int64  `json:"mrpPaise" db:"mrp_paise"`
	ItemDiscountPaise   int64  `json:"itemDiscountPaise" db:"item_discount_paise"`
	CouponDiscountPaise int64  `json:"couponDiscountPaise" db:"coupon_discount_paise"`
	FeesPaise           int64  `json:"feesPaise" db:"fees_paise"` // shipping + COD fees
	GSTPaise            int64  `json:"gstPaise" db:"gst_paise"`
	TotalPaise          int64  `json:"totalPaise" db:"total_paise"`
	Cancelled           int    `json:"cancelled" db:"cancelled"`
}

type SalesReport struct {
	From   string     `json:"from"`
	To     string     `json:"to"`
	Days   []SalesDay `json:"days"`
	Totals SalesDay   `json:"totals"`
}

type ProductSales struct {
	ProductID     uuid.UUID `json:"productId" db:"product_id"`
	Name          string    `json:"name" db:"name"`
	Units         int       `json:"units" db:"units"`
	RevenuePaise  int64     `json:"revenuePaise" db:"revenue_paise"`
	ReturnedUnits int       `json:"returnedUnits" db:"returned_units"`
	ReturnRatePct float64   `json:"returnRatePct" db:"-"`
	Stock         int       `json:"stock" db:"stock"`
}

type ProductReport struct {
	From     string         `json:"from"`
	To       string         `json:"to"`
	Products []ProductSales `json:"products"` // top 200 by revenue
}

type ReasonCount struct {
	Reason      string `json:"reason" db:"reason"`
	Returns     int    `json:"returns" db:"returns"`
	Units       int    `json:"units" db:"units"`
	AmountPaise int64  `json:"amountPaise" db:"amount_paise"`
}

type ReturnReport struct {
	From          string        `json:"from"`
	To            string        `json:"to"`
	Returns       int           `json:"returns"`   // requests of type return in the period
	Exchanges     int           `json:"exchanges"` // requests of type exchange
	Rejected      int           `json:"rejected"`  // rejected or failed quality check
	UnitsReturned int           `json:"unitsReturned"`
	UnitsSold     int           `json:"unitsSold"`
	ReturnRatePct float64       `json:"returnRatePct"` // units asked back / units sold, same period
	RefundedPaise int64         `json:"refundedPaise"` // refunds paid in the period
	ByReason      []ReasonCount `json:"byReason"`
}

type RTORow struct {
	Key       string  `json:"key" db:"key"`               // courier name or pincode
	Place     *string `json:"place,omitempty" db:"place"` // "District, State" for pincodes
	Shipped   int     `json:"shipped" db:"shipped"`       // with an outcome: delivered or RTO
	Delivered int     `json:"delivered" db:"delivered"`
	RTO       int     `json:"rto" db:"rto"`
	RatePct   float64 `json:"ratePct" db:"-"`
}

type RTOReport struct {
	From      string   `json:"from"`
	To        string   `json:"to"`
	Total     RTORow   `json:"total"`
	ByCourier []RTORow `json:"byCourier"`
	ByPincode []RTORow `json:"byPincode"` // 50 pincodes with the most RTOs
}

// ---- customers ----

type CustomerRow struct {
	ID          uuid.UUID  `json:"id" db:"id"`
	Name        *string    `json:"name" db:"name"`
	Phone       string     `json:"phone" db:"phone"` // masked for order_ops
	Email       *string    `json:"email" db:"email"`
	IsBlocked   bool       `json:"isBlocked" db:"is_blocked"`
	RTOCount    int        `json:"rtoCount" db:"rto_count"`
	Orders      int        `json:"orders" db:"orders"`
	SpentPaise  int64      `json:"spentPaise" db:"spent_paise"` // delivered orders
	LastOrderAt *time.Time `json:"lastOrderAt" db:"last_order_at"`
	CreatedAt   time.Time  `json:"createdAt" db:"created_at"`
	Total       int        `json:"-" db:"total"`
}

type CustomerOrder struct {
	ID          uuid.UUID `json:"id" db:"id"`
	OrderNumber string    `json:"orderNumber" db:"order_number"`
	Status      string    `json:"status" db:"status"`
	TotalPaise  int64     `json:"totalPaise" db:"total_paise"`
	ItemCount   int       `json:"itemCount" db:"item_count"`
	CreatedAt   time.Time `json:"createdAt" db:"created_at"`
}

type CustomerDetail struct {
	CustomerRow
	MarketingConsent bool            `json:"marketingConsent" db:"marketing_consent"`
	StaffNotes       *string         `json:"staffNotes" db:"staff_notes"`
	Returns          int             `json:"returns" db:"returns"`
	OpenGrievances   int             `json:"openGrievances" db:"open_grievances"`
	Addresses        []Address       `json:"addresses" db:"-"`
	RecentOrders     []CustomerOrder `json:"recentOrders" db:"-"` // last 20
}

// ---- audit log ----

type AuditEntry struct {
	ID         int64           `json:"id" db:"id"`
	ActorID    *uuid.UUID      `json:"actorId" db:"actor_id"`
	ActorName  *string         `json:"actorName" db:"actor_name"`
	ActorPhone *string         `json:"actorPhone" db:"actor_phone"`
	ActorRole  *string         `json:"actorRole" db:"actor_role"`
	Method     string          `json:"method" db:"method"`
	Route      string          `json:"route" db:"route"`
	Path       string          `json:"path" db:"path"`
	Status     int             `json:"status" db:"status"`
	Body       json.RawMessage `json:"body" db:"body"`
	IP         *string         `json:"ip" db:"ip"`
	CreatedAt  time.Time       `json:"createdAt" db:"created_at"`
	Total      int             `json:"-" db:"total"`
}
