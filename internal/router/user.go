package router

import (
	"net/http"

	echoMiddleware "github.com/labstack/echo/v4/middleware"

	"reet/backend/internal/handler"
)

func registerUserRoutes(r *Routes) {
	h, auth, mw := r.H.Users, r.H.Auth, r.MW

	me := r.API.Group("/me", mw.Auth.RequireAuth)
	me.GET("", handler.Handle(h.Handler, h.GetMe, http.StatusOK, &handler.EmptyRequest{}))
	me.PATCH("", handler.Handle(h.Handler, h.UpdateMe, http.StatusOK, &handler.UpdateMeRequest{}))
	me.POST("/delete", handler.HandleNoContent(auth.Handler, auth.DeleteAccount, http.StatusNoContent,
		&handler.DeleteAccountRequest{}))
	me.GET("/data-export", handler.HandleFile(h.Handler, h.ExportData, http.StatusOK, &handler.EmptyRequest{},
		"reet-my-data.json", "application/json"))
	me.GET("/addresses", handler.Handle(h.Handler, h.ListAddresses, http.StatusOK, &handler.EmptyRequest{}))
	me.POST("/addresses", handler.Handle(h.Handler, h.SaveAddress, http.StatusCreated, &handler.AddressRequest{}))
	me.PUT("/addresses/:id", handler.Handle(h.Handler, h.SaveAddress, http.StatusOK, &handler.AddressRequest{}))
	me.DELETE("/addresses/:id", handler.HandleNoContent(h.Handler, h.DeleteAddress, http.StatusNoContent, &handler.IDRequest{}))

	r.API.GET("/pincodes/:pincode", handler.Handle(h.Handler, h.GetPincode, http.StatusOK, &handler.PincodeRequest{}))

	r.Admin.GET("/staff", handler.Handle(h.Handler, h.ListStaff, http.StatusOK, &handler.EmptyRequest{}),
		mw.Auth.RequireRole(rolesSuper...))
	r.Admin.PATCH("/users/:id/role", handler.Handle(h.Handler, h.SetRole, http.StatusOK, &handler.SetRoleRequest{}),
		mw.Auth.RequireRole(rolesSuper...))
	r.Admin.POST("/pincodes/import", h.ImportPincodeFlags,
		mw.Auth.RequireRole(rolesManagers...), echoMiddleware.BodyLimit("5M"))
}
