package handler

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

// trimOrNil trims free text; blank becomes nil.
func trimOrNil(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

// ---- reviews and stock alerts ----

type ReviewHandler struct {
	Handler
	reviews *service.ReviewService
	notices *service.NoticeService
}

type CreateReviewRequest struct {
	Slug   string   `param:"slug" validate:"required,slug,max=100"`
	Rating int      `json:"rating" validate:"required,min=1,max=5"`
	Title  *string  `json:"title" validate:"omitempty,max=100"`
	Body   *string  `json:"body" validate:"omitempty,max=2000"`
	Fit    *string  `json:"fit" validate:"omitempty,oneof=runs_small true_to_size runs_large"`
	Photos []string `json:"photos" validate:"max=5,dive,url,max=500"` // publicUrl values from POST /uploads/presign with purpose reviews
}

func (r *CreateReviewRequest) Validate() error {
	r.Title, r.Body = trimOrNil(r.Title), trimOrNil(r.Body)
	return validation.Struct(r)
}

// Create reviews a product the customer has received. It shows once staff approve it. One review
// per customer per product; the size from their order is shown next to the fit.
func (h *ReviewHandler) Create(c echo.Context, req *CreateReviewRequest) (*model.AdminReview, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.reviews.Create(c.Request().Context(), service.ReviewInput{UserID: uid, Slug: req.Slug, Rating: req.Rating,
		Title: req.Title, Body: req.Body, Fit: req.Fit, Photos: req.Photos})
}

type ListReviewsRequest struct {
	Slug       string `param:"slug" validate:"required,slug,max=100"`
	Rating     int    `query:"rating" validate:"min=0,max=5"`
	WithPhotos bool   `query:"withPhotos"`
	Page       int    `query:"page" validate:"min=0,max=1000"`
	Limit      int    `query:"limit" validate:"min=0,max=50"`
}

func (r *ListReviewsRequest) Validate() error { return validation.Struct(r) }

// List returns a product's approved reviews, newest first, with the star and fit breakdown in
// summary. Reviewers show by first name.
func (h *ReviewHandler) List(c echo.Context, req *ListReviewsRequest) (*model.ReviewPage, error) {
	return h.reviews.List(c.Request().Context(), req.Slug,
		repository.ReviewFilter{Rating: req.Rating, WithPhotos: req.WithPhotos, Limit: req.Limit}, req.Page)
}

// NotifyMe asks for an SMS and email when this sold-out size is back in stock. Alerts go out
// within 15 minutes of a restock. 409 IN_STOCK if it can be bought now.
func (h *ReviewHandler) NotifyMe(c echo.Context, req *IDRequest) error {
	uid, err := currentUserID(c)
	if err != nil {
		return err
	}
	return h.notices.WatchStock(c.Request().Context(), uid, req.ID)
}

type AdminReviewsRequest struct {
	Status    string `query:"status" validate:"omitempty,oneof=pending approved rejected"`
	Rating    int    `query:"rating" validate:"min=0,max=5"`
	ProductID string `query:"productId" validate:"omitempty,uuid"`
	Page      int    `query:"page" validate:"min=0,max=1000"`
	Limit     int    `query:"limit" validate:"min=0,max=200"`
}

func (r *AdminReviewsRequest) Validate() error { return validation.Struct(r) }

// AdminList lists reviews in any status. status=pending is the moderation queue, oldest first.
func (h *ReviewHandler) AdminList(c echo.Context, req *AdminReviewsRequest) (*model.PaginatedResponse[model.AdminReview], error) {
	f := repository.ReviewFilter{Status: req.Status, Rating: req.Rating, Limit: req.Limit}
	if id, err := uuid.Parse(req.ProductID); err == nil {
		f.ProductID = &id
	}
	return h.reviews.AdminList(c.Request().Context(), f, req.Page)
}

type ModerateReviewRequest struct {
	ID     uuid.UUID `param:"id" validate:"required"`
	Status *string   `json:"status" validate:"omitempty,oneof=pending approved rejected"`
	Reply  *string   `json:"reply" validate:"omitempty,max=1000"` // "" removes the reply
}

func (r *ModerateReviewRequest) Validate() error {
	if r.Reply != nil {
		t := strings.TrimSpace(*r.Reply)
		r.Reply = &t
	}
	return validation.Struct(r)
}

// Moderate approves or rejects a review and/or sets the store's public reply. The product's
// rating counts approved reviews only.
func (h *ReviewHandler) Moderate(c echo.Context, req *ModerateReviewRequest) (*model.AdminReview, error) {
	return h.reviews.Moderate(c.Request().Context(), req.ID, req.Status, req.Reply)
}

// ---- pages, banners, collections ----

type ContentHandler struct {
	Handler
	content *service.ContentService
}

// Home returns the live banners and the home collections, each with up to 8 products.
func (h *ContentHandler) Home(c echo.Context, _ *EmptyRequest) (*model.Home, error) {
	return h.content.Home(c.Request().Context())
}

// Page returns a published page (terms, privacy, shipping, returns, grievance...). body is Markdown.
func (h *ContentHandler) Page(c echo.Context, req *SlugRequest) (*model.Page, error) {
	return h.content.Page(c.Request().Context(), req.Slug)
}

// Collection returns an active collection. Its products come from GET /products?collection=<slug>,
// with every filter and sort; the default sort is the order staff set.
func (h *ContentHandler) Collection(c echo.Context, req *SlugRequest) (*model.Collection, error) {
	return h.content.Collection(c.Request().Context(), req.Slug)
}

// ListPages lists every page, published or not.
func (h *ContentHandler) ListPages(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.Page], error) {
	return listOf(h.content.ListPages(c.Request().Context()))
}

