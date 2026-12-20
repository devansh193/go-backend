package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"reet/backend/internal/model"
)

var (
	now     = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	kurtas  = uuid.New()
	sarees  = uuid.New()
	delhi   = &Destination{StateCode: "07", Serviceable: true, CODAllowed: true}
	mumbai  = &Destination{StateCode: "27", Serviceable: true, CODAllowed: true}
	setting = func() model.Settings {
		s := model.DefaultSettings()
		s.Store.StateCode = "07"
		return s
	}
)

func line(pricePaise int64, qty int) model.CartLine {
	return model.CartLine{VariantID: uuid.New(), ProductID: uuid.New(), CategoryID: kurtas, Name: "Kurta", Size: "M",
		Color: "Blue", MRPPaise: pricePaise, PricePaise: pricePaise, Stock: 10, Available: true, Qty: qty}
}

func coupon(typ string, value int64) *model.Coupon {
	return &model.Coupon{Code: "SAVE", Type: typ, Value: value, StartsAt: now.Add(-time.Hour), IsActive: true}
}

// checkInvariants: every amount splits exactly into taxable + tax, and the parts add up to the total.
func checkInvariants(t *testing.T, q *Quote) {
	t.Helper()
	var sum, taxable, gst int64
	for _, l := range q.Lines {
		if l.Problem != "" {
			continue
		}
		assert.Equal(t, l.TotalPaise, l.TaxableValuePaise+l.GSTPaise)
		if split := l.CGSTPaise + l.SGSTPaise + l.IGSTPaise; split != 0 {
			assert.Equal(t, l.GSTPaise, split)
		}
		sum, taxable, gst = sum+l.TotalPaise, taxable+l.TaxableValuePaise, gst+l.GSTPaise
	}
	for _, c := range q.Charges {
		assert.Equal(t, c.AmountPaise, c.TaxableValuePaise+c.GSTPaise)
		sum, taxable, gst = sum+c.AmountPaise, taxable+c.TaxableValuePaise, gst+c.GSTPaise
	}
	assert.Equal(t, q.TotalPaise, sum)
	assert.Equal(t, q.TaxableValuePaise, taxable)
	assert.Equal(t, q.GSTPaise, gst)
}

func TestGSTSlabUsesPriceAfterCoupon(t *testing.T) {
	// ₹2,700 is above ₹2,500 + 5% (₹2,625), so 18%...
	q := Price(PricingInput{Lines: []model.CartLine{line(270000, 1)}, Settings: setting(), Dest: delhi, Now: now})
	assert.Equal(t, int64(1800), q.Lines[0].GSTRateBps)
	checkInvariants(t, q)

	// ...but a 10% coupon brings the piece to ₹2,430, which is taxed at 5%.
	q = Price(PricingInput{Lines: []model.CartLine{line(270000, 1)}, Coupon: coupon(model.CouponPercent, 10),
		Settings: setting(), Dest: delhi, Now: now})
	require.Empty(t, q.CouponError)
	l := q.Lines[0]
	assert.Equal(t, int64(27000), l.CouponDiscountPaise)
	assert.Equal(t, int64(500), l.GSTRateBps)
	assert.Equal(t, int64(231429), l.TaxableValuePaise) // 243000 / 1.05, rounded
	assert.Equal(t, int64(5785), l.CGSTPaise)
	assert.Equal(t, int64(5786), l.SGSTPaise)
	checkInvariants(t, q)

	// The threshold is per piece and inclusive: ₹2,625 (taxable exactly ₹2,500) is 5%, a paisa more is 18%.
	q = Price(PricingInput{Lines: []model.CartLine{line(262500, 3), line(262501, 1)}, Settings: setting(), Now: now})
	assert.Equal(t, int64(500), q.Lines[0].GSTRateBps)
	assert.Equal(t, int64(1800), q.Lines[1].GSTRateBps)
}

