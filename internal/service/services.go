package service

import (
	"reet/backend/internal/lib/job"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

type Services struct {
	Auth       *AuthService
	Users      *UserService
	Pincodes   *PincodeService
	Catalog    *CatalogService
	Settings   *SettingsService
	Coupons    *CouponService
	Shop       *ShopService
	Orders     *OrderService
	Returns    *ReturnService
	Reviews    *ReviewService
	Content    *ContentService
	Notices    *NoticeService
	Grievances *GrievanceService
	Reports    *ReportService
	Job        *job.JobService
}

func NewServices(s *server.Server, repos *repository.Repositories) (*Services, error) {
	auth, err := NewAuthService(s, repos)
	if err != nil {
		return nil, err
	}
	settings := &SettingsService{repo: repos.Settings}
	catalog := NewCatalogService(s, repos, settings)
	users := NewUserService(s, repos)
	shop := &ShopService{server: s, repos: repos, settings: settings, catalog: catalog}
	orders := NewOrderService(s, repos, shop, users, settings)
	notices := NewNoticeService(s, repos)
	return &Services{
		Job:        s.Job,
		Auth:       auth,
		Users:      users,
		Pincodes:   NewPincodeService(repos),
		Catalog:    catalog,
		Settings:   settings,
		Coupons:    &CouponService{repo: repos.Coupons},
		Shop:       shop,
		Orders:     orders,
		Returns:    NewReturnService(s, repos, orders, settings),
		Reviews:    &ReviewService{server: s, repos: repos},
		Content:    &ContentService{server: s, repos: repos},
		Notices:    notices,
		Grievances: &GrievanceService{server: s, repos: repos, notices: notices},
		Reports:    &ReportService{server: s, repos: repos},
	}, nil
}