type SavePageRequest struct {
	ID          uuid.UUID `param:"id"`
	Slug        string    `json:"slug" validate:"required,slug,max=100"`
	Title       string    `json:"title" validate:"required,max=200"`
	Body        string    `json:"body" validate:"max=100000"` // Markdown
	IsPublished bool      `json:"isPublished"`
}

func (r *SavePageRequest) Validate() error {
	r.Title = strings.TrimSpace(r.Title)
	return validation.Struct(r)
}

// SavePage creates a page, or replaces the one named in the path.
func (h *ContentHandler) SavePage(c echo.Context, req *SavePageRequest) (*model.Page, error) {
	p := &model.Page{Slug: req.Slug, Title: req.Title, Body: req.Body, IsPublished: req.IsPublished}
	p.ID = req.ID
	return h.content.SavePage(c.Request().Context(), p)
}

// DeletePage deletes a page.
func (h *ContentHandler) DeletePage(c echo.Context, req *IDRequest) error {
	return h.content.DeletePage(c.Request().Context(), req.ID)
}

// ListBanners lists every banner, live or not, in display order.
func (h *ContentHandler) ListBanners(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.Banner], error) {
	return listOf(h.content.ListBanners(c.Request().Context()))
}

type BannerRequest struct {
	ID             uuid.UUID  `param:"id"`
	Title          string     `json:"title" validate:"required,max=200"`
	ImageURL       string     `json:"imageUrl" validate:"required,url,max=500"`
	MobileImageURL *string    `json:"mobileImageUrl" validate:"omitempty,url,max=500"`
	LinkURL        *string    `json:"linkUrl" validate:"omitempty,max=500"` // a storefront path like /collections/wedding, or a full URL
	Position       int        `json:"position" validate:"min=0,max=1000"`
	StartsAt       *time.Time `json:"startsAt"`
	EndsAt         *time.Time `json:"endsAt"`
	IsActive       bool       `json:"isActive"`
}

func (r *BannerRequest) Validate() error {
	r.Title = strings.TrimSpace(r.Title)
	r.MobileImageURL, r.LinkURL = trimOrNil(r.MobileImageURL), trimOrNil(r.LinkURL)
	return validation.Struct(r)
}

