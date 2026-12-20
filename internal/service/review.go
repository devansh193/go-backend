package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

type ReviewService struct {
	server *server.Server
	repos  *repository.Repositories
}

type ReviewInput struct {
	UserID           uuid.UUID
	Slug             string
	Rating           int
	Title, Body, Fit *string
	Photos           []string
}

// Create adds a review, held for moderation. Only customers who received the product can review
// it, once.
func (s *ReviewService) Create(ctx context.Context, in ReviewInput) (*model.AdminReview, error) {
	if err := checkUploads(s.server, "reviews", in.Photos); err != nil {
		return nil, err
	}
	if in.Photos == nil {
		in.Photos = []string{}
	}
	reviews := s.repos.Reviews
	productID, err := reviews.ActiveProductID(ctx, in.Slug)
	if err != nil {
		return nil, notFound(err, "Product")
	}
	size, err := reviews.DeliveredSize(ctx, in.UserID, productID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.NewForbiddenError("You can review products once they're delivered to you", true)
	}
	if err != nil {
		return nil, err
	}
	id, err := reviews.Insert(ctx, in.UserID, productID, in.Rating, in.Title, in.Body, in.Fit, size, in.Photos)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.NewConflictError("REVIEW_EXISTS", "You've already reviewed this product")
	}
	if err != nil {
		return nil, err
	}
	r, err := reviews.AdminGet(ctx, id)
	if err != nil {
		return nil, err
	}
	r.CustomerPhone = ""
	return r, nil
}

// List is a product's approved reviews, newest first, with the star and fit breakdown.
func (s *ReviewService) List(ctx context.Context, slug string, f repository.ReviewFilter, page int) (*model.ReviewPage, error) {
	productID, err := s.repos.Reviews.ActiveProductID(ctx, slug)
	if err != nil {
		return nil, notFound(err, "Product")
	}
	f.ProductID = &productID
	page, f.Limit, f.Offset = paginate(page, f.Limit, 10, 50)
	rows, err := s.repos.Reviews.List(ctx, f)
	if err != nil {
		return nil, err
	}
	sum, err := s.repos.Reviews.Summary(ctx, productID)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return &model.ReviewPage{PaginatedResponse: *pageOf(rows, page, f.Limit, total), Summary: sum}, nil
}

func (s *ReviewService) AdminList(ctx context.Context, f repository.ReviewFilter, page int) (*model.PaginatedResponse[model.AdminReview], error) {
	page, f.Limit, f.Offset = paginate(page, f.Limit, 50, 200)
	rows, err := s.repos.Reviews.AdminList(ctx, f)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, f.Limit, total), nil
}

// Moderate approves or rejects a review and/or sets the store's reply, then recomputes the
// product's rating from its approved reviews.
func (s *ReviewService) Moderate(ctx context.Context, id uuid.UUID, status, reply *string) (*model.AdminReview, error) {
	if status == nil && reply == nil {
		return nil, errs.BadRequest("NOTHING_TO_CHANGE", "Send a status, a reply or both")
	}
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		reviews := s.repos.Reviews.WithTx(tx)
		productID, err := reviews.Moderate(ctx, id, status, reply)
		if err != nil {
			return notFound(err, "Review")
		}
		return reviews.Rerate(ctx, productID)
	})
	if err != nil {
		return nil, err
	}
	return s.repos.Reviews.AdminGet(ctx, id)
}
