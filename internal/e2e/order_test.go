package e2e_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type orderBody struct {
	ID                  string  `json:"id"`
	OrderNumber         string  `json:"orderNumber"`
	Status              string  `json:"status"`
	PaymentStatus       string  `json:"paymentStatus"`
	Source              string  `json:"source"`
	TotalPaise          int64   `json:"totalPaise"`
	CouponCode          *string `json:"couponCode"`
	CouponDiscountPaise int64   `json:"couponDiscountPaise"`
	AdminNotes          *string `json:"adminNotes"`
	CanCancel           bool    `json:"canCancel"`
	PaymentMethod       string  `json:"paymentMethod"`
	ReturnUntil         *string `json:"returnUntil"`
	Items               []struct {
		ID            string `json:"id"`
		SKU           string `json:"sku"`
		Qty           int    `json:"qty"`
		TotalPaise    int64  `json:"totalPaise"`
		ReturnableQty int    `json:"returnableQty"`
	} `json:"items"`
	Events []struct {
		ToStatus string  `json:"toStatus"`
		Note     *string `json:"note"`
	} `json:"events"`
	Invoice *struct {
		Number string `json:"number"`
	} `json:"invoice"`
	Customer *struct {
		Phone    string `json:"phone"`
		RTOCount int    `json:"rtoCount"`
	} `json:"customer"`
}

type orderPage struct {
	Data []struct {
		ID          string `json:"id"`
		OrderNumber string `json:"orderNumber"`
		Flagged     bool   `json:"flagged"`
	} `json:"data"`
	Total int `json:"total"`
}

