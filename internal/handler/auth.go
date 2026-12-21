package handler

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

const (
	refreshCookie     = "reet_refresh"
	refreshCookiePath = "/api/v1/auth"
)

type AuthHandler struct {
	Handler
	auth *service.AuthService
}

func NewAuthHandler(s *server.Server, auth *service.AuthService) *AuthHandler {
	return &AuthHandler{Handler: NewHandler(s), auth: auth}
}

type SendOTPRequest struct {
	Phone string `json:"phone" validate:"required,in_phone"`
}

func (r *SendOTPRequest) Validate() error {
	r.Phone = validation.NormalizePhone(r.Phone)
	return validation.Struct(r)
}

type VerifyOTPRequest struct {
	Phone            string `json:"phone" validate:"required,in_phone"`
	Code             string `json:"code" validate:"required,len=6,numeric"`
	Consent          bool   `json:"consent"`
	MarketingConsent bool   `json:"marketingConsent"`
}

func (r *VerifyOTPRequest) Validate() error {
	r.Phone = validation.NormalizePhone(r.Phone)
	return validation.Struct(r)
}

type VerifyTOTPRequest struct {
	ChallengeToken string `json:"challengeToken" validate:"required"`
	Code           string `json:"code" validate:"required,len=6,numeric"`
}

func (r *VerifyTOTPRequest) Validate() error { return validation.Struct(r) }

type TOTPCodeRequest struct {
	Code string `json:"code" validate:"required,len=6,numeric"`
}

func (r *TOTPCodeRequest) Validate() error { return validation.Struct(r) }

type TOTPSetupResponse struct {
	OTPAuthURL string `json:"otpauthUrl"`
	Secret     string `json:"secret"`
}

func clientInfo(c echo.Context) service.ClientInfo {
	return service.ClientInfo{UserAgent: c.Request().UserAgent(), IP: c.RealIP()}
}

func (h *AuthHandler) setRefreshCookie(c echo.Context, value string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	if value == "" {
		maxAge = -1
	}
	//nolint:gosec // G124: HttpOnly, SameSite=Strict, and Secure everywhere but plain-http local dev
	c.SetCookie(&http.Cookie{
		Name:     refreshCookie,
		Value:    value,
		Path:     refreshCookiePath,
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.server.Config.Primary.Env != "local",
		SameSite: http.SameSiteStrictMode,
	})
}

func refreshFromCookie(c echo.Context) string {
	if ck, err := c.Cookie(refreshCookie); err == nil {
		return ck.Value
	}
	return ""
}

// login sets the refresh cookie when a session was created and returns the JSON body.
func (h *AuthHandler) login(c echo.Context, res *service.LoginResult) *service.LoginResult {
	if res.RefreshToken != "" {
		h.setRefreshCookie(c, res.RefreshToken, res.RefreshExpiresAt)
	}
	return res
}

// SendOTP sends a 6-digit login code by SMS (in local env it is printed to the server log instead).
// One send per 30 s and 5 per hour per phone.
func (h *AuthHandler) SendOTP(c echo.Context, req *SendOTPRequest) (*MessageResponse, error) {
	if err := h.auth.SendOTP(c.Request().Context(), req.Phone); err != nil {
		return nil, err
	}
	return &MessageResponse{Message: "OTP sent"}, nil
}

// VerifyOTP checks the code and logs the user in, creating the account on first login (consent must
// be true then). Customers get an access token and the reet_refresh cookie. Staff get totpRequired
// with a challengeToken for VerifyTOTP, or totpSetupRequired with a short session for SetupTOTP.
func (h *AuthHandler) VerifyOTP(c echo.Context, req *VerifyOTPRequest) (*service.LoginResult, error) {
	res, err := h.auth.VerifyOTP(c.Request().Context(), service.VerifyOTPInput{
		Phone: req.Phone, Code: req.Code, Consent: req.Consent,
		MarketingConsent: req.MarketingConsent, Client: clientInfo(c),
	})
	if err != nil {
		return nil, err
	}
	return h.login(c, res), nil
}

// VerifyTOTP finishes a staff login with the authenticator code and the challengeToken from
// VerifyOTP.
func (h *AuthHandler) VerifyTOTP(c echo.Context, req *VerifyTOTPRequest) (*service.LoginResult, error) {
	res, err := h.auth.VerifyTOTP(c.Request().Context(), req.ChallengeToken, req.Code, clientInfo(c))
	if err != nil {
		return nil, err
	}
	return h.login(c, res), nil
}

// SetupTOTP starts authenticator enrolment for a staff account. It returns the secret and an
// otpauth:// URL to show as a QR code.
func (h *AuthHandler) SetupTOTP(c echo.Context, _ *EmptyRequest) (*TOTPSetupResponse, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	url, secret, err := h.auth.SetupTOTP(c.Request().Context(), uid)
	if err != nil {
		return nil, err
	}
	return &TOTPSetupResponse{OTPAuthURL: url, Secret: secret}, nil
}

// ConfirmTOTP turns the authenticator on with a first code and upgrades the current session to a
// full staff session.
func (h *AuthHandler) ConfirmTOTP(c echo.Context, req *TOTPCodeRequest) (*service.LoginResult, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	res, err := h.auth.ConfirmTOTP(c.Request().Context(), uid, req.Code, refreshFromCookie(c), clientInfo(c))
	if err != nil {
		return nil, err
	}
	return h.login(c, res), nil
}

// Refresh swaps the reet_refresh cookie for a new access token and a new cookie. Replaying an old
// cookie revokes all of the user's sessions.
func (h *AuthHandler) Refresh(c echo.Context, _ *EmptyRequest) (*service.LoginResult, error) {
	res, err := h.auth.Refresh(c.Request().Context(), refreshFromCookie(c), clientInfo(c))
	if err != nil {
		h.setRefreshCookie(c, "", time.Unix(0, 0))
		return nil, err
	}
	return h.login(c, res), nil
}

type DeleteAccountRequest struct {
	Code string `json:"code" validate:"required,len=6,numeric"`
}

func (r *DeleteAccountRequest) Validate() error { return validation.Struct(r) }

// DeleteAccount erases the logged-in customer's account and clears the refresh cookie. The client
// first sends an OTP to the customer's own phone with POST /auth/otp/send.
func (h *AuthHandler) DeleteAccount(c echo.Context, req *DeleteAccountRequest) error {
	uid, err := currentUserID(c)
	if err != nil {
		return err
	}
	if err := h.auth.DeleteAccount(c.Request().Context(), uid, req.Code); err != nil {
		return err
	}
	h.setRefreshCookie(c, "", time.Unix(0, 0))
	return nil
}

// Logout revokes the session in the reet_refresh cookie and clears the cookie.
func (h *AuthHandler) Logout(c echo.Context, _ *EmptyRequest) error {
	err := h.auth.Logout(c.Request().Context(), refreshFromCookie(c))
	h.setRefreshCookie(c, "", time.Unix(0, 0))
	return err
}
