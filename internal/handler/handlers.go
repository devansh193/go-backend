package handler

import (
	"reet/backend/internal/server"
	"reet/backend/internal/service"
)

type Handlers struct {
	Health     *HealthHandler
	OpenAPI    *OpenAPIHandler
	Auth       *AuthHandler
	Users      *UserHandler
	Catalog    *CatalogHandler
	Shop       *ShopHandler
	Orders     *OrderHandler
	Returns    *ReturnHandler
	Reviews    *ReviewHandler
	Content    *ContentHandler
	Grievances *GrievanceHandler
	Reports    *ReportHandler
}

func NewHandlers(s *server.Server, services *service.Services) *Handlers {
	reviews, content, grievances := newEngagementHandlers(s, services)
	return &Handlers{
		Health:     NewHealthHandler(s),
		OpenAPI:    NewOpenAPIHandler(s),
		Auth:       NewAuthHandler(s, services.Auth),
		Users:      NewUserHandler(s, services.Users, services.Pincodes),
		Catalog:    NewCatalogHandler(s, services.Catalog),
		Shop:       NewShopHandler(s, services),
		Orders:     NewOrderHandler(s, services),
		Returns:    NewReturnHandler(s, services),
		Reviews:    reviews,
		Content:    content,
		Grievances: grievances,
		Reports:    NewReportHandler(s, services),
	}
}
