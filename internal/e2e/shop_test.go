package e2e_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type quoteLine struct {
	SKU                 string `json:"sku"`
	Qty                 int    `json:"qty"`
	CouponDiscountPaise int64  `json:"couponDiscountPaise"`
	GSTRateBps          int64  `json:"gstRateBps"`
	Problem             string `json:"problem"`
}

type quote struct {
	Lines               []quoteLine `json:"lines"`
	SubtotalPaise       int64       `json:"subtotalPaise"`
	CouponCode          string      `json:"couponCode"`
	CouponDiscountPaise int64       `json:"couponDiscountPaise"`
	CouponError         string      `json:"couponError"`
	ShippingFeePaise    int64       `json:"shippingFeePaise"`
	CODFeePaise         int64       `json:"codFeePaise"`
	GSTPaise            int64       `json:"gstPaise"`
	CGSTPaise           int64       `json:"cgstPaise"`
	SGSTPaise           int64       `json:"sgstPaise"`
	IGSTPaise           int64       `json:"igstPaise"`
	TotalPaise          int64       `json:"totalPaise"`
	Delivery            *struct {
		Serviceable  bool   `json:"serviceable"`
		CODAvailable bool   `json:"codAvailable"`
		CODReason    string `json:"codReason"`
	} `json:"delivery"`
	Problems      []string `json:"problems"`
	CanPlaceOrder bool     `json:"canPlaceOrder"`
}

// shopFixture: settings for a Delhi warehouse, Women > Sarees, a ₹899 kurta, a ₹2,700 saree
// and a one-left dupatta, plus Delhi (COD) and Mumbai (no COD) pincodes.
type shopFixture struct {
	admin, manager                 string
	women, sarees                  string
	kurtaVar, sareeVar, dupattaVar string
	kurtaProduct                   string
}

var storeSettings = map[string]any{
	"store": map[string]any{"legalName": "Reet Fashions Pvt Ltd", "gstin": "07AAACR1234A1Z5", "stateCode": "07",
		"address": "12 Chandni Chowk, Delhi 110006", "manufacturer": "Reet Fashions Pvt Ltd, Jaipur 302001",
		"customerCarePhone": "+911140000000", "grievanceOfficerName": "Asha Rao", "grievanceOfficerEmail": "grievance@example.com"},
	"fees":    map[string]any{"freeShippingThresholdPaise": 99900, "shippingFeePaise": 7900, "codFeePaise": 4900, "codMaxOrderPaise": 1000000, "codBlockRtoCount": 2},
	"gst":     map[string]any{"slabThresholdPaise": 250000, "lowRateBps": 500, "highRateBps": 1800},
	"returns": map[string]any{"windowDays": 7},
}

func newShop(t *testing.T, a *app) shopFixture {
	t.Helper()
	f := shopFixture{admin: a.staffToken("super_admin"), manager: a.staffToken("store_manager")}
	rec := a.do(call{method: http.MethodPut, path: "/api/v1/admin/settings", token: f.admin, body: storeSettings})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	cat := a.staffToken("catalog_manager")
	rec = a.post("/api/v1/admin/categories", cat, map[string]any{"name": "Women"})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	f.women = decode[map[string]any](t, rec)["id"].(string)
	rec = a.post("/api/v1/admin/categories", cat, map[string]any{"name": "Sarees", "parentId": f.women})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	f.sarees = decode[map[string]any](t, rec)["id"].(string)

	product := func(name, category, sku string, price int64, stock int) (string, string) {
		rec := a.post("/api/v1/admin/products", cat, map[string]any{"name": name, "categoryId": category, "hsnCode": "6204",
			"status": "active", "variants": []map[string]any{{"sku": sku, "size": "M", "color": "Red", "mrpPaise": price, "pricePaise": price, "stock": stock}}})
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		p := decode[adminProduct](t, rec)
		return p.ID, p.Variants[0].ID
	}
	f.kurtaProduct, f.kurtaVar = product("Cotton Kurta", f.women, "KUR-1", 89900, 10)
	_, f.sareeVar = product("Silk Saree", f.sarees, "SAR-1", 270000, 10)
	_, f.dupattaVar = product("Chiffon Dupatta", f.women, "DUP-1", 49900, 1)

	a.exec(`INSERT INTO pincodes (pincode, district, state, gst_state_code, serviceable, cod_allowed) VALUES
		('110001', 'New Delhi', 'Delhi', '07', true, true), ('400001', 'Mumbai', 'Maharashtra', '27', true, false)`)
	return f
}

