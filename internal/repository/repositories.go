package repository

import "reet/backend/internal/server"

type Repositories struct {
	Users      *UserRepository
	Sessions   *SessionRepository
	Addresses  *AddressRepository
	Pincodes   *PincodeRepository
	Audit      *AuditRepository
	Catalog    *CatalogRepository
	Settings   *SettingsRepository
	Cart       *CartRepository
	Wishlist   *WishlistRepository
	Coupons    *CouponRepository
	Orders     *OrderRepository
	Returns    *ReturnRepository
	Reviews    *ReviewRepository
	Content    *ContentRepository
	Notices    *NoticeRepository
	Grievances *GrievanceRepository
	Reports    *ReportRepository
}

func NewRepositories(s *server.Server) *Repositories {
	db := s.DB.Pool
	return &Repositories{
		Users:      &UserRepository{db: db},
		Sessions:   &SessionRepository{db: db},
		Addresses:  &AddressRepository{db: db},
		Pincodes:   &PincodeRepository{db: db},
		Audit:      &AuditRepository{db: db},
		Catalog:    &CatalogRepository{db: db},
		Settings:   &SettingsRepository{db: db},
		Cart:       &CartRepository{db: db},
		Wishlist:   &WishlistRepository{db: db},
		Coupons:    &CouponRepository{db: db},
		Orders:     &OrderRepository{db: db},
		Returns:    &ReturnRepository{db: db},
		Reviews:    &ReviewRepository{db: db},
		Content:    &ContentRepository{db: db},
		Notices:    &NoticeRepository{db: db},
		Grievances: &GrievanceRepository{db: db},
		Reports:    &ReportRepository{db: db},
	}
}
