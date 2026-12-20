package handler

import (
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/errs"
	"reet/backend/internal/middleware"
	"reet/backend/internal/model"
	"reet/backend/internal/validation"
)

// EmptyRequest is for endpoints that take no input (or read only cookies/headers).
type EmptyRequest struct{}

func (*EmptyRequest) Validate() error { return nil }

// IDRequest binds the :id path parameter.
type IDRequest struct {
	ID uuid.UUID `param:"id" validate:"required"`
}

func (r *IDRequest) Validate() error { return validation.Struct(r) }

type MessageResponse struct {
	Message string `json:"message"`
}

// currentUserID is the authenticated user's id; RequireAuth guarantees it is set.
func currentUserID(c echo.Context) (uuid.UUID, error) {
	id, err := uuid.Parse(middleware.GetUserID(c))
	if err != nil {
		return uuid.Nil, errs.NewUnauthorizedError("Unauthorized", false)
	}
	return id, nil
}

// listOf wraps a service result as {"data": [...]}, with [] rather than null when empty.
func listOf[T any](items []T, err error) (*model.ListResponse[T], error) {
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []T{}
	}
	return &model.ListResponse[T]{Data: items}, nil
}
