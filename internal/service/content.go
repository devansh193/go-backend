package service

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// ContentService runs policy pages, home banners and collections.
type ContentService struct {
	server *server.Server
	repos  *repository.Repositories
}

func gone(ok bool, err error, what string) error {
	if err == nil && !ok {
		return errs.NewNotFoundError(what+" not found", true, nil)
	}
	return err
}

// ---- pages ----

func (s *ContentService) ListPages(ctx context.Context) ([]model.Page, error) {
	return s.repos.Content.ListPages(ctx)
}

func (s *ContentService) Page(ctx context.Context, slug string) (*model.Page, error) {
	p, err := s.repos.Content.PublishedPage(ctx, slug)
	return p, notFound(err, "Page")
}

func (s *ContentService) SavePage(ctx context.Context, p *model.Page) (*model.Page, error) {
	saved, err := s.repos.Content.SavePage(ctx, p)
	return saved, notFound(err, "Page")
}

func (s *ContentService) DeletePage(ctx context.Context, id uuid.UUID) error {
	ok, err := s.repos.Content.DeletePage(ctx, id)
	return gone(ok, err, "Page")
}

// ---- banners ----

func (s *ContentService) ListBanners(ctx context.Context) ([]model.Banner, error) {
	return s.repos.Content.ListBanners(ctx)
}

func (s *ContentService) SaveBanner(ctx context.Context, b *model.Banner) (*model.Banner, error) {
	if b.StartsAt != nil && b.EndsAt != nil && !b.EndsAt.After(*b.StartsAt) {
		return nil, errs.BadRequest("BANNER_SCHEDULE", "The banner must end after it starts")
	}
	saved, err := s.repos.Content.SaveBanner(ctx, b)
	return saved, notFound(err, "Banner")
}

func (s *ContentService) DeleteBanner(ctx context.Context, id uuid.UUID) error {
	ok, err := s.repos.Content.DeleteBanner(ctx, id)
	return gone(ok, err, "Banner")
}

// ---- collections ----

func (s *ContentService) ListCollections(ctx context.Context) ([]model.Collection, error) {
	return s.repos.Content.ListCollections(ctx)
}

func (s *ContentService) GetCollection(ctx context.Context, id uuid.UUID) (*model.Collection, error) {
	c, err := s.repos.Content.GetCollection(ctx, id)
	return c, notFound(err, "Collection")
}

// Collection is an active collection as shoppers see it; its products come from
// GET /products?collection=<slug>.
func (s *ContentService) Collection(ctx context.Context, slug string) (*model.Collection, error) {
	c, err := s.repos.Content.ActiveCollection(ctx, slug)
	if err != nil {
		return nil, notFound(err, "Collection")
	}
	c.ProductIDs = nil
	return c, nil
}

// SaveCollection creates or updates a collection; productIDs, when given, replace its products in
// that order.
func (s *ContentService) SaveCollection(ctx context.Context, c *model.Collection, productIDs []uuid.UUID) (*model.Collection, error) {
	var id uuid.UUID
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		content := s.repos.Content.WithTx(tx)
		var err error
		if id, err = content.SaveCollection(ctx, c); err != nil {
			return notFound(err, "Collection")
		}
		if productIDs == nil {
			return nil
		}
		return content.SetCollectionProducts(ctx, id, productIDs)
	})
	if err != nil {
		return nil, err
	}
	return s.GetCollection(ctx, id)
}

func (s *ContentService) DeleteCollection(ctx context.Context, id uuid.UUID) error {
	ok, err := s.repos.Content.DeleteCollection(ctx, id)
	return gone(ok, err, "Collection")
}

const homeProducts = 8

// Home is the live banners and the home collections, each with its first products.
func (s *ContentService) Home(ctx context.Context) (*model.Home, error) {
	banners, err := s.repos.Content.LiveBanners(ctx)
	if err != nil {
		return nil, err
	}
	cols, err := s.repos.Content.HomeCollections(ctx)
	if err != nil {
		return nil, err
	}
	home := &model.Home{Banners: banners, Collections: []model.HomeCollection{}}
	// ponytail: one product query per home collection; fine for the handful a home page shows.
	for _, c := range cols {
		cards, err := s.repos.Catalog.ListProductCards(ctx, repository.ProductFilter{Collection: c.Slug,
			Sort: "featured", Limit: homeProducts})
		if err != nil {
			return nil, err
		}
		if len(cards) == 0 {
			continue
		}
		c.ProductIDs = nil
		home.Collections = append(home.Collections, model.HomeCollection{Collection: c, Products: cards})
	}
	return home, nil
}