// SaveBanner creates a banner, or replaces the one named in the path. It shows on the home page
// while active and between startsAt and endsAt (either may be empty).
func (h *ContentHandler) SaveBanner(c echo.Context, req *BannerRequest) (*model.Banner, error) {
	b := &model.Banner{Title: req.Title, ImageURL: req.ImageURL, MobileImageURL: req.MobileImageURL, LinkURL: req.LinkURL,
		Position: req.Position, StartsAt: req.StartsAt, EndsAt: req.EndsAt, IsActive: req.IsActive}
	b.ID = req.ID
	return h.content.SaveBanner(c.Request().Context(), b)
}

// DeleteBanner deletes a banner.
func (h *ContentHandler) DeleteBanner(c echo.Context, req *IDRequest) error {
	return h.content.DeleteBanner(c.Request().Context(), req.ID)
}

// ListCollections lists every collection with its product ids in display order.
func (h *ContentHandler) ListCollections(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.Collection], error) {
	return listOf(h.content.ListCollections(c.Request().Context()))
}

// GetCollection returns one collection with its product ids in display order.
func (h *ContentHandler) GetCollection(c echo.Context, req *IDRequest) (*model.Collection, error) {
	return h.content.GetCollection(c.Request().Context(), req.ID)
}

type CollectionRequest struct {
	ID          uuid.UUID    `param:"id"`
	Slug        string       `json:"slug" validate:"required,slug,max=100"`
	Name        string       `json:"name" validate:"required,max=100"`
	Description *string      `json:"description" validate:"omitempty,max=1000"`
	ImageURL    *string      `json:"imageUrl" validate:"omitempty,url,max=500"`
	IsActive    bool         `json:"isActive"`
	ShowOnHome  bool         `json:"showOnHome"`
	Position    int          `json:"position" validate:"min=0,max=1000"`
	ProductIDs  *[]uuid.UUID `json:"productIds" validate:"omitempty,max=500,unique"` // in display order; omit to keep the current list
}

func (r *CollectionRequest) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	r.Description, r.ImageURL = trimOrNil(r.Description), trimOrNil(r.ImageURL)
	return validation.Struct(r)
}

// SaveCollection creates a collection, or replaces the one named in the path. productIds sets its
// products in display order; archived or draft products in it are simply not shown.
func (h *ContentHandler) SaveCollection(c echo.Context, req *CollectionRequest) (*model.Collection, error) {
	col := &model.Collection{Slug: req.Slug, Name: req.Name, Description: req.Description, ImageURL: req.ImageURL,
		IsActive: req.IsActive, ShowOnHome: req.ShowOnHome, Position: req.Position}
	col.ID = req.ID
	var ids []uuid.UUID
	if req.ProductIDs != nil {
		ids = append([]uuid.UUID{}, *req.ProductIDs...)
	}
	return h.content.SaveCollection(c.Request().Context(), col, ids)
}

// DeleteCollection deletes a collection. Its products stay.
func (h *ContentHandler) DeleteCollection(c echo.Context, req *IDRequest) error {
	return h.content.DeleteCollection(c.Request().Context(), req.ID)
}

// ---- grievances ----

type GrievanceHandler struct {
	Handler
	grievances *service.GrievanceService
}

type CreateGrievanceRequest struct {
	Name        string  `json:"name" validate:"required,max=100"`
	Phone       string  `json:"phone" validate:"required,in_phone"`
	Email       *string `json:"email" validate:"omitempty,email,max=200"`
	OrderNumber *string `json:"orderNumber" validate:"omitempty,max=20"`
	Category    string  `json:"category" validate:"required,oneof=order delivery return refund product other"`
	Message     string  `json:"message" validate:"required,min=10,max=5000"`
}

func (r *CreateGrievanceRequest) Validate() error {
	r.Name, r.Message = strings.TrimSpace(r.Name), strings.TrimSpace(r.Message)
	r.Phone = validation.NormalizePhone(r.Phone)
	r.Email, r.OrderNumber = trimOrNil(r.Email), trimOrNil(r.OrderNumber)
	if r.OrderNumber != nil {
		up := strings.ToUpper(*r.OrderNumber)
		r.OrderNumber = &up
	}
	return validation.Struct(r)
}