func TestIntraVsInterState(t *testing.T) {
	q := Price(PricingInput{Lines: []model.CartLine{line(104900, 1)}, Settings: setting(), Dest: delhi, Now: now})
	assert.Zero(t, q.IGSTPaise)
	assert.Equal(t, q.GSTPaise, q.CGSTPaise+q.SGSTPaise)
	assert.NotZero(t, q.CGSTPaise)

	q = Price(PricingInput{Lines: []model.CartLine{line(104900, 1)}, Settings: setting(), Dest: mumbai, Now: now})
	assert.Zero(t, q.CGSTPaise+q.SGSTPaise)
	assert.Equal(t, q.GSTPaise, q.IGSTPaise)
	checkInvariants(t, q)

	// Cart page, no address yet: total tax only.
	q = Price(PricingInput{Lines: []model.CartLine{line(104900, 1)}, Settings: setting(), Now: now})
	assert.NotZero(t, q.GSTPaise)
	assert.Zero(t, q.CGSTPaise+q.SGSTPaise+q.IGSTPaise)
	assert.Nil(t, q.Delivery)
	assert.False(t, q.CanPlaceOrder)
}

func TestCouponSplitAddsUp(t *testing.T) {
	lines := []model.CartLine{line(33333, 1), line(33333, 1), line(33334, 1)}
	q := Price(PricingInput{Lines: lines, Coupon: coupon(model.CouponFlat, 10000), Settings: setting(), Dest: mumbai, Now: now})
	require.Empty(t, q.CouponError)
	assert.Equal(t, []int64{3333, 3333, 3334},
		[]int64{q.Lines[0].CouponDiscountPaise, q.Lines[1].CouponDiscountPaise, q.Lines[2].CouponDiscountPaise})
	assert.Equal(t, int64(10000), q.CouponDiscountPaise)
	assert.Equal(t, int64(100000-10000+7900+4900), q.TotalPaise, "₹900 of goods is under ₹999: shipping and COD fee apply")
	checkInvariants(t, q)

	// A flat coupon bigger than the bag only takes the bag to zero.
	q = Price(PricingInput{Lines: []model.CartLine{line(5000, 1)}, Coupon: coupon(model.CouponFlat, 9999999),
		Settings: setting(), Now: now})
	assert.Equal(t, int64(5000), q.CouponDiscountPaise)
	checkInvariants(t, q)
}

func TestCouponRules(t *testing.T) {
	two, maxOff := 2, int64(20000)
	past := now.Add(-time.Minute)
	cases := map[string]struct {
		edit   func(c *model.Coupon, in *PricingInput)
		err    string
		discnt int64
	}{
		"percent with cap": {edit: func(c *model.Coupon, _ *PricingInput) {
			c.Type, c.Value, c.MaxDiscountPaise = model.CouponPercent, 50, &maxOff
		}, discnt: 20000},
		"inactive":       {edit: func(c *model.Coupon, _ *PricingInput) { c.IsActive = false }, err: "no longer active"},
		"not started":    {edit: func(c *model.Coupon, _ *PricingInput) { c.StartsAt = now.Add(time.Hour) }, err: "isn't active yet"},
		"expired":        {edit: func(c *model.Coupon, _ *PricingInput) { c.EndsAt = &past }, err: "expired"},
		"used up":        {edit: func(c *model.Coupon, _ *PricingInput) { c.UsageLimit, c.UsedCount = &two, 2 }, err: "fully redeemed"},
		"per user":       {edit: func(c *model.Coupon, in *PricingInput) { c.PerUserLimit, in.CouponUserUses = &two, 2 }, err: "already used"},
		"first order":    {edit: func(c *model.Coupon, _ *PricingInput) { c.FirstOrderOnly = true }, err: "first order"},
		"min cart":       {edit: func(c *model.Coupon, _ *PricingInput) { c.MinCartPaise = 300000 }, err: "Add ₹1,000 more"},
		"other category": {edit: func(_ *model.Coupon, in *PricingInput) { in.CouponCategories = map[uuid.UUID]bool{sarees: true} }, err: "doesn't apply"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := coupon(model.CouponFlat, 10000)
			in := PricingInput{Lines: []model.CartLine{line(100000, 2)}, Coupon: c, Settings: setting(), Dest: delhi, Now: now}
			tc.edit(c, &in)
			q := Price(in)
			if tc.err != "" {
				assert.Contains(t, q.CouponError, tc.err)
				assert.Zero(t, q.CouponDiscountPaise)
				assert.False(t, q.CanPlaceOrder, "an invalid coupon blocks ordering until removed")
				return
			}
			assert.Empty(t, q.CouponError)
			assert.Equal(t, tc.discnt, q.CouponDiscountPaise)
			assert.True(t, q.CanPlaceOrder)
		})
	}

	// Category coupons only discount matching lines (subcategories are resolved by the caller).
	saree := line(200000, 1)
	saree.CategoryID = sarees
	q := Price(PricingInput{Lines: []model.CartLine{line(100000, 1), saree}, Coupon: coupon(model.CouponPercent, 10),
		CouponCategories: map[uuid.UUID]bool{sarees: true}, Settings: setting(), Now: now})
	assert.Zero(t, q.Lines[0].CouponDiscountPaise)
	assert.Equal(t, int64(20000), q.Lines[1].CouponDiscountPaise)
}

