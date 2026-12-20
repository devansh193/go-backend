package service

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"reet/backend/internal/model"
)

// Destination is what pricing needs from the delivery pincode.
type Destination struct {
	StateCode   string // GST state code
	Serviceable bool
	CODAllowed  bool
}

type PricingInput struct {
	Lines            []model.CartLine
	Coupon           *model.Coupon
	CouponUserUses   int                // times this user already used Coupon
	CouponCategories map[uuid.UUID]bool // categories the coupon covers; nil = whole store
	FirstOrder       bool
	Settings         model.Settings
	Dest             *Destination // nil on the cart page, before an address is chosen
	RTOCount         int          // the customer's past returned-to-origin COD orders
	Now              time.Time
}

type QuoteLine struct {
	VariantID           uuid.UUID `json:"variantId"`
	ProductID           uuid.UUID `json:"productId"`
	Name                string    `json:"name"`
	Slug                string    `json:"slug"`
	SKU                 string    `json:"sku"`
	Size                string    `json:"size"`
	Color               string    `json:"color"`
	ImageURL            *string   `json:"imageUrl"`
	HSNCode             string    `json:"hsnCode"`
	IsReturnable        bool      `json:"isReturnable"`
	Qty                 int       `json:"qty"`
	MRPPaise            int64     `json:"mrpPaise"`   // per piece
	PricePaise          int64     `json:"pricePaise"` // per piece
	DiscountPct         int       `json:"discountPct"`
	SubtotalPaise       int64     `json:"subtotalPaise"` // price × qty
	CouponDiscountPaise int64     `json:"couponDiscountPaise"`
	TaxableValuePaise   int64     `json:"taxableValuePaise"`
	GSTRateBps          int64     `json:"gstRateBps"`
	GSTPaise            int64     `json:"gstPaise"`
	CGSTPaise           int64     `json:"cgstPaise"`
	SGSTPaise           int64     `json:"sgstPaise"`
	IGSTPaise           int64     `json:"igstPaise"`
	TotalPaise          int64     `json:"totalPaise"`
	Problem             string    `json:"problem,omitempty"` // set lines are left out of every total
}

// QuoteCharge is a fee. Fees are part of the supply of goods, so they are taxed at the
// highest rate among the items (the principal supply).
type QuoteCharge = model.Charge

type Delivery struct {
	Serviceable  bool   `json:"serviceable"`
	CODAvailable bool   `json:"codAvailable"`
	CODReason    string `json:"codReason,omitempty"`
}

// Quote is the full price breakdown. All prices include GST; the tax fields show the part of
// each amount that is tax. CGST/SGST/IGST are filled once the destination is known.
type Quote struct {
	Lines                []QuoteLine   `json:"lines"`
	Charges              []QuoteCharge `json:"charges"`
	ItemCount            int           `json:"itemCount"`
	MRPTotalPaise        int64         `json:"mrpTotalPaise"`
	ItemDiscountPaise    int64         `json:"itemDiscountPaise"`
	SubtotalPaise        int64         `json:"subtotalPaise"`
	CouponCode           string        `json:"couponCode,omitempty"`
	CouponDiscountPaise  int64         `json:"couponDiscountPaise"`
	CouponError          string        `json:"couponError,omitempty"`
	ShippingFeePaise     int64         `json:"shippingFeePaise"`
	CODFeePaise          int64         `json:"codFeePaise"`
	TaxableValuePaise    int64         `json:"taxableValuePaise"`
	GSTPaise             int64         `json:"gstPaise"`
	CGSTPaise            int64         `json:"cgstPaise"`
	SGSTPaise            int64         `json:"sgstPaise"`
	IGSTPaise            int64         `json:"igstPaise"`
	TotalPaise           int64         `json:"totalPaise"`
	FreeShippingGapPaise int64         `json:"freeShippingGapPaise"` // add this much more for free shipping
	Delivery             *Delivery     `json:"delivery"`
	Problems             []string      `json:"problems"`
	CanPlaceOrder        bool          `json:"canPlaceOrder"`
}

