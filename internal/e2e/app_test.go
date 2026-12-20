// Package e2e_test drives the real Echo router (middleware, binding, error handler)
// against a throwaway Postgres database and Redis.
//
// Without Docker, point it at local servers:
//
//	REET_TEST_DB_DSN=postgres://$USER@localhost:5432/postgres go test ./internal/e2e/
package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"

	"reet/backend/internal/handler"
	"reet/backend/internal/lib/token"
	"reet/backend/internal/repository"
	"reet/backend/internal/router"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	testhelpers "reet/backend/internal/testing"
)

type app struct {
	t        *testing.T
	e        *echo.Echo
	srv      *server.Server
	repos    *repository.Repositories
	services *service.Services

	mu      sync.Mutex
	otps    map[string]string
	notices []service.OrderNotice
	sent    []service.Message // back in stock, bag reminders, complaints
}

func newApp(t *testing.T) *app {
	t.Helper()
	_, srv, cleanup := testhelpers.SetupTest(t)
	t.Cleanup(cleanup)

	repos := repository.NewRepositories(srv)
	services, err := service.NewServices(srv, repos)
	require.NoError(t, err)

	a := &app{
		t: t, srv: srv, repos: repos, services: services, otps: map[string]string{},
	}
	services.Auth.DeliverOTP = func(_ context.Context, phone, code string) error {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.otps[phone] = code
		return nil
	}
	services.Orders.Notify = func(_ context.Context, n service.OrderNotice) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.notices = append(a.notices, n)
	}
	services.Notices.Send = func(_ context.Context, m service.Message) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.sent = append(a.sent, m)
	}
	a.e = router.NewRouter(srv, handler.NewHandlers(srv, services), repos)
	return a
}

func randomPhone() string {
	return fmt.Sprintf("+919%09d", rand.IntN(1_000_000_000))
}

func (a *app) lastOTP(phone string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.otps[phone]
}

type call struct {
	method, path string
	body         any
	token        string
	cookies      []*http.Cookie
	headers      map[string]string
}

func (a *app) do(c call) *httptest.ResponseRecorder {
	a.t.Helper()
	var rd *bytes.Reader
	if c.body != nil {
		b, err := json.Marshal(c.body)
		require.NoError(a.t, err)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(c.method, c.path, rd)
	req.RemoteAddr = clientIP()
	if c.body != nil {
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	}
	if c.token != "" {
		req.Header.Set(echo.HeaderAuthorization, "Bearer "+c.token)
	}
	for _, ck := range c.cookies {
		req.AddCookie(ck)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	a.e.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

func refreshCookieOf(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "reet_refresh" {
			return c
		}
	}
	return nil
}

type loginBody struct {
	AccessToken       string `json:"accessToken"`
	TOTPRequired      bool   `json:"totpRequired"`
	ChallengeToken    string `json:"challengeToken"`
	TOTPSetupRequired bool   `json:"totpSetupRequired"`
	User              struct {
		ID   string `json:"id"`
		Role string `json:"role"`
	} `json:"user"`
}

// dataList is any {"data": [...]} list response.
type dataList struct {
	Data []map[string]any `json:"data"`
}

type errBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// login runs the full OTP flow for phone (creating the account with consent) and
// returns the access token and refresh cookie.
func (a *app) login(phone string) (loginBody, *http.Cookie) {
	a.t.Helper()
	rec := a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/send", body: map[string]any{"phone": phone}})
	require.Equal(a.t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/auth/otp/verify", body: map[string]any{
		"phone": phone, "code": a.lastOTP(phone), "consent": true,
	}})
	require.Equal(a.t, http.StatusOK, rec.Code, rec.Body.String())
	return decode[loginBody](a.t, rec), refreshCookieOf(rec)
}

func (a *app) exec(sql string, args ...any) {
	a.t.Helper()
	_, err := a.srv.DB.Pool.Exec(context.Background(), sql, args...)
	require.NoError(a.t, err)
}

// clearOTPCooldown lets a test log the same phone in again without waiting 30 s.
func (a *app) clearOTPCooldown(phone string) {
	a.t.Helper()
	require.NoError(a.t, a.srv.Redis.Del(context.Background(), "otp:cd:"+phone).Err())
}

// staffToken logs a new user in, gives them role and returns an access token that has
// already passed TOTP (the TOTP flow itself is covered in auth_test.go).
func (a *app) staffToken(role string) string {
	a.t.Helper()
	login, _ := a.login(randomPhone())
	id := uuid.MustParse(login.User.ID)
	a.exec(`UPDATE users SET role = $1 WHERE id = $2`, role, id)
	tok, err := token.IssueAccess(a.srv.Config.Auth.SecretKey, id, role, true, 15*time.Minute)
	require.NoError(a.t, err)
	return tok
}

// upload POSTs content as the multipart field "file".
func (a *app) upload(path, tok, content string) *httptest.ResponseRecorder {
	a.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "upload.csv")
	require.NoError(a.t, err)
	_, err = fw.Write([]byte(content))
	require.NoError(a.t, err)
	require.NoError(a.t, mw.Close())
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.RemoteAddr = clientIP()
	req.Header.Set(echo.HeaderContentType, mw.FormDataContentType())
	req.Header.Set(echo.HeaderAuthorization, "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.e.ServeHTTP(rec, req)
	return rec
}

// clientIP is a fresh address per request so the global in-memory limiter (20 req/s per IP)
// and Redis per-IP limits from earlier runs don't throttle tests.
func clientIP() string {
	return fmt.Sprintf("198.18.%d.%d:40000", rand.IntN(256), rand.IntN(254)+1)
}