func TestShippingAndCOD(t *testing.T) {
	s := setting()
	q := Price(PricingInput{Lines: []model.CartLine{line(99900, 1)}, Settings: s, Dest: delhi, Now: now})
	assert.Zero(t, q.ShippingFeePaise, "exactly at the threshold ships free")
	q = Price(PricingInput{Lines: []model.CartLine{line(99899, 1)}, Settings: s, Dest: delhi, Now: now})
	assert.Equal(t, s.Fees.ShippingFeePaise, q.ShippingFeePaise)
	assert.Equal(t, int64(1), q.FreeShippingGapPaise)
	assert.Equal(t, int64(99899+7900+4900), q.TotalPaise)
	require.Len(t, q.Charges, 2)
	assert.Equal(t, int64(500), q.Charges[0].GSTRateBps, "fees take the items' rate")
	checkInvariants(t, q)

	noCOD := *delhi
	noCOD.CODAllowed = false
	unserviceable := *delhi
	unserviceable.Serviceable = false
	cases := map[string]struct {
		in     PricingInput
		reason string
	}{
		"pincode":       {PricingInput{Lines: []model.CartLine{line(100000, 1)}, Dest: &noCOD}, "this pincode"},
		"order too big": {PricingInput{Lines: []model.CartLine{line(600000, 2)}, Dest: delhi}, "orders up to ₹10,000"},
		"rto history":   {PricingInput{Lines: []model.CartLine{line(100000, 1)}, Dest: delhi, RTOCount: 2}, "this account"},
		"no delivery":   {PricingInput{Lines: []model.CartLine{line(100000, 1)}, Dest: &unserviceable}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.in.Settings, tc.in.Now = s, now
			q := Price(tc.in)
			assert.False(t, q.Delivery.CODAvailable)
			assert.Zero(t, q.CODFeePaise)
			assert.Contains(t, q.Delivery.CODReason, tc.reason)
			assert.False(t, q.CanPlaceOrder)
			assert.NotEmpty(t, q.Problems)
		})
	}
}

func TestUnavailableLinesAreLeftOut(t *testing.T) {
	gone, short := line(50000, 1), line(70000, 3)
	gone.Available = false
	short.Stock = 2
	q := Price(PricingInput{Lines: []model.CartLine{line(100000, 1), gone, short}, Settings: setting(), Dest: delhi, Now: now})
	assert.Equal(t, "No longer available", q.Lines[1].Problem)
	assert.Equal(t, "Only 2 left", q.Lines[2].Problem)
	assert.Equal(t, int64(100000), q.SubtotalPaise)
	assert.Equal(t, 1, q.ItemCount)
	assert.Len(t, q.Problems, 2)
	assert.False(t, q.CanPlaceOrder)
	checkInvariants(t, q)

	q = Price(PricingInput{Settings: setting(), Dest: delhi, Now: now})
	assert.Contains(t, q.Problems, "Your bag is empty")
	assert.Zero(t, q.TotalPaise)

	unset := setting()
	unset.Store.StateCode = ""
	q = Price(PricingInput{Lines: []model.CartLine{line(100000, 1)}, Settings: unset, Dest: delhi, Now: now})
	assert.False(t, q.CanPlaceOrder, "no GST state configured")
}

func TestFormatRupees(t *testing.T) {
	for paise, want := range map[int64]string{0: "₹0", 149900: "₹1,499", 99: "₹0.99", 1000000: "₹10,000",
		12345678: "₹1,23,456.78", 1234567800: "₹1,23,45,678"} {
		assert.Equal(t, want, formatRupees(paise))
	}
}
