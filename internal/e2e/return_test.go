package e2e_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type returnBody struct {
	ID                 string  `json:"id"`
	ReturnNumber       string  `json:"returnNumber"`
	Type               string  `json:"type"`
	Status             string  `json:"status"`
	RefundAmountPaise  int64   `json:"refundAmountPaise"`
	RefundUPIID        *string `json:"refundUpiId"`
	RefundUTR          *string `json:"refundUtr"`
	RejectionReason    *string `json:"rejectionReason"`
	ReplacementOrderID *string `json:"replacementOrderId"`
	Items              []struct {
		SKU          string  `json:"sku"`
		Qty          int     `json:"qty"`
		ExchangeSize *string `json:"exchangeSize"`
	} `json:"items"`
	Events []struct {
		ToStatus string  `json:"toStatus"`
		Note     *string `json:"note"`
	} `json:"events"`
	CreditNote *struct {
		Number string `json:"number"`
	} `json:"creditNote"`
}

// deliver walks an order from placed to delivered.
func (a *app) deliver(t *testing.T, ops, id string) {
	t.Helper()
	for _, to := range []string{"confirmed", "packed", "shipped", "delivered"} {
		var extra map[string]any
		if to == "shipped" {
			extra = shipped
		}
		rec := a.move(t, ops, id, to, extra)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
}

func (a *app) getOrder(t *testing.T, tok, id string) orderBody {
	t.Helper()
	rec := a.do(call{method: http.MethodGet, path: "/api/v1/orders/" + id, token: tok})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return decode[orderBody](t, rec)
}

func (a *app) moveReturn(t *testing.T, ops, id, to string, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{"to": to}
	for k, v := range extra {
		body[k] = v
	}
	return a.post("/api/v1/admin/returns/"+id+"/transition", ops, body)
}

// passQC takes a requested return through approval and quality check (customer sent it back).
func (a *app) passQC(t *testing.T, ops, id string) returnBody {
	t.Helper()
	var rec *httptest.ResponseRecorder
	for _, to := range []string{"approved", "received", "qc_passed"} {
		rec = a.moveReturn(t, ops, id, to, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
	return decode[returnBody](t, rec)
}

func TestReturnRefundAndCreditNote(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")
	login, _ := a.login(randomPhone())
	tok := login.AccessToken
	delhi := a.address(t, tok, "110001")
	a.fillCart(t, tok, f.kurtaVar, 3)
	rec := a.placeOrder(tok, delhi, "", "return-order-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	o := decode[orderBody](t, rec)
	path := "/api/v1/orders/" + o.ID + "/returns"
	ask := func(qty int, upi any) map[string]any {
		return map[string]any{"type": "return", "reason": "size_too_large", "refundUpiId": upi,
			"items": []map[string]any{{"orderItemId": o.Items[0].ID, "qty": qty}}}
	}

	assert.Nil(t, a.getOrder(t, tok, o.ID).ReturnUntil, "not delivered yet")
	rec = a.post(path, tok, ask(1, "asha@okhdfc"))
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "RETURN_CLOSED", decode[errBody](t, rec).Code)

	a.deliver(t, ops, o.ID)
	o = a.getOrder(t, tok, o.ID)
	require.NotNil(t, o.ReturnUntil)
	line := o.Items[0]
	assert.Equal(t, 3, line.ReturnableQty)
	assert.Equal(t, 7, a.stock(f.kurtaVar))

	rec = a.post(path, tok, ask(2, nil))
	assert.Equal(t, "REFUND_UPI", decode[errBody](t, rec).Code, "returns need a UPI ID for the refund")
	rec = a.post(path, tok, ask(4, "asha@okhdfc"))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "RETURN_INVALID", decode[errBody](t, rec).Code)

	rec = a.post(path, tok, ask(2, " Asha.R@OKHDFC "))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	r := decode[returnBody](t, rec)
	assert.Regexp(t, `^RET\d{6}$`, r.ReturnNumber)
	assert.Equal(t, "requested", r.Status)
	assert.Equal(t, "asha.r@okhdfc", *r.RefundUPIID)
	assert.Equal(t, line.TotalPaise*2/3, r.RefundAmountPaise, "two of three pieces, fees not refunded")

	rec = a.post(path, tok, ask(1, "asha@okhdfc"))
	assert.Equal(t, "RETURN_OPEN", decode[errBody](t, rec).Code, "one request under review at a time")
	stranger, _ := a.login(randomPhone())
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/returns/" + r.ID, token: stranger.AccessToken})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, 1, a.getOrder(t, tok, o.ID).Items[0].ReturnableQty)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/returns?status=requested&q=" + r.ReturnNumber, token: ops})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, decode[orderPage](t, rec).Total)

	rec = a.moveReturn(t, ops, r.ID, "rejected", nil)
	assert.Equal(t, "REJECTION_REASON", decode[errBody](t, rec).Code)
	rec = a.moveReturn(t, ops, r.ID, "approved", map[string]any{"note": "Called the customer"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.moveReturn(t, ops, r.ID, "pickup_scheduled", nil)
	assert.Equal(t, "PICKUP_DETAILS", decode[errBody](t, rec).Code)
	rec = a.moveReturn(t, ops, r.ID, "pickup_scheduled", map[string]any{"reverseCourier": "Delhivery", "reverseAwb": "RV123456"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	refund := "/api/v1/admin/returns/" + r.ID + "/refund"
	rec = a.post(refund, ops, map[string]any{"utr": "412345678901"})
	assert.Equal(t, "REFUND_NOT_READY", decode[errBody](t, rec).Code)
	rec = a.moveReturn(t, ops, r.ID, "received", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.moveReturn(t, ops, r.ID, "qc_passed", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 9, a.stock(f.kurtaVar), "passed pieces go back on sale")

	creditNote := "/api/v1/returns/" + r.ID + "/credit-note"
	rec = a.do(call{method: http.MethodGet, path: creditNote, token: tok})
	assert.Equal(t, http.StatusNotFound, rec.Code, "no credit note before the refund")
	rec = a.post(refund, ops, map[string]any{"utr": "412345678901"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	r = decode[returnBody](t, rec)
	assert.Equal(t, "refunded", r.Status)
	require.NotNil(t, r.CreditNote)
	assert.Regexp(t, `^CN/\d{2}-\d{2}/\d{6}$`, r.CreditNote.Number)
	assert.Equal(t, "paid", a.getOrder(t, tok, o.ID).PaymentStatus, "one piece is still with the customer")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/returns/" + r.ID, token: tok})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	mine := decode[returnBody](t, rec)
	require.Len(t, mine.Events, 6)
	for _, e := range mine.Events {
		assert.Nil(t, e.Note, "staff notes stay hidden")
	}
	rec = a.do(call{method: http.MethodGet, path: creditNote, token: tok})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	html := rec.Body.String()
	assert.Contains(t, html, "Credit Note")
	assert.Contains(t, html, r.CreditNote.Number)
	assert.Contains(t, html, o.Invoice.Number, "names the invoice it reverses")
	assert.Contains(t, html, "asha.r@okhdfc")

	// The last piece: the two shares add up to the line exactly, and the order is now refunded.
	rec = a.post(path, tok, ask(1, "asha@okhdfc"))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	r2 := decode[returnBody](t, rec)
	assert.Equal(t, line.TotalPaise, r.RefundAmountPaise+r2.RefundAmountPaise)
	a.passQC(t, ops, r2.ID)
	rec = a.post("/api/v1/admin/returns/"+r2.ID+"/refund", ops, map[string]any{"utr": "412345678902"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	o = a.getOrder(t, tok, o.ID)
	assert.Equal(t, "refunded", o.PaymentStatus)
	assert.Equal(t, 0, o.Items[0].ReturnableQty)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/returns", token: tok})
	assert.Equal(t, 2, decode[orderPage](t, rec).Total)
	assert.Subset(t, a.noticeStatuses(), []string{"being reviewed for return", "approved for return",
		"scheduled for return pickup", "back at our warehouse", "approved for refund", "refunded"})
}

func TestExchangeAndSoldOutFallback(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")
	cat := a.staffToken("catalog_manager")
	rec := a.post("/api/v1/admin/products", cat, map[string]any{"name": "Anarkali Suit", "categoryId": f.women,
		"hsnCode": "6204", "status": "active", "variants": []map[string]any{
			{"sku": "ANK-S", "size": "S", "color": "Blue", "mrpPaise": 149900, "pricePaise": 149900, "stock": 5},
			{"sku": "ANK-M", "size": "M", "color": "Blue", "mrpPaise": 149900, "pricePaise": 149900, "stock": 1}}})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	vars := map[string]string{}
	for _, v := range decode[adminProduct](t, rec).Variants {
		vars[v.SKU] = v.ID
	}
	rec = a.post("/api/v1/admin/products", cat, map[string]any{"name": "Silver Earrings", "categoryId": f.women,
		"hsnCode": "7113", "status": "active", "isReturnable": false, "variants": []map[string]any{
			{"sku": "EAR-1", "size": "Free", "color": "Silver", "mrpPaise": 59900, "pricePaise": 59900, "stock": 5}}})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	earrings := decode[adminProduct](t, rec).Variants[0].ID

	login, _ := a.login(randomPhone())
	tok := login.AccessToken
	a.fillCart(t, tok, vars["ANK-S"], 1, earrings, 1)
	rec = a.placeOrder(tok, a.address(t, tok, "110001"), "", "exchange-order-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	orderID := decode[orderBody](t, rec).ID
	a.deliver(t, ops, orderID)
	items := map[string]string{}
	for _, it := range a.getOrder(t, tok, orderID).Items {
		items[it.SKU] = it.ID
	}
	path := "/api/v1/orders/" + orderID + "/returns"
	exchange := func(itemID string, variant any) map[string]any {
		return map[string]any{"type": "exchange", "reason": "size_too_small",
			"items": []map[string]any{{"orderItemId": itemID, "qty": 1, "exchangeVariantId": variant}}}
	}
	for name, body := range map[string]map[string]any{
		"not returnable":    exchange(items["EAR-1"], vars["ANK-M"]),
		"no size picked":    exchange(items["ANK-S"], nil),
		"another product":   exchange(items["ANK-S"], f.kurtaVar),
		"same size":         exchange(items["ANK-S"], vars["ANK-S"]),
		"refund + new size": {"type": "return", "reason": "quality", "refundUpiId": "asha@ybl", "items": []map[string]any{{"orderItemId": items["ANK-S"], "qty": 1, "exchangeVariantId": vars["ANK-M"]}}},
	} {
		rec = a.post(path, tok, body)
		assert.Equal(t, "RETURN_INVALID", decode[errBody](t, rec).Code, name)
	}

	rec = a.post(path, tok, exchange(items["ANK-S"], vars["ANK-M"]))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	r := decode[returnBody](t, rec)
	assert.Equal(t, "M", *r.Items[0].ExchangeSize)
	r = a.passQC(t, ops, r.ID)
	assert.Equal(t, "exchanged", r.Status)
	require.NotNil(t, r.ReplacementOrderID)
	assert.Equal(t, 5, a.stock(vars["ANK-S"]), "the returned S is back on sale")
	assert.Equal(t, 0, a.stock(vars["ANK-M"]), "the M went to the replacement")

	rep := a.getOrder(t, tok, *r.ReplacementOrderID)
	assert.Equal(t, "confirmed", rep.Status, "nothing to collect, so no COD call")
	assert.Equal(t, "exchange", rep.PaymentMethod)
	assert.Zero(t, rep.TotalPaise)
	assert.Equal(t, "ANK-M", rep.Items[0].SKU)
	rec = a.move(t, ops, rep.ID, "packed", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Nil(t, decode[orderBody](t, rec).Invoice, "the original invoice covers the swap")
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders/" + rep.ID + "/invoice", token: tok})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/orders/print?ids=" + rep.ID, token: ops})
	assert.Contains(t, rec.Body.String(), "Exchange: do not collect cash")
	for _, to := range []string{"shipped", "delivered"} {
		rec = a.move(t, ops, rep.ID, to, shipped)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
	rec = a.post("/api/v1/orders/"+rep.ID+"/returns", tok, exchange(rep.Items[0].ID, vars["ANK-S"]))
	assert.Equal(t, "RETURN_CLOSED", decode[errBody](t, rec).Code, "no exchanging an exchange")

	// The new size sells out before quality check: refunded instead.
	login2, _ := a.login(randomPhone())
	tok2 := login2.AccessToken
	a.fillCart(t, tok2, vars["ANK-S"], 1)
	rec = a.placeOrder(tok2, a.address(t, tok2, "110001"), "", "exchange-order-2")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	o2 := decode[orderBody](t, rec)
	a.deliver(t, ops, o2.ID)
	a.exec(`UPDATE product_variants SET stock = 1 WHERE id = $1`, vars["ANK-M"])
	rec = a.post("/api/v1/orders/"+o2.ID+"/returns", tok2, exchange(o2.Items[0].ID, vars["ANK-M"]))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	r2 := decode[returnBody](t, rec)
	a.exec(`UPDATE product_variants SET stock = 0 WHERE id = $1`, vars["ANK-M"])
	r2 = a.passQC(t, ops, r2.ID)
	assert.Equal(t, "qc_passed", r2.Status)
	assert.Nil(t, r2.ReplacementOrderID)
	assert.Contains(t, a.noticeStatuses(), "approved for refund")
	refund := "/api/v1/admin/returns/" + r2.ID + "/refund"
	rec = a.post(refund, ops, map[string]any{"utr": "412345678903"})
	assert.Equal(t, "REFUND_UPI", decode[errBody](t, rec).Code)
	rec = a.post(refund, ops, map[string]any{"utr": "412345678903", "refundUpiId": "meena@ybl"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	r2 = decode[returnBody](t, rec)
	assert.Equal(t, "refunded", r2.Status)
	assert.NotNil(t, r2.CreditNote)

	// The window closes 7 days after delivery.
	a.exec(`UPDATE orders SET delivered_at = now() - interval '8 days' WHERE id = $1`, orderID)
	assert.Nil(t, a.getOrder(t, tok, orderID).ReturnUntil)
	rec = a.post(path, tok, exchange(items["ANK-S"], vars["ANK-M"]))
	assert.Equal(t, "RETURN_CLOSED", decode[errBody](t, rec).Code)
}