func (a *app) address(t *testing.T, tok, pincode string) string {
	t.Helper()
	rec := a.post("/api/v1/me/addresses", tok, map[string]any{"name": "Asha", "phone": "9876543210", "line1": "1 Main Road", "pincode": pincode})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	return decode[map[string]any](t, rec)["id"].(string)
}

func (a *app) quote(t *testing.T, tok, addressID, code string) quote {
	t.Helper()
	rec := a.post("/api/v1/checkout/quote", tok, map[string]any{"addressId": addressID, "couponCode": code})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return decode[quote](t, rec)
}

func TestSettingsAndStoreInfo(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)

	bad := map[string]any{"store": map[string]any{"gstin": "07AAACR1234A1Z5", "stateCode": "27"},
		"gst": map[string]any{"slabThresholdPaise": 250000, "lowRateBps": 500, "highRateBps": 1800}}
	rec := a.do(call{method: http.MethodPut, path: "/api/v1/admin/settings", token: f.admin, body: bad})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "STATE_MISMATCH", decode[errBody](t, rec).Code)
	rec = a.do(call{method: http.MethodPut, path: "/api/v1/admin/settings", token: f.manager, body: storeSettings})
	assert.Equal(t, http.StatusForbidden, rec.Code, "only super admins change settings")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/store-info"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"grievanceOfficerName":"Asha Rao"`)
	assert.NotContains(t, rec.Body.String(), "codFeePaise", "fees and GST config stay private")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/products/cotton-kurta"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"manufacturer":"Reet Fashions Pvt Ltd, Jaipur 302001"`)
	assert.Contains(t, rec.Body.String(), `"returnWindowDays":7`)
}

func TestCartAndWishlist(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)

	// Guest bag priced before login; unknown variants are dropped.
	rec := a.post("/api/v1/cart/preview", "", map[string]any{"items": []map[string]any{
		{"variantId": f.kurtaVar, "qty": 2}, {"variantId": "8f5a243f-b482-4753-94e4-6ff08954be97", "qty": 1}}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	preview := decode[quote](t, rec)
	require.Len(t, preview.Lines, 1)
	assert.Equal(t, int64(179800), preview.SubtotalPaise)
	assert.Nil(t, preview.Delivery)

	login, _ := a.login(randomPhone())
	tok := login.AccessToken
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/cart"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	put := func(body map[string]any) quote {
		t.Helper()
		rec := a.do(call{method: http.MethodPatch, path: "/api/v1/cart/items", token: tok, body: body})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return decode[quote](t, rec)
	}
	q := put(map[string]any{"items": []map[string]any{{"variantId": f.kurtaVar, "qty": 3}}})
	assert.Equal(t, 3, q.Lines[0].Qty)
	// Merging the guest bag keeps the larger quantity and adds new lines.
	q = put(map[string]any{"merge": true, "items": []map[string]any{{"variantId": f.kurtaVar, "qty": 2}, {"variantId": f.dupattaVar, "qty": 1}}})
	require.Len(t, q.Lines, 2)
	assert.Equal(t, 3, q.Lines[0].Qty)
	assert.Equal(t, int64(89900*3+49900), q.SubtotalPaise)
	assert.Zero(t, q.ShippingFeePaise, "over ₹999")

	q = put(map[string]any{"items": []map[string]any{{"variantId": f.kurtaVar, "qty": 0}}})
	require.Len(t, q.Lines, 1)
	assert.Equal(t, int64(7900), q.ShippingFeePaise, "₹499 is under the free-shipping line")

	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/cart/items", token: tok, body: map[string]any{
		"items": []map[string]any{{"variantId": f.kurtaVar, "qty": 11}}}})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/cart/items", token: tok, body: map[string]any{
		"items": []map[string]any{{"variantId": "8f5a243f-b482-4753-94e4-6ff08954be97", "qty": 1}}}})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "unknown variant")

	rec = a.do(call{method: http.MethodDelete, path: "/api/v1/cart/items/" + f.dupattaVar, token: tok})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, decode[quote](t, rec).Lines)

	// Wishlist.
	for range 2 {
		rec = a.post("/api/v1/wishlist", tok, map[string]any{"productId": f.kurtaProduct})
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	}
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/wishlist", token: tok})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []string{"Cotton Kurta"}, names(decode[cardPage](t, rec)))
	rec = a.do(call{method: http.MethodDelete, path: "/api/v1/wishlist/" + f.kurtaProduct, token: tok})
	require.Equal(t, http.StatusNoContent, rec.Code)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/wishlist", token: tok})
	assert.Empty(t, decode[cardPage](t, rec).Data)
}