// Price computes a quote. It is pure: same input, same output, no I/O.
func Price(in PricingInput) *Quote {
	q := &Quote{Lines: make([]QuoteLine, 0, len(in.Lines)), Charges: []QuoteCharge{}, Problems: []string{}}

	var valid []int
	for _, l := range in.Lines {
		ql := QuoteLine{
			VariantID: l.VariantID, ProductID: l.ProductID, Name: l.Name, Slug: l.Slug, SKU: l.SKU, Size: l.Size,
			Color: l.Color, ImageURL: l.ImageURL, HSNCode: l.HSNCode, IsReturnable: l.IsReturnable, Qty: l.Qty,
			MRPPaise: l.MRPPaise, PricePaise: l.PricePaise, DiscountPct: model.DiscountPct(l.MRPPaise, l.PricePaise),
			SubtotalPaise: l.PricePaise * int64(l.Qty),
		}
		switch {
		case !l.Available:
			ql.Problem = "No longer available"
		case l.Stock == 0:
			ql.Problem = "Out of stock"
		case l.Qty > l.Stock:
			ql.Problem = fmt.Sprintf("Only %d left", l.Stock)
		}
		if ql.Problem != "" {
			q.Problems = append(q.Problems, fmt.Sprintf("%s (%s, %s): %s", l.Name, l.Size, l.Color, ql.Problem))
		} else {
			valid = append(valid, len(q.Lines))
			q.ItemCount += l.Qty
			q.MRPTotalPaise += l.MRPPaise * int64(l.Qty)
			q.SubtotalPaise += ql.SubtotalPaise
		}
		q.Lines = append(q.Lines, ql)
	}
	q.ItemDiscountPaise = q.MRPTotalPaise - q.SubtotalPaise
	if len(in.Lines) == 0 {
		q.Problems = append(q.Problems, "Your bag is empty")
	}

	if in.Coupon != nil {
		q.CouponCode = in.Coupon.Code
		applyCoupon(in, q, valid)
	}

	// Tax per line: the slab depends on the per-piece value after the coupon.
	gst := in.Settings.GST
	split := splitter(in)
	var chargeRate int64
	for _, i := range valid {
		l := &q.Lines[i]
		net := l.SubtotalPaise - l.CouponDiscountPaise
		l.GSTRateBps = gst.HighRateBps
		if net*10000 <= gst.SlabThresholdPaise*int64(l.Qty)*(10000+gst.LowRateBps) {
			l.GSTRateBps = gst.LowRateBps
		}
		chargeRate = max(chargeRate, l.GSTRateBps)
		l.TotalPaise = net
		l.TaxableValuePaise, l.GSTPaise, l.CGSTPaise, l.SGSTPaise, l.IGSTPaise = taxOf(net, l.GSTRateBps, split)
		q.addTax(l.TaxableValuePaise, l.GSTPaise, l.CGSTPaise, l.SGSTPaise, l.IGSTPaise)
	}

	goods := q.SubtotalPaise - q.CouponDiscountPaise
	fees := in.Settings.Fees
	if len(valid) > 0 && goods < fees.FreeShippingThresholdPaise {
		q.ShippingFeePaise = fees.ShippingFeePaise
		q.FreeShippingGapPaise = fees.FreeShippingThresholdPaise - goods
	}

	if in.Dest != nil {
		d := &Delivery{Serviceable: in.Dest.Serviceable}
		beforeCOD := goods + q.ShippingFeePaise
		switch {
		case !in.Dest.Serviceable:
			q.Problems = append(q.Problems, "We don't deliver to this pincode yet")
		case !in.Dest.CODAllowed:
			d.CODReason = "Cash on delivery isn't available for this pincode"
		case fees.CODMaxOrderPaise > 0 && beforeCOD > fees.CODMaxOrderPaise:
			d.CODReason = "Cash on delivery is available on orders up to " + formatRupees(fees.CODMaxOrderPaise)
		case fees.CODBlockRTOCount > 0 && in.RTOCount >= fees.CODBlockRTOCount:
			d.CODReason = "Cash on delivery isn't available on this account"
		default:
			d.CODAvailable = true
			if len(valid) > 0 {
				q.CODFeePaise = fees.CODFeePaise
			}
		}
		if d.Serviceable && !d.CODAvailable {
			q.Problems = append(q.Problems, d.CODReason+". Only cash on delivery is offered right now")
		}
		if in.Settings.Store.StateCode == "" {
			q.Problems = append(q.Problems, "Checkout is not available right now")
		}
		q.Delivery = d
	}

	for _, ch := range []struct {
		kind   string
		amount int64
	}{{"shipping", q.ShippingFeePaise}, {"cod", q.CODFeePaise}} {
		if ch.amount == 0 {
			continue
		}
		c := QuoteCharge{Kind: ch.kind, AmountPaise: ch.amount, GSTRateBps: chargeRate}
		c.TaxableValuePaise, c.GSTPaise, c.CGSTPaise, c.SGSTPaise, c.IGSTPaise = taxOf(ch.amount, chargeRate, split)
		q.addTax(c.TaxableValuePaise, c.GSTPaise, c.CGSTPaise, c.SGSTPaise, c.IGSTPaise)
		q.Charges = append(q.Charges, c)
	}

	q.TotalPaise = goods + q.ShippingFeePaise + q.CODFeePaise
	q.CanPlaceOrder = in.Dest != nil && len(valid) > 0 && len(q.Problems) == 0 && q.CouponError == ""
	return q
}