func (a *app) fillCart(t *testing.T, tok string, items ...any) {
	t.Helper()
	var lines []map[string]any
	for i := 0; i < len(items); i += 2 {
		lines = append(lines, map[string]any{"variantId": items[i], "qty": items[i+1]})
	}
	rec := a.do(call{method: http.MethodPatch, path: "/api/v1/cart/items", token: tok, body: map[string]any{"items": lines}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func (a *app) placeOrder(tok, addressID, coupon, key string) *httptest.ResponseRecorder {
	return a.order("/api/v1/orders", tok, key, map[string]any{"addressId": addressID, "couponCode": coupon})
}

// order POSTs an order with the Idempotency-Key header.
func (a *app) order(path, tok, key string, body any) *httptest.ResponseRecorder {
	return a.do(call{method: http.MethodPost, path: path, token: tok, body: body, headers: map[string]string{"Idempotency-Key": key}})
}

func (a *app) move(t *testing.T, tok, id, to string, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{"to": to}
	for k, v := range extra {
		body[k] = v
	}
	return a.post("/api/v1/admin/orders/"+id+"/transition", tok, body)
}

func (a *app) intOf(sql string, args ...any) int {
	a.t.Helper()
	var n int
	require.NoError(a.t, a.srv.DB.Pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func (a *app) stock(variantID string) int {
	return a.intOf(`SELECT stock FROM product_variants WHERE id = $1`, variantID)
}

func (a *app) noticeStatuses() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, n := range a.notices {
		out = append(out, n.Status)
	}
	return out
}

var shipped = map[string]any{"courierName": "Delhivery", "awb": "DL123456789", "trackingUrl": "https://www.delhivery.com/track/DL123456789"}

func TestOrderLifecycle(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")

	login, _ := a.login(randomPhone())
	tok := login.AccessToken
	delhi := a.address(t, tok, "110001")
	a.fillCart(t, tok, f.kurtaVar, 2)
	q := a.quote(t, tok, delhi, "")

	rec := a.order("/api/v1/orders", tok, "checkout-1", map[string]any{"addressId": delhi, "expectedTotalPaise": q.TotalPaise - 100})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "PRICE_CHANGED", decode[errBody](t, rec).Code)
	assert.Equal(t, 10, a.stock(f.kurtaVar), "a refused order takes no stock")

	rec = a.order("/api/v1/orders", tok, "checkout-1", map[string]any{"addressId": delhi, "expectedTotalPaise": q.TotalPaise})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	o := decode[orderBody](t, rec)
	assert.Regexp(t, `^RT\d{6}$`, o.OrderNumber)
	assert.Equal(t, "placed", o.Status)
	assert.Equal(t, "pending", o.PaymentStatus)
	assert.Equal(t, q.TotalPaise, o.TotalPaise)
	assert.True(t, o.CanCancel)
	assert.Equal(t, 8, a.stock(f.kurtaVar))
	assert.Equal(t, []string{"received"}, a.noticeStatuses())

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/cart", token: tok})
	assert.Empty(t, decode[quote](t, rec).Lines, "placing the order empties the bag")

	// Double submit: same key, same order, stock taken once.
	rec = a.placeOrder(tok, delhi, "", "checkout-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, o.ID, decode[orderBody](t, rec).ID)
	assert.Equal(t, 8, a.stock(f.kurtaVar))

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders", token: tok})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 1, decode[orderPage](t, rec).Total)
	other, _ := a.login(randomPhone())
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders/" + o.ID, token: other.AccessToken})
	assert.Equal(t, http.StatusNotFound, rec.Code, "orders are private to their customer")
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders/" + o.ID + "/invoice", token: tok})
	assert.Equal(t, http.StatusNotFound, rec.Code, "no invoice before packing")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/orders/cod-queue", token: ops})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, o.OrderNumber, decode[orderPage](t, rec).Data[0].OrderNumber)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/orders", token: a.staffToken("catalog_manager")})
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = a.move(t, ops, o.ID, "shipped", shipped)
	assert.Equal(t, http.StatusConflict, rec.Code, "can't skip confirmation and packing")
	require.Equal(t, http.StatusOK, a.move(t, ops, o.ID, "confirmed", map[string]any{"note": "Called, customer confirmed"}).Code)
	rec = a.move(t, ops, o.ID, "packed", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	o = decode[orderBody](t, rec)
	require.NotNil(t, o.Invoice)
	assert.Regexp(t, `^RT/\d{2}-\d{2}/000001$`, o.Invoice.Number)

	rec = a.post("/api/v1/orders/"+o.ID+"/cancel", tok, nil)
	assert.Equal(t, http.StatusConflict, rec.Code, "customers can't cancel once packed")
	rec = a.move(t, ops, o.ID, "shipped", map[string]any{"courierName": "Delhivery"})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "AWB is required to ship")
	require.Equal(t, http.StatusOK, a.move(t, ops, o.ID, "shipped", shipped).Code)
	rec = a.move(t, ops, o.ID, "delivered", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	o = decode[orderBody](t, rec)
	assert.Equal(t, "paid", o.PaymentStatus, "COD is collected on delivery")
	assert.Equal(t, 2, a.intOf(`SELECT sold_count FROM products WHERE id = $1`, f.kurtaProduct))
	assert.Equal(t, []string{"received", "confirmed", "shipped", "delivered"}, a.noticeStatuses())

	// Customer view: timeline without staff notes.
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/admin/orders/" + o.ID + "/notes", token: ops, body: map[string]any{"notes": "Prefers evening delivery"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders/" + o.ID, token: tok})
	mine := decode[orderBody](t, rec)
	assert.Len(t, mine.Events, 5)
	assert.Nil(t, mine.AdminNotes)
	assert.Nil(t, mine.Events[1].Note)
	assert.NotContains(t, rec.Body.String(), "Called, customer confirmed")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders/" + o.ID + "/invoice", token: tok})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	html := rec.Body.String()
	for _, want := range []string{"Tax Invoice", o.Invoice.Number, "07AAACR1234A1Z5", "Delhi (07)", "CGST", "6204", "₹1,798"} {
		assert.Contains(t, html, want)
	}
	assert.NotContains(t, html, "IGST", "Delhi to Delhi is intra-state")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/orders/print?ids=" + o.ID, token: ops})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "Packing slip")
	assert.Contains(t, rec.Body.String(), "DL123456789")

	// A second order gets the next invoice number.
	a.fillCart(t, tok, f.kurtaVar, 1)
	rec = a.placeOrder(tok, delhi, "", "checkout-2")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	id2 := decode[orderBody](t, rec).ID
	require.Equal(t, http.StatusOK, a.move(t, ops, id2, "confirmed", nil).Code)
	rec = a.move(t, ops, id2, "packed", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Regexp(t, `^RT/\d{2}-\d{2}/000002$`, decode[orderBody](t, rec).Invoice.Number)
}

func TestOrderCancelRTOAndCoupons(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")
	rec := a.post("/api/v1/admin/coupons", f.manager, map[string]any{"code": "ONCE100", "type": "flat", "value": 10000, "usageLimit": 1})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	l1, _ := a.login(randomPhone())
	l2, _ := a.login(randomPhone())
	u1, u2 := l1.AccessToken, l2.AccessToken
	addr1, addr2 := a.address(t, u1, "110001"), a.address(t, u2, "400001")
	a.fillCart(t, u1, f.kurtaVar, 1, f.sareeVar, 1)
	a.fillCart(t, u2, f.kurtaVar, 1)

	rec = a.placeOrder(u1, addr1, "once100", "key-u1-0001")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	o := decode[orderBody](t, rec)
	assert.Equal(t, int64(10000), o.CouponDiscountPaise)
	assert.Equal(t, 9, a.stock(f.kurtaVar))
	assert.Equal(t, 9, a.stock(f.sareeVar))

	assert.NotEmpty(t, a.quote(t, u2, addr2, "ONCE100").CouponError, "the only use is taken")
	rec = a.placeOrder(u2, addr2, "ONCE100", "key-u2-0001")
	require.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "CHECKOUT_BLOCKED", decode[errBody](t, rec).Code)

	// Customer cancels: stock and the coupon use come back.
	rec = a.post("/api/v1/orders/"+o.ID+"/cancel", u1, map[string]any{"reason": "Ordered by mistake"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "cancelled", decode[orderBody](t, rec).Status)
	assert.Equal(t, 10, a.stock(f.kurtaVar))
	assert.Equal(t, 10, a.stock(f.sareeVar))
	assert.Equal(t, http.StatusConflict, a.post("/api/v1/orders/"+o.ID+"/cancel", u1, nil).Code, "already cancelled")
	assert.Empty(t, a.quote(t, u2, addr2, "ONCE100").CouponError)

	// Mumbai has no COD, so u2's order is refused outright.
	rec = a.placeOrder(u2, addr2, "", "key-u2-0002")
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	// RTO: the parcel comes back, the customer is flagged and stock returns once received.
	a.fillCart(t, u1, f.kurtaVar, 3)
	rec = a.placeOrder(u1, addr1, "", "key-u1-0002")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	id := decode[orderBody](t, rec).ID
	for _, to := range []string{"confirmed", "packed"} {
		require.Equal(t, http.StatusOK, a.move(t, ops, id, to, nil).Code)
	}
	require.Equal(t, http.StatusOK, a.move(t, ops, id, "shipped", shipped).Code)
	require.Equal(t, http.StatusOK, a.move(t, ops, id, "rto", map[string]any{"note": "Customer refused"}).Code)
	assert.Equal(t, 7, a.stock(f.kurtaVar), "stock returns only when the parcel is back")
	rec = a.move(t, ops, id, "rto_received", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, decode[orderBody](t, rec).Customer.RTOCount)
	assert.Equal(t, 10, a.stock(f.kurtaVar))

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/orders?flagged=true", token: ops})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	page := decode[orderPage](t, rec)
	assert.Equal(t, 2, page.Total, "both of u1's orders are flagged")
	assert.True(t, page.Data[0].Flagged)

	// Staff may cancel a packed order, with a reason.
	a.fillCart(t, u1, f.sareeVar, 1)
	rec = a.placeOrder(u1, addr1, "", "key-u1-0003")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	id = decode[orderBody](t, rec).ID
	for _, to := range []string{"confirmed", "packed"} {
		require.Equal(t, http.StatusOK, a.move(t, ops, id, to, nil).Code)
	}
	assert.Equal(t, http.StatusBadRequest, a.move(t, ops, id, "cancelled", nil).Code)
	require.Equal(t, http.StatusOK, a.move(t, ops, id, "cancelled", map[string]any{"cancelReason": "Damaged in packing"}).Code)
	assert.Equal(t, 10, a.stock(f.sareeVar))
}

func TestLastUnitGoesToExactlyOneOrder(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a) // one dupatta left

	const shoppers = 6
	toks, addrs := make([]string, shoppers), make([]string, shoppers)
	for i := range toks {
		l, _ := a.login(randomPhone())
		toks[i] = l.AccessToken
		addrs[i] = a.address(t, toks[i], "110001")
		a.fillCart(t, toks[i], f.dupattaVar, 1)
	}

	codes := make([]int, shoppers)
	var wg sync.WaitGroup
	for i := range toks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = a.placeOrder(toks[i], addrs[i], "", "last-unit").Code
		}(i)
	}
	wg.Wait()

	won := 0
	for _, c := range codes {
		if c == http.StatusCreated {
			won++
		} else {
			assert.Equal(t, http.StatusConflict, c)
		}
	}
	assert.Equal(t, 1, won, "codes: %v", codes)
	assert.Equal(t, 0, a.stock(f.dupattaVar))

	// One shopper tapping twice at once still gets one order.
	l, _ := a.login(randomPhone())
	addr := a.address(t, l.AccessToken, "110001")
	a.fillCart(t, l.AccessToken, f.kurtaVar, 1)
	recs := make([]*httptest.ResponseRecorder, 2)
	for i := range recs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			recs[i] = a.placeOrder(l.AccessToken, addr, "", "double-tap")
		}(i)
	}
	wg.Wait()
	ids := make([]string, 2)
	for i, rec := range recs {
		if rec.Code == http.StatusCreated {
			ids[i] = decode[orderBody](t, rec).ID // decode may stop the test: only on the test goroutine
		}
	}
	assert.NotEmpty(t, ids[0])
	assert.Equal(t, ids[0], ids[1])
	assert.Equal(t, 9, a.stock(f.kurtaVar))
}