func TestCheckoutQuote(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)

	// Coupons: codes are case-insensitive; unlisted ones work but aren't advertised.
	rec := a.post("/api/v1/admin/coupons", f.manager, map[string]any{"code": "festive10", "type": "percent", "value": 10, "isListed": true})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, "FESTIVE10", decode[map[string]any](t, rec)["code"])
	rec = a.post("/api/v1/admin/coupons", f.manager, map[string]any{"code": "FESTIVE10", "type": "flat", "value": 100})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "duplicate code")
	rec = a.post("/api/v1/admin/coupons", f.manager, map[string]any{"code": "SAREE20", "type": "percent", "value": 20, "categoryId": f.women})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	rec = a.post("/api/v1/admin/coupons", f.manager, map[string]any{"code": "HALF", "type": "percent", "value": 95})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "percent coupons cap at 90")
	rec = a.post("/api/v1/admin/coupons", a.staffToken("order_ops"), map[string]any{"code": "OPS", "type": "flat", "value": 100})
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/coupons/available"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "FESTIVE10")
	assert.NotContains(t, rec.Body.String(), "SAREE20")

	login, _ := a.login(randomPhone())
	tok := login.AccessToken
	delhi, mumbai := a.address(t, tok, "110001"), a.address(t, tok, "400001")
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/cart/items", token: tok, body: map[string]any{"items": []map[string]any{
		{"variantId": f.kurtaVar, "qty": 1}, {"variantId": f.sareeVar, "qty": 1}}}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Same state as the warehouse: CGST + SGST. 10% off takes the ₹2,700 saree into the 5% slab.
	q := a.quote(t, tok, delhi, "festive10")
	require.Empty(t, q.CouponError)
	assert.Equal(t, int64(35990), q.CouponDiscountPaise)
	assert.Equal(t, int64(500), q.Lines[1].GSTRateBps)
	assert.Equal(t, q.GSTPaise, q.CGSTPaise+q.SGSTPaise)
	assert.Zero(t, q.IGSTPaise)
	assert.True(t, q.Delivery.CODAvailable)
	assert.Equal(t, int64(4900), q.CODFeePaise)
	assert.Equal(t, int64(359900-35990+4900), q.TotalPaise)
	assert.True(t, q.CanPlaceOrder, q.Problems)

	// Without the coupon the saree is above the slab.
	q = a.quote(t, tok, delhi, "")
	assert.Equal(t, int64(1800), q.Lines[1].GSTRateBps)

	// Category coupon on the parent category covers the saree in its subcategory... and the kurta in Women itself.
	q = a.quote(t, tok, delhi, "SAREE20")
	assert.Equal(t, int64(71980), q.CouponDiscountPaise)

	// Mumbai: other state (IGST) and no COD, so the order can't be placed.
	q = a.quote(t, tok, mumbai, "")
	assert.Equal(t, q.GSTPaise, q.IGSTPaise)
	assert.False(t, q.Delivery.CODAvailable)
	assert.Contains(t, q.Delivery.CODReason, "pincode")
	assert.False(t, q.CanPlaceOrder)

	q = a.quote(t, tok, delhi, "NOPE")
	assert.Equal(t, "This coupon code isn't valid", q.CouponError)
	assert.False(t, q.CanPlaceOrder)

	// Asking for more than is in stock blocks ordering with a clear reason.
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/cart/items", token: tok, body: map[string]any{"items": []map[string]any{
		{"variantId": f.dupattaVar, "qty": 2}}}})
	require.Equal(t, http.StatusOK, rec.Code)
	q = a.quote(t, tok, delhi, "")
	assert.Equal(t, "Only 1 left", q.Lines[2].Problem)
	assert.False(t, q.CanPlaceOrder)

	// Someone else's address.
	other, _ := a.login(randomPhone())
	rec = a.post("/api/v1/checkout/quote", other.AccessToken, map[string]any{"addressId": delhi})
	assert.Equal(t, http.StatusNotFound, rec.Code)
}
