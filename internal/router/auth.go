package router

import (
	"net/http"
	"time"

	"reet/backend/internal/handler"
	"reet/backend/internal/model"
)

func registerAuthRoutes(r *Routes) {
	h, mw := r.H.Auth, r.MW
	auth := r.API.Group("/auth")

	auth.POST("/otp/send", handler.Handle(h.Handler, h.SendOTP, http.StatusOK, &handler.SendOTPRequest{}),
		mw.RateLimit.PerIP("otp_send", 20, time.Hour))
	auth.POST("/otp/verify", handler.Handle(h.Handler, h.VerifyOTP, http.StatusOK, &handler.VerifyOTPRequest{}),
		mw.RateLimit.PerIP("otp_verify", 60, time.Hour))
	auth.POST("/totp/verify", handler.Handle(h.Handler, h.VerifyTOTP, http.StatusOK, &handler.VerifyTOTPRequest{}),
		mw.RateLimit.PerIP("totp_verify", 60, time.Hour))
	auth.POST("/refresh", handler.Handle(h.Handler, h.Refresh, http.StatusOK, &handler.EmptyRequest{}))
	auth.POST("/logout", handler.HandleNoContent(h.Handler, h.Logout, http.StatusNoContent, &handler.EmptyRequest{}))

	// Staff authenticator enrolment: needs a login but not yet TOTP. Lives under /auth so the
	// refresh cookie (path /api/v1/auth) is sent and can be swapped for an MFA session.
	auth.POST("/totp/setup", handler.Handle(h.Handler, h.SetupTOTP, http.StatusOK, &handler.EmptyRequest{}),
		mw.Auth.RequireAuth, mw.Auth.RequireRole(model.StaffRoles...))
	auth.POST("/totp/confirm", handler.Handle(h.Handler, h.ConfirmTOTP, http.StatusOK, &handler.TOTPCodeRequest{}),
		mw.Auth.RequireAuth, mw.Auth.RequireRole(model.StaffRoles...))
}