func TestPhoneOrder(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")
	phone := randomPhone()
	a.exec(`INSERT INTO pincodes (pincode, district, state, gst_state_code, serviceable, cod_allowed)
		VALUES ('560001', 'Bengaluru', 'Karnataka', '29', true, true)`)

	body := map[string]any{"phone": phone, "name": "Meena", "source": "whatsapp",
		"address": map[string]any{"name": "Meena", "phone": phone, "line1": "4 MG Road", "pincode": "560001"},
		"items":   []map[string]any{{"variantId": f.sareeVar, "qty": 1}}}
	rec := a.order("/api/v1/admin/orders", ops, "wa-order-0001", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	o := decode[orderBody](t, rec)
	assert.Equal(t, "whatsapp", o.Source)
	assert.Equal(t, phone, o.Customer.Phone)
	assert.Equal(t, 9, a.stock(f.sareeVar))

	rec = a.order("/api/v1/admin/orders", ops, "wa-order-0001", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, o.ID, decode[orderBody](t, rec).ID, "retrying the same request doesn't book twice")
	rec = a.post("/api/v1/admin/orders", ops, body)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "the Idempotency-Key header is required")
	assert.Contains(t, rec.Body.String(), "Idempotency-Key")
	assert.Equal(t, 1, a.intOf(`SELECT count(*) FROM addresses a JOIN users u ON u.id = a.user_id WHERE u.phone = $1`, phone))

	// Delhi to Karnataka is inter-state: IGST only.
	for _, to := range []string{"confirmed", "packed"} {
		require.Equal(t, http.StatusOK, a.move(t, ops, o.ID, to, nil).Code)
	}
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/orders/print?ids=" + o.ID, token: ops})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	html := rec.Body.String()
	assert.Contains(t, html, "Karnataka (29)")
	assert.Contains(t, html, "IGST")
	assert.NotContains(t, html, "CGST")
	assert.Contains(t, html, "Collect cash: ₹2,749")

	// The customer still owes consent on their first own login.
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone}})
	require.Equal(t, http.StatusOK, rec.Code)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{"phone": phone, "code": a.lastOTP(phone)}})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "CONSENT_REQUIRED", decode[errBody](t, rec).Code)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{"phone": phone, "code": a.lastOTP(phone), "consent": true}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	tok := decode[loginBody](t, rec).AccessToken
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders", token: tok})
	assert.Equal(t, o.OrderNumber, decode[orderPage](t, rec).Data[0].OrderNumber)
}
