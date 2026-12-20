package e2e_test

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (a *app) csvOf(t *testing.T, path, tok string) [][]string {
	t.Helper()
	rec := a.do(call{method: http.MethodGet, path: path, token: tok})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "attachment; filename=")
	rows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	require.NoError(t, err)
	return rows
}

// paise reads a CSV rupee amount ("1234.50") back as paise.
func paise(t *testing.T, s string) int64 {
	t.Helper()
	r, p, _ := strings.Cut(s, ".")
	n, err := strconv.ParseInt(r+p, 10, 64)
	require.NoError(t, err, s)
	return n
}

// sumCol adds a rupee column over the rows (header skipped) that match keep.
func sumCol(t *testing.T, rows [][]string, col string, keep func(map[string]string) bool) int64 {
	t.Helper()
	var total int64
	for _, r := range rows[1:] {
		m := map[string]string{}
		for i, h := range rows[0] {
			m[h] = r[i]
		}
		if keep(m) {
			total += paise(t, m[col])
		}
	}
	return total
}

func TestDashboardReportsAndGSTExports(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")
	a.exec(`INSERT INTO pincodes (pincode, district, state, gst_state_code, serviceable, cod_allowed)
		VALUES ('560001', 'Bengaluru', 'Karnataka', '29', true, true)`)

	// Delhi (same state as the warehouse): two kurtas, delivered, one returned and refunded.
	asha, _ := a.login(randomPhone())
	a.fillCart(t, asha.AccessToken, f.kurtaVar, 2)
	rec := a.placeOrder(asha.AccessToken, a.address(t, asha.AccessToken, "110001"), "", "report-order-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	delhi := decode[orderBody](t, rec)
	a.deliver(t, ops, delhi.ID)
	delhi = a.getOrder(t, asha.AccessToken, delhi.ID)
	rec = a.post("/api/v1/orders/"+delhi.ID+"/returns", asha.AccessToken, map[string]any{"type": "return", "reason": "size_too_large",
		"refundUpiId": "asha@okhdfc", "items": []map[string]any{{"orderItemId": delhi.Items[0].ID, "qty": 1}}})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	ret := a.passQC(t, ops, decode[returnBody](t, rec).ID)
	rec = a.post("/api/v1/admin/returns/"+ret.ID+"/refund", ops, map[string]any{"utr": "412345678901"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Karnataka (another state): a saree that comes back undelivered.
	meena, _ := a.login(randomPhone())
	a.fillCart(t, meena.AccessToken, f.sareeVar, 1)
	rec = a.placeOrder(meena.AccessToken, a.address(t, meena.AccessToken, "560001"), "", "report-order-2")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	blr := decode[orderBody](t, rec)
	for _, to := range []string{"confirmed", "packed", "shipped", "rto"} {
		var extra map[string]any
		if to == "shipped" {
			extra = shipped
		}
		rec = a.move(t, ops, blr.ID, to, extra)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	// A cancelled order counts only as cancelled.
	ravi, _ := a.login(randomPhone())
	a.fillCart(t, ravi.AccessToken, f.dupattaVar, 1)
	rec = a.placeOrder(ravi.AccessToken, a.address(t, ravi.AccessToken, "110001"), "", "report-order-3")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	rec = a.post("/api/v1/orders/"+decode[orderBody](t, rec).ID+"/cancel", ravi.AccessToken, map[string]any{"reason": "Ordered by mistake"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Dashboard: every staff role.
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/dashboard", token: a.staffToken("catalog_manager")})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	dash := decode[struct {
		Today struct {
			Orders                    int
			GrossPaise, AvgOrderPaise int64
		} `json:"today"`
		Last30Days struct{ Orders int } `json:"last30Days"`
		Daily      []struct {
			Date   string
			Orders int
		} `json:"daily"`
		Queues     map[string]int `json:"queues"`
		RTORatePct float64        `json:"rtoRatePct"`
	}](t, rec)
	assert.Equal(t, 2, dash.Today.Orders, "the cancelled order is left out")
	assert.Equal(t, delhi.TotalPaise+blr.TotalPaise, dash.Today.GrossPaise)
	assert.Equal(t, (delhi.TotalPaise+blr.TotalPaise)/2, dash.Today.AvgOrderPaise)
	assert.Len(t, dash.Daily, 30)
	assert.Equal(t, 2, dash.Daily[29].Orders)
	assert.InDelta(t, 50.0, dash.RTORatePct, 0.01, "one delivered, one RTO")
	assert.Zero(t, dash.Queues["refundsDue"])

	// Reports: managers only.
	mgr := f.manager
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reports/sales", token: ops})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reports/sales?from=2026-05-02&to=2026-05-01", token: mgr})
	assert.Equal(t, "DATE_RANGE", decode[errBody](t, rec).Code)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reports/sales?from=2026-5-1", token: mgr})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reports/sales", token: mgr})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	sales := decode[map[string]any](t, rec)["totals"].(map[string]any)
	assert.InDelta(t, 2.0, sales["orders"], 0)
	assert.InDelta(t, 3.0, sales["units"], 0)
	assert.InDelta(t, 1.0, sales["cancelled"], 0)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reports/products", token: mgr})
	products := decode[struct {
		Products []struct {
			Name          string  `json:"name"`
			Units         int     `json:"units"`
			ReturnedUnits int     `json:"returnedUnits"`
			ReturnRatePct float64 `json:"returnRatePct"`
		} `json:"products"`
	}](t, rec).Products
	require.Len(t, products, 2)
	assert.Equal(t, "Silk Saree", products[0].Name, "most revenue first")
	assert.Equal(t, 2, products[1].Units)
	assert.InDelta(t, 50.0, products[1].ReturnRatePct, 0.01)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reports/returns", token: mgr})
	returns := decode[map[string]any](t, rec)
	assert.InDelta(t, 1.0, returns["unitsReturned"], 0)
	assert.InDelta(t, float64(ret.RefundAmountPaise), returns["refundedPaise"], 0)
	assert.InDelta(t, 33.3, returns["returnRatePct"], 0.01)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reports/rto", token: mgr})
	rto := decode[struct {
		Total     struct{ Shipped, RTO int } `json:"total"`
		ByCourier []struct {
			Key     string
			RatePct float64
		} `json:"byCourier"`
		ByPincode []struct {
			Key   string
			Place *string
			RTO   int
		} `json:"byPincode"`
	}](t, rec)
	assert.Equal(t, 2, rto.Total.Shipped)
	require.Len(t, rto.ByCourier, 1)
	assert.Equal(t, "Delhivery", rto.ByCourier[0].Key)
	assert.InDelta(t, 50.0, rto.ByCourier[0].RatePct, 0.01)
	assert.Equal(t, "560001", rto.ByPincode[0].Key, "worst pincode first")
	assert.Equal(t, "Bengaluru, Karnataka", *rto.ByPincode[0].Place)

	// GST exports: the summaries agree with the registers to the paisa.
	reg := a.csvOf(t, "/api/v1/admin/exports/sales-register", mgr)
	cn := a.csvOf(t, "/api/v1/admin/exports/credit-notes", mgr)
	b2cs := a.csvOf(t, "/api/v1/admin/exports/gstr1-b2cs", mgr)
	hsn := a.csvOf(t, "/api/v1/admin/exports/hsn-summary", mgr)
	assert.Equal(t, []string{"Type", "Place Of Supply", "Rate", "Applicable % of Tax Rate", "Taxable Value", "Cess Amount", "E-Commerce GSTIN"}, b2cs[0])

	assert.Len(t, reg, 1+4, "kurta + COD fee, saree + COD fee")
	state := func(s string) func(map[string]string) bool {
		return func(m map[string]string) bool { return m["Place of supply"] == s }
	}
	assert.Equal(t, delhi.TotalPaise, sumCol(t, reg, "Total", state("07-Delhi")))
	assert.Equal(t, blr.TotalPaise, sumCol(t, reg, "Total", state("29-Karnataka")))
	assert.Zero(t, sumCol(t, reg, "IGST", state("07-Delhi")), "same state: CGST + SGST")
	assert.Zero(t, sumCol(t, reg, "CGST", state("29-Karnataka")), "another state: IGST")

	require.Len(t, cn, 2)
	assert.Equal(t, delhi.Invoice.Number, cn[1][2], "names the invoice it reduces")
	assert.Equal(t, ret.RefundAmountPaise, sumCol(t, cn, "Total", state("07-Delhi")))

	row := func(rows [][]string, cells ...string) map[string]string {
		for _, r := range rows[1:] {
			if r[1] == cells[0] && r[2] == cells[1] || r[0] == cells[0] && r[5] == cells[1] {
				m := map[string]string{}
				for i, h := range rows[0] {
					m[h] = r[i]
				}
				return m
			}
		}
		t.Fatalf("no row %v", cells)
		return nil
	}
	assert.Equal(t, sumCol(t, reg, "Taxable value", state("07-Delhi"))-sumCol(t, cn, "Taxable value", state("07-Delhi")),
		paise(t, row(b2cs, "07-Delhi", "5")["Taxable Value"]), "net of the credit note")
	assert.Equal(t, sumCol(t, reg, "Taxable value", state("29-Karnataka")), paise(t, row(b2cs, "29-Karnataka", "18")["Taxable Value"]))
	h5 := row(hsn, "6204", "5")
	assert.Equal(t, "1", h5["Total Quantity"], "two kurtas sold, one credited; fees are not pieces")
	assert.Equal(t, delhi.TotalPaise-ret.RefundAmountPaise, paise(t, h5["Total Value"]))
}

