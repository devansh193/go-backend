package router

import (
	"net/http"
	"time"

	"reet/backend/internal/handler"
)

func registerGrievanceRoutes(r *Routes) {
	h, mw := r.H.Grievances, r.MW

	r.API.POST("/grievances", handler.Handle(h.Handler, h.Create, http.StatusCreated, &handler.CreateGrievanceRequest{}),
		mw.RateLimit.PerIP("grievance", 5, time.Hour))
	r.API.GET("/grievances/:number", handler.Handle(h.Handler, h.Track, http.StatusOK, &handler.TrackGrievanceRequest{}),
		mw.RateLimit.PerIP("grievance_track", 30, time.Hour))

	ops := mw.Auth.RequireRole(rolesOrders...)
	r.Admin.GET("/grievances", handler.Handle(h.Handler, h.AdminList, http.StatusOK, &handler.AdminGrievancesRequest{}), ops)
	r.Admin.GET("/grievances/:id", handler.Handle(h.Handler, h.AdminGet, http.StatusOK, &handler.IDRequest{}), ops)
	r.Admin.PATCH("/grievances/:id", handler.Handle(h.Handler, h.Update, http.StatusOK, &handler.UpdateGrievanceRequest{}), ops)
}
