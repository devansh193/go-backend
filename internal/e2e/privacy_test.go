package e2e_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"reet/backend/internal/service"
)

type exportBody struct {
	Profile struct {
		Phone string `json:"phone"`
	} `json:"profile"`
	Addresses []json.RawMessage `json:"addresses"`
	Orders    []struct {
		OrderNumber string            `json:"orderNumber"`
		Items       []json.RawMessage `json:"items"`
	} `json:"orders"`
	Reviews  []json.RawMessage `json:"reviews"`
	Wishlist []json.RawMessage `json:"wishlist"`
	Bag      []json.RawMessage `json:"bag"`
	Sessions []json.RawMessage `json:"sessions"`
}

func (a *app) sendOTP(t *testing.T, phone string) string {
	t.Helper()
	a.clearOTPCooldown(phone)
	rec := a.post("/api/v1/auth/otp/send", "", map[string]any{"phone": phone})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return a.lastOTP(phone)
}

func (a *app) deleteAccount(tok, code string) *httptest.ResponseRecorder {
	return a.post("/api/v1/me/delete", tok, map[string]any{"code": code})
}

func TestDataExportAndAccountDeletion(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops, cat := a.staffToken("order_ops"), a.staffToken("catalog_manager")

	phone := randomPhone()
	login, cookie := a.login(phone)
	tok, uid := login.AccessToken, login.User.ID
	delhi := a.address(t, tok, "110001")
	a.fillCart(t, tok, f.kurtaVar, 1)
	rec := a.placeOrder(tok, delhi, "", "privacy-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	o := decode[orderBody](t, rec)
	a.fillCart(t, tok, f.dupattaVar, 1)
	require.Equal(t, http.StatusNoContent, a.post("/api/v1/wishlist", tok, map[string]any{"productId": f.kurtaProduct}).Code)
	a.exec(`UPDATE users SET staff_notes = 'refused COD twice', name = 'Asha Verma' WHERE id = $1`, uid)

	// Export: everything the customer gave us, nothing internal.
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/me/data-export", token: tok})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "reet-my-data.json")
	ex := decode[exportBody](t, rec)
	assert.Equal(t, phone, ex.Profile.Phone)
	assert.Len(t, ex.Addresses, 1)
	require.Len(t, ex.Orders, 1)
	assert.Equal(t, o.OrderNumber, ex.Orders[0].OrderNumber)
	assert.Len(t, ex.Orders[0].Items, 1)
	assert.Len(t, ex.Wishlist, 1)
	assert.Len(t, ex.Bag, 1)
	assert.Len(t, ex.Sessions, 1)
	assert.NotContains(t, rec.Body.String(), "refused COD twice", "staff notes stay internal")

	// An order on its way blocks deletion, before the OTP is even checked.
	rec = a.deleteAccount(tok, a.sendOTP(t, phone))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "OPEN_ORDERS", decode[errBody](t, rec).Code)

	for _, step := range []struct {
		to    string
		extra map[string]any
	}{{"confirmed", nil}, {"packed", nil}, {"shipped", shipped}, {"delivered", nil}} {
		require.Equal(t, http.StatusOK, a.move(t, ops, o.ID, step.to, step.extra).Code, step.to)
	}

	// A delivered purchase can be reviewed; an approved review counts towards the rating.
	rec = a.post("/api/v1/products/cotton-kurta/reviews", tok, map[string]any{"rating": 4, "body": "Lovely fabric"})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	review := decode[map[string]any](t, rec)["id"].(string)
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/admin/reviews/" + review, token: cat, body: map[string]any{"status": "approved"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, a.intOf(`SELECT rating_count FROM products WHERE id = $1`, f.kurtaProduct))

	code, wrong := a.sendOTP(t, phone), "000000"
	if code == wrong {
		wrong = "111111"
	}
	rec = a.deleteAccount(tok, wrong)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "OTP_INVALID", decode[errBody](t, rec).Code)
	require.Equal(t, http.StatusOK, a.do(call{method: http.MethodGet, path: "/api/v1/me", token: tok}).Code, "a wrong code changes nothing")

	rec = a.deleteAccount(tok, code)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	cleared := refreshCookieOf(rec)
	require.NotNil(t, cleared)
	assert.Negative(t, cleared.MaxAge, "the refresh cookie is cleared")

	// Personal data is gone; the order, its invoice and its address snapshot stay for GST.
	assert.Equal(t, 1, a.intOf(`SELECT count(*) FROM users WHERE id = $1 AND phone = 'deleted:' || id
		AND name IS NULL AND email IS NULL AND staff_notes IS NULL AND deleted_at IS NOT NULL`, uid))
	for _, table := range []string{"addresses", "cart_items", "wishlist_items", "sessions", "reviews"} {
		assert.Zero(t, a.intOf(`SELECT count(*) FROM `+table+` WHERE user_id = $1`, uid), table)
	}
	assert.Equal(t, 1, a.intOf(`SELECT count(*) FROM orders WHERE user_id = $1`, uid))
	assert.Equal(t, 1, a.intOf(`SELECT count(*) FROM invoices i JOIN orders o ON o.id = i.order_id WHERE o.user_id = $1`, uid))
	assert.Zero(t, a.intOf(`SELECT rating_count FROM products WHERE id = $1`, f.kurtaProduct), "the deleted review no longer counts")

	assert.Equal(t, http.StatusNotFound, a.do(call{method: http.MethodGet, path: "/api/v1/me", token: tok}).Code)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/refresh", cookies: []*http.Cookie{cookie}})
	assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())

	// The number can sign up again, as a new account with nothing from the old one.
	a.clearOTPCooldown(phone)
	again, _ := a.login(phone)
	assert.NotEqual(t, uid, again.User.ID)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/orders", token: again.AccessToken})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Empty(t, decode[dataList](t, rec).Data)

	// Staff accounts are closed by a super admin, not by themselves.
	rec = a.deleteAccount(ops, "123456")
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

func TestConsentAskedAgainWhenNoticeChanges(t *testing.T) {
	a := newApp(t)

	rec := a.do(call{method: http.MethodGet, path: "/api/v1/store-info"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, service.ConsentVersion, decode[map[string]any](t, rec)["consentVersion"])

	phone := randomPhone()
	login, _ := a.login(phone)
	a.exec(`UPDATE users SET consent_version = '2025-01-v0' WHERE id = $1`, login.User.ID)

	verify := func(consent bool) *httptest.ResponseRecorder {
		return a.post("/api/v1/auth/otp/verify", "", map[string]any{"phone": phone, "code": a.lastOTP(phone), "consent": consent})
	}
	a.sendOTP(t, phone)
	rec = verify(false)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "CONSENT_REQUIRED", decode[errBody](t, rec).Code)

	rec = verify(true)
	require.Equal(t, http.StatusOK, rec.Code, "the same code works once consent is given: %s", rec.Body.String())
	assert.Equal(t, login.User.ID, decode[loginBody](t, rec).User.ID, "the existing account, not a new one")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/me", token: decode[loginBody](t, rec).AccessToken})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, service.ConsentVersion, decode[map[string]any](t, rec)["consentVersion"])
}
