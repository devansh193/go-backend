package e2e_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOTPLoginRefreshAndReuseDetection(t *testing.T) {
	a := newApp(t)
	phone := randomPhone()

	rec := a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone[3:]}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	code := a.lastOTP(phone) // 10-digit input was normalised to +91
	require.Len(t, code, 6)

	// New user without consent: refused, code stays usable.
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{"phone": phone, "code": code}})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "CONSENT_REQUIRED", decode[errBody](t, rec).Code)

	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{
		"phone": phone, "code": code, "consent": true,
	}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	login := decode[loginBody](t, rec)
	require.NotEmpty(t, login.AccessToken)
	assert.Equal(t, "customer", login.User.Role)
	cookie1 := refreshCookieOf(rec)
	require.NotNil(t, cookie1)
	assert.True(t, cookie1.HttpOnly)
	assert.Equal(t, "/api/v1/auth", cookie1.Path)

	// The OTP is single-use.
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{"phone": phone, "code": code}})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/me", token: login.AccessToken})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/me"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Refresh rotates the cookie.
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/refresh", cookies: []*http.Cookie{cookie1}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	cookie2 := refreshCookieOf(rec)
	require.NotNil(t, cookie2)
	require.NotEqual(t, cookie1.Value, cookie2.Value)

	// Replaying the old token is treated as theft: every session dies, including the new one.
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/refresh", cookies: []*http.Cookie{cookie1}})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/refresh", cookies: []*http.Cookie{cookie2}})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestOTPLimits(t *testing.T) {
	a := newApp(t)
	phone := randomPhone()

	rec := a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone}})
	require.Equal(t, http.StatusOK, rec.Code)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone}})
	assert.Equal(t, http.StatusTooManyRequests, rec.Code, "resend within 30s")

	wrong := "000000"
	if a.lastOTP(phone) == wrong {
		wrong = "111111"
	}
	for i := 0; i < 5; i++ {
		rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{"phone": phone, "code": wrong}})
		require.Equal(t, http.StatusBadRequest, rec.Code)
	}
	// Sixth attempt burns the code, even if correct.
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{
		"phone": phone, "code": a.lastOTP(phone), "consent": true,
	}})
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": "12345"}})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAddressesUsePincodeMaster(t *testing.T) {
	a := newApp(t)
	a.exec(`INSERT INTO pincodes (pincode, district, state, gst_state_code) VALUES ('560001', 'Bengaluru', 'Karnataka', '29')`)
	login, _ := a.login(randomPhone())
	tok := login.AccessToken

	rec := a.do(call{method: http.MethodGet, path: "/api/v1/pincodes/560001"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/pincodes/999999"})
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Regression: the boilerplate bound every request into one shared struct, so a field
	// from an earlier request (landmark) leaked into the next one.
	withLandmark := map[string]any{"name": "Ravi", "phone": "9876543211", "line1": "1 Park St", "pincode": "560001", "landmark": "Near park"}
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/me/addresses", body: withLandmark, token: tok})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	parkID := decode[map[string]any](t, rec)["id"].(string)
	rec = a.do(call{method: http.MethodDelete, path: "/api/v1/me/addresses/" + parkID, token: tok})
	require.Equal(t, http.StatusNoContent, rec.Code)

	addr := map[string]any{"name": "Asha", "phone": "9876543210", "line1": "12 MG Road", "pincode": "560001"}
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/me/addresses", body: addr, token: tok})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	first := decode[map[string]any](t, rec)
	assert.Equal(t, "Karnataka", first["state"])
	assert.Equal(t, "Bengaluru", first["city"])
	assert.Equal(t, true, first["isDefault"], "first address becomes default")
	assert.Equal(t, "+919876543210", first["phone"])
	assert.Nil(t, first["landmark"], "no field leaks from the previous request")

	addr["isDefault"] = true
	addr["line1"] = "Office, 5th floor"
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/me/addresses", body: addr, token: tok})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/me/addresses", token: tok})
	list := decode[dataList](t, rec).Data
	require.Len(t, list, 2)
	assert.Equal(t, "Office, 5th floor", list[0]["line1"], "new default listed first")
	assert.Equal(t, false, list[1]["isDefault"])

	addr["pincode"] = "110001"
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/me/addresses", body: addr, token: tok})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "PINCODE_UNKNOWN", decode[errBody](t, rec).Code)

	rec = a.do(call{method: http.MethodDelete, path: "/api/v1/me/addresses/" + first["id"].(string), token: tok})
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestAdminNeedsStaffRoleAndTOTP(t *testing.T) {
	a := newApp(t)
	phone := randomPhone()
	login, _ := a.login(phone)

	rec := a.do(call{method: http.MethodGet, path: "/api/v1/admin/staff", token: login.AccessToken})
	assert.Equal(t, http.StatusForbidden, rec.Code, "customers are not staff")

	// First super admin is promoted by SQL (documented in README).
	a.exec(`UPDATE users SET role = 'super_admin' WHERE phone = $1`, phone)
	a.clearOTPCooldown(phone)
	login, cookie := a.login(phone)
	assert.True(t, login.TOTPSetupRequired)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/staff", token: login.AccessToken})
	require.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "TOTP_REQUIRED", decode[errBody](t, rec).Code)

	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/totp/setup", token: login.AccessToken})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	secret := decode[map[string]string](t, rec)["secret"]
	require.NotEmpty(t, secret)

	code, err := totp.GenerateCode(secret, time.Now())
	require.NoError(t, err)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/totp/confirm", token: login.AccessToken,
		body: map[string]any{"code": code}, cookies: []*http.Cookie{cookie}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	mfaToken := decode[loginBody](t, rec).AccessToken

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/staff", token: mfaToken})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Admin writes are audited.
	other, _ := a.login(randomPhone())
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/admin/users/" + other.User.ID + "/role", token: mfaToken,
		body: map[string]any{"role": "order_ops"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var audited int
	require.NoError(t, a.srv.DB.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_logs WHERE route = '/api/v1/admin/users/:id/role' AND status = 200`).Scan(&audited))
	assert.Equal(t, 1, audited)

	// Next login needs the authenticator; the same code can't be replayed.
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone}})
	require.Equal(t, http.StatusTooManyRequests, rec.Code, "30 s resend gap still applies")
	a.clearOTPCooldown(phone)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{"phone": phone, "code": a.lastOTP(phone)}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	ch := decode[loginBody](t, rec)
	require.True(t, ch.TOTPRequired)
	require.Empty(t, ch.AccessToken)

	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/totp/verify", body: map[string]any{"challengeToken": ch.ChallengeToken, "code": code}})
	assert.Equal(t, "TOTP_REUSED", decode[errBody](t, rec).Code)

	next, err := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	require.NoError(t, err)
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/totp/verify", body: map[string]any{"challengeToken": ch.ChallengeToken, "code": next}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// A challenge token is not an access token.
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/me", token: ch.ChallengeToken})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}