// Create files a complaint with the grievance officer (no login needed). The customer gets the
// complaint number by SMS and email at once; it is resolved within a month.
func (h *GrievanceHandler) Create(c echo.Context, req *CreateGrievanceRequest) (*model.GrievanceStatus, error) {
	return h.grievances.Create(c.Request().Context(), &model.Grievance{Name: req.Name, Phone: req.Phone, Email: req.Email,
		OrderNumber: req.OrderNumber, Category: req.Category, Message: req.Message})
}

type TrackGrievanceRequest struct {
	Number string `param:"number" validate:"required,max=20"`
	Phone  string `query:"phone" validate:"required,in_phone"`
}

func (r *TrackGrievanceRequest) Validate() error {
	r.Number = strings.ToUpper(strings.TrimSpace(r.Number))
	r.Phone = validation.NormalizePhone(r.Phone)
	return validation.Struct(r)
}

// Track shows a complaint's status and resolution. phone must be the one it was filed with.
func (h *GrievanceHandler) Track(c echo.Context, req *TrackGrievanceRequest) (*model.GrievanceStatus, error) {
	return h.grievances.Track(c.Request().Context(), req.Number, req.Phone)
}

type AdminGrievancesRequest struct {
	Status  string `query:"status" validate:"omitempty,oneof=open in_progress resolved"`
	Overdue bool   `query:"overdue"`
	Q       string `query:"q" validate:"max=100"` // complaint number, order number or phone
	Page    int    `query:"page" validate:"min=0,max=1000"`
	Limit   int    `query:"limit" validate:"min=0,max=200"`
}

func (r *AdminGrievancesRequest) Validate() error { return validation.Struct(r) }

// AdminList lists complaints oldest first, so the ones nearest the one-month deadline come first.
// overdue=true shows unresolved ones older than 25 days.
func (h *GrievanceHandler) AdminList(c echo.Context, req *AdminGrievancesRequest) (*model.PaginatedResponse[model.Grievance], error) {
	return h.grievances.AdminList(c.Request().Context(),
		repository.GrievanceFilter{Status: req.Status, Q: req.Q, Limit: req.Limit}, req.Overdue, req.Page)
}

// AdminGet returns one complaint with staff notes.
func (h *GrievanceHandler) AdminGet(c echo.Context, req *IDRequest) (*model.Grievance, error) {
	return h.grievances.AdminGet(c.Request().Context(), req.ID)
}

type UpdateGrievanceRequest struct {
	ID         uuid.UUID `param:"id" validate:"required"`
	Status     *string   `json:"status" validate:"omitempty,oneof=open in_progress resolved"`
	Resolution *string   `json:"resolution" validate:"omitempty,max=5000"` // sent to the customer
	StaffNotes *string   `json:"staffNotes" validate:"omitempty,max=5000"`
}

func (r *UpdateGrievanceRequest) Validate() error {
	r.Resolution, r.StaffNotes = trimOrNil(r.Resolution), trimOrNil(r.StaffNotes)
	return validation.Struct(r)
}

// Update moves a complaint and records notes. Resolving needs a resolution, which the customer
// gets by SMS and email.
func (h *GrievanceHandler) Update(c echo.Context, req *UpdateGrievanceRequest) (*model.Grievance, error) {
	return h.grievances.Update(c.Request().Context(), req.ID, req.Status, req.Resolution, req.StaffNotes)
}

func newEngagementHandlers(s *server.Server, services *service.Services) (*ReviewHandler, *ContentHandler, *GrievanceHandler) {
	return &ReviewHandler{Handler: NewHandler(s), reviews: services.Reviews, notices: services.Notices},
		&ContentHandler{Handler: NewHandler(s), content: services.Content},
		&GrievanceHandler{Handler: NewHandler(s), grievances: services.Grievances}
}
