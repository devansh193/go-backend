package model

import (
	"time"

	"github.com/google/uuid"
)

// Settings are edited by super admins. Money in paise, rates in basis points (500 = 5%).
type Settings struct {
	Store   StoreSettings  `json:"store"`
	Fees    FeeSettings    `json:"fees"`
	GST     GSTSettings    `json:"gst"`
	Returns ReturnSettings `json:"returns"`
}

type StoreSettings struct {
	LegalName             string `json:"legalName" validate:"max=200"`
	GSTIN                 string `json:"gstin" validate:"omitempty,len=15"`
	StateCode             string `json:"stateCode" validate:"omitempty,len=2,numeric"` // GST state code of the warehouse, e.g. "07"
	Address               string `json:"address" validate:"max=500"`
	Manufacturer          string `json:"manufacturer" validate:"max=500"` // name and address shown on product pages
	CustomerCarePhone     string `json:"customerCarePhone" validate:"max=20"`
	CustomerCareEmail     string `json:"customerCareEmail" validate:"omitempty,email,max=200"`
	GrievanceOfficerName  string `json:"grievanceOfficerName" validate:"max=100"`
	GrievanceOfficerEmail string `json:"grievanceOfficerEmail" validate:"omitempty,email,max=200"`
	GrievanceOfficerPhone string `json:"grievanceOfficerPhone" validate:"max=20"`
}

type FeeSettings struct {
	FreeShippingThresholdPaise int64 `json:"freeShippingThresholdPaise" validate:"min=0"`
	ShippingFeePaise           int64 `json:"shippingFeePaise" validate:"min=0"`
	CODFeePaise                int64 `json:"codFeePaise" validate:"min=0"`
	CODMaxOrderPaise           int64 `json:"codMaxOrderPaise" validate:"min=0"` // 0 = no limit
	CODBlockRTOCount           int   `json:"codBlockRtoCount" validate:"min=0"` // 0 = never block
}

// GSTSettings: apparel is taxed per piece. A piece whose value before tax is at or under the
// threshold takes the low rate; anything above takes the high rate.
type GSTSettings struct {
	SlabThresholdPaise int64 `json:"slabThresholdPaise" validate:"min=1"`
	LowRateBps         int64 `json:"lowRateBps" validate:"min=0,max=2800"`
	HighRateBps        int64 `json:"highRateBps" validate:"min=0,max=2800"`
}

type ReturnSettings struct {
	WindowDays int `json:"windowDays" validate:"min=0,max=90"`
}

func DefaultSettings() Settings {
	return Settings{
		Store: StoreSettings{},
		Fees: FeeSettings{FreeShippingThresholdPaise: 99900, ShippingFeePaise: 7900, CODFeePaise: 4900,
			CODMaxOrderPaise: 1000000, CODBlockRTOCount: 2},
		GST:     GSTSettings{SlabThresholdPaise: 250000, LowRateBps: 500, HighRateBps: 1800},
		Returns: ReturnSettings{WindowDays: 7},
	}
}

// StoreInfo is the public part of the store settings (footer, policies, grievance page).
type StoreInfo struct {
	LegalName             string `json:"legalName"`
	GSTIN                 string `json:"gstin"`
	Address               string `json:"address"`
	CustomerCarePhone     string `json:"customerCarePhone"`
	CustomerCareEmail     string `json:"customerCareEmail"`
	GrievanceOfficerName  string `json:"grievanceOfficerName"`
	GrievanceOfficerEmail string `json:"grievanceOfficerEmail"`
	GrievanceOfficerPhone string `json:"grievanceOfficerPhone"`
	ReturnWindowDays      int    `json:"returnWindowDays"`
	// ConsentVersion is the privacy notice customers agree to; show it on the privacy page.
	ConsentVersion string `json:"consentVersion"`
}

const (
	CouponFlat    = "flat"
	CouponPercent = "percent"
)

type Coupon struct {
	Base
	Code             string     `json:"code" db:"code"`
	Description      *string    `json:"description" db:"description"`
	Type             string     `json:"type" db:"type"`
	Value            int64      `json:"value" db:"value"`
	MaxDiscountPaise *int64     `json:"maxDiscountPaise" db:"max_discount_paise"`
	MinCartPaise     int64      `json:"minCartPaise" db:"min_cart_paise"`
	StartsAt         time.Time  `json:"startsAt" db:"starts_at"`
	EndsAt           *time.Time `json:"endsAt" db:"ends_at"`
	UsageLimit       *int       `json:"usageLimit" db:"usage_limit"`
	PerUserLimit     *int       `json:"perUserLimit" db:"per_user_limit"`
	FirstOrderOnly   bool       `json:"firstOrderOnly" db:"first_order_only"`
	CategoryID       *uuid.UUID `json:"categoryId" db:"category_id"`
	IsListed         bool       `json:"isListed" db:"is_listed"`
	IsActive         bool       `json:"isActive" db:"is_active"`
	UsedCount        int        `json:"usedCount" db:"used_count"`
}

// CartLine is a cart row joined with the live variant and product.
type CartLine struct {
	VariantID    uuid.UUID `db:"variant_id"`
	ProductID    uuid.UUID `db:"product_id"`
	CategoryID   uuid.UUID `db:"category_id"`
	Name         string    `db:"name"`
	Slug         string    `db:"slug"`
	HSNCode      string    `db:"hsn_code"`
	IsReturnable bool      `db:"is_returnable"`
	SKU          string    `db:"sku"`
	Size         string    `db:"size"`
	Color        string    `db:"color"`
	MRPPaise     int64     `db:"mrp_paise"`
	PricePaise   int64     `db:"price_paise"`
	Stock        int       `db:"stock"`
	Available    bool      `db:"available"` // variant active and product live
	ImageURL     *string   `db:"image_url"`
	Qty          int       `db:"qty"`
}

// PublicCoupon is a coupon as shoppers browse it.
type PublicCoupon struct {
	Code             string     `json:"code"`
	Description      *string    `json:"description"`
	Type             string     `json:"type"`
	Value            int64      `json:"value"`
	MaxDiscountPaise *int64     `json:"maxDiscountPaise"`
	MinCartPaise     int64      `json:"minCartPaise"`
	EndsAt           *time.Time `json:"endsAt"`
	FirstOrderOnly   bool       `json:"firstOrderOnly"`
}

// LegalInfo is the Legal Metrology and e-commerce rules block on a product page.
type LegalInfo struct {
	Manufacturer      string `json:"manufacturer"`
	CountryOfOrigin   string `json:"countryOfOrigin"`
	CustomerCarePhone string `json:"customerCarePhone"`
	CustomerCareEmail string `json:"customerCareEmail"`
	ReturnWindowDays  int    `json:"returnWindowDays"` // 0 when the product isn't returnable
}
