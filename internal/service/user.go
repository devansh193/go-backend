package service

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

const maxAddresses = 20

type UserService struct {
	server    *server.Server
	users     *repository.UserRepository
	sessions  *repository.SessionRepository
	addresses *repository.AddressRepository
	pincodes  *repository.PincodeRepository
}

func NewUserService(s *server.Server, repos *repository.Repositories) *UserService {
	return &UserService{
		server: s, users: repos.Users, sessions: repos.Sessions,
		addresses: repos.Addresses, pincodes: repos.Pincodes,
	}
}

func (s *UserService) Get(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return s.users.FindByID(ctx, id)
}

// Export is the customer's own data as a JSON document.
func (s *UserService) Export(ctx context.Context, id uuid.UUID) ([]byte, error) {
	return s.users.Export(ctx, id)
}

func (s *UserService) UpdateProfile(ctx context.Context, id uuid.UUID, name, email *string, marketing *bool) (*model.User, error) {
	return s.users.UpdateProfile(ctx, id, name, email, marketing)
}

func (s *UserService) ListStaff(ctx context.Context) ([]model.User, error) {
	return s.users.ListStaff(ctx)
}

// SetRole changes a user's role. Sessions are revoked so the new role applies at next login.
func (s *UserService) SetRole(ctx context.Context, actorID, userID uuid.UUID, role string) (*model.User, error) {
	if actorID == userID {
		return nil, errs.BadRequest("CANNOT_CHANGE_OWN_ROLE", "You cannot change your own role")
	}
	user, err := s.users.SetRole(ctx, userID, role)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.RevokeAllForUser(ctx, userID); err != nil {
		return nil, err
	}
	return user, nil
}

func (s *UserService) ListAddresses(ctx context.Context, userID uuid.UUID) ([]model.Address, error) {
	return s.addresses.List(ctx, userID)
}

// SaveAddress creates (a.ID == uuid.Nil) or updates an address. State always comes
// from the pincode master; city falls back to the district.
func (s *UserService) SaveAddress(ctx context.Context, a *model.Address) (*model.Address, error) {
	pin, err := s.pincodes.Get(ctx, a.Pincode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.BadRequest("PINCODE_UNKNOWN", "We don't recognise this pincode")
	}
	if err != nil {
		return nil, err
	}
	a.State = pin.State
	if strings.TrimSpace(a.City) == "" {
		a.City = pin.District
	}
	if a.Type == "" {
		a.Type = "home"
	}

	isNew := a.ID == uuid.Nil
	if isNew {
		n, err := s.addresses.Count(ctx, a.UserID)
		if err != nil {
			return nil, err
		}
		if n >= maxAddresses {
			return nil, errs.BadRequest("ADDRESS_LIMIT", "You can save up to 20 addresses")
		}
		if n == 0 {
			a.IsDefault = true
		}
	}

	var saved *model.Address
	err = pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		repo := s.addresses.WithTx(tx)
		if a.IsDefault {
			if err := repo.ClearDefault(ctx, a.UserID); err != nil {
				return err
			}
		}
		var err error
		if isNew {
			saved, err = repo.Create(ctx, a)
		} else {
			saved, err = repo.Update(ctx, a)
		}
		return err
	})
	return saved, err
}

func (s *UserService) DeleteAddress(ctx context.Context, userID, id uuid.UUID) error {
	ok, err := s.addresses.Delete(ctx, userID, id)
	if err != nil {
		return err
	}
	if !ok {
		return errs.NewNotFoundError("Address not found", true, nil)
	}
	return nil
}