func (q *Quote) addTax(taxable, gst, cgst, sgst, igst int64) {
	q.TaxableValuePaise += taxable
	q.GSTPaise += gst
	q.CGSTPaise += cgst
	q.SGSTPaise += sgst
	q.IGSTPaise += igst
}

type taxSplit int

const (
	splitUnknown taxSplit = iota // no destination yet: total GST only
	splitIntra                   // same state as the warehouse: CGST + SGST
	splitInter                   // another state: IGST
)

func splitter(in PricingInput) taxSplit {
	switch {
	case in.Dest == nil || in.Settings.Store.StateCode == "":
		return splitUnknown
	case in.Dest.StateCode == in.Settings.Store.StateCode:
		return splitIntra
	default:
		return splitInter
	}
}

// taxOf splits a GST-inclusive amount into taxable value and tax, rounding half up.
func taxOf(inclusive, rateBps int64, split taxSplit) (taxable, gst, cgst, sgst, igst int64) {
	d := 10000 + rateBps
	taxable = (inclusive*10000 + d/2) / d
	gst = inclusive - taxable
	switch split {
	case splitIntra:
		cgst = gst / 2
		sgst = gst - cgst
	case splitInter:
		igst = gst
	}
	return
}

// applyCoupon checks the coupon and spreads its discount over eligible lines in proportion to
// their value; the last eligible line absorbs rounding so the shares add up exactly.
func applyCoupon(in PricingInput, q *Quote, valid []int) {
	c := in.Coupon
	switch {
	case !c.IsActive:
		q.CouponError = "This coupon is no longer active"
	case in.Now.Before(c.StartsAt):
		q.CouponError = "This coupon isn't active yet"
	case c.EndsAt != nil && !in.Now.Before(*c.EndsAt):
		q.CouponError = "This coupon has expired"
	case c.UsageLimit != nil && c.UsedCount >= *c.UsageLimit:
		q.CouponError = "This coupon has been fully redeemed"
	case c.PerUserLimit != nil && in.CouponUserUses >= *c.PerUserLimit:
		q.CouponError = "You've already used this coupon"
	case c.FirstOrderOnly && !in.FirstOrder:
		q.CouponError = "This coupon is only for your first order"
	}
	if q.CouponError != "" {
		return
	}

	var eligible []int
	var base int64
	for _, i := range valid {
		if in.CouponCategories == nil || in.CouponCategories[in.Lines[i].CategoryID] { // q.Lines[i] is in.Lines[i]
			eligible = append(eligible, i)
			base += q.Lines[i].SubtotalPaise
		}
	}
	switch {
	case base == 0:
		q.CouponError = "This coupon doesn't apply to the items in your bag"
		return
	case base < c.MinCartPaise:
		q.CouponError = "Add " + formatRupees(c.MinCartPaise-base) + " more to use this coupon"
		return
	}

	discount := min(c.Value, base)
	if c.Type == model.CouponPercent {
		discount = base * c.Value / 100
	}
	if c.MaxDiscountPaise != nil {
		discount = min(discount, *c.MaxDiscountPaise)
	}
	left := discount
	for k, i := range eligible {
		share := discount * q.Lines[i].SubtotalPaise / base
		if k == len(eligible)-1 {
			share = left
		}
		left -= share
		q.Lines[i].CouponDiscountPaise = share
	}
	q.CouponDiscountPaise = discount
}

func formatRupees(paise int64) string { return model.FormatRupees(paise) }