func TestCustomersAndAuditLog(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")
	mgr := f.manager
	phone := randomPhone()
	login, _ := a.login(phone)
	tok := login.AccessToken
	rec := a.do(call{method: http.MethodPatch, path: "/api/v1/me", token: tok, body: map[string]any{"name": "Asha Verma"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	a.fillCart(t, tok, f.kurtaVar, 1)
	rec = a.placeOrder(tok, a.address(t, tok, "110001"), "", "customer-order-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	list := func(tok, q string) []map[string]any {
		rec := a.do(call{method: http.MethodGet, path: "/api/v1/admin/customers" + q, token: tok})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return decode[struct {
			Data []map[string]any `json:"data"`
		}](t, rec).Data
	}
	byName := list(ops, "?q=asha")
	require.Len(t, byName, 1)
	assert.Equal(t, phone[:3]+"XXXXXX"+phone[len(phone)-4:], byName[0]["phone"], "masked for order_ops")
	assert.InDelta(t, 1.0, byName[0]["orders"], 0)
	byPhone := list(mgr, "?q="+phone[len(phone)-6:])
	require.Len(t, byPhone, 1)
	assert.Equal(t, phone, byPhone[0]["phone"])
	assert.Empty(t, list(mgr, "?q=nobody-like-this"))

	id := byName[0]["id"].(string)
	path := "/api/v1/admin/customers/" + id
	rec = a.do(call{method: http.MethodGet, path: path, token: ops})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	d := decode[map[string]any](t, rec)
	assert.Len(t, d["recentOrders"], 1)
	require.Len(t, d["addresses"], 1)
	assert.Contains(t, d["addresses"].([]any)[0].(map[string]any)["phone"], "XXXXXX")

	rec = a.do(call{method: http.MethodPatch, path: path, token: ops, body: map[string]any{}})
	assert.Equal(t, "NOTHING_TO_CHANGE", decode[errBody](t, rec).Code)
	rec = a.do(call{method: http.MethodPatch, path: path, token: ops, body: map[string]any{"isBlocked": true, "staffNotes": "Refused 3 COD parcels"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	d = decode[map[string]any](t, rec)
	assert.Equal(t, true, d["isBlocked"])
	assert.Equal(t, "Refused 3 COD parcels", d["staffNotes"])
	assert.Len(t, list(mgr, "?blocked=true"), 1)

	a.fillCart(t, tok, f.kurtaVar, 1)
	rec = a.placeOrder(tok, a.address(t, tok, "110001"), "", "customer-order-2")
	assert.Equal(t, http.StatusForbidden, rec.Code, "blocked customers can't order")
	a.clearOTPCooldown(phone)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{"phone": phone, "code": a.lastOTP(phone)}})
	assert.Equal(t, http.StatusForbidden, rec.Code, "or log in")

	rec = a.do(call{method: http.MethodPatch, path: path, token: mgr, body: map[string]any{"isBlocked": false, "staffNotes": ""}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Nil(t, decode[map[string]any](t, rec)["staffNotes"])
	a.clearOTPCooldown(phone)
	a.login(phone)

	staff := a.strOf(`SELECT id::text FROM users WHERE role = 'order_ops' LIMIT 1`)
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/admin/customers/" + staff, token: mgr, body: map[string]any{"isBlocked": true}})
	assert.Equal(t, http.StatusNotFound, rec.Code, "staff are not customers")

	// Audit log: super admins only.
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/audit-logs", token: mgr})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/audit-logs?method=PATCH&q=/customers/", token: f.admin})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	entries := decode[struct {
		Total int `json:"total"`
		Data  []struct {
			ActorRole *string        `json:"actorRole"`
			Status    int            `json:"status"`
			Body      map[string]any `json:"body"`
		} `json:"data"`
	}](t, rec)
	require.Equal(t, 4, entries.Total, "empty, block, unblock, staff")
	assert.Equal(t, "store_manager", *entries.Data[0].ActorRole, "newest first")
	assert.Equal(t, http.StatusNotFound, entries.Data[0].Status)
	assert.Equal(t, "Refused 3 COD parcels", entries.Data[2].Body["staffNotes"])
}
