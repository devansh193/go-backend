package handler

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"reet/backend/internal/model"
	"reet/backend/internal/server"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

type UserHandler struct {
	Handler
	users    *service.UserService
	pincodes *service.PincodeService
}

func NewUserHandler(s *server.Server, users *service.UserService, pincodes *service.PincodeService) *UserHandler {
	return &UserHandler{Handler: NewHandler(s), users: users, pincodes: pincodes}
}

type UpdateMeRequest struct {
	Name             *string `json:"name" validate:"omitempty,min=1,max=100"`
	Email            *string `json:"email" validate:"omitempty,email,max=200"`
	MarketingConsent *bool   `json:"marketingConsent"`
}

func (r *UpdateMeRequest) Validate() error { return validation.Struct(r) }

type AddressRequest struct {
	ID        uuid.UUID `param:"id"`
	Name      string    `json:"name" validate:"required,min=2,max=100"`
	Phone     string    `json:"phone" validate:"required,in_phone"`
	Line1     string    `json:"line1" validate:"required,min=3,max=200"`
	Line2     *string   `json:"line2" validate:"omitempty,max=200"`
	Landmark  *string   `json:"landmark" validate:"omitempty,max=100"`
	Pincode   string    `json:"pincode" validate:"required,pincode"`
	City      string    `json:"city" validate:"omitempty,max=100"`
	Type      string    `json:"type" validate:"omitempty,oneof=home work other"`
	IsDefault bool      `json:"isDefault"`
}

func (r *AddressRequest) Validate() error {
	r.Phone = validation.NormalizePhone(r.Phone)
	r.Name = strings.TrimSpace(r.Name)
	r.Line1 = strings.TrimSpace(r.Line1)
	return validation.Struct(r)
}

type PincodeRequest struct {
	Pincode string `param:"pincode" validate:"required,pincode"`
}

func (r *PincodeRequest) Validate() error { return validation.Struct(r) }

type SetRoleRequest struct {
	ID   uuid.UUID `param:"id" validate:"required"`
	Role string    `json:"role" validate:"required,oneof=customer super_admin store_manager order_ops catalog_manager"`
}

func (r *SetRoleRequest) Validate() error { return validation.Struct(r) }

// GetMe returns the logged-in user.
func (h *UserHandler) GetMe(c echo.Context, _ *EmptyRequest) (*model.User, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.users.Get(c.Request().Context(), uid)
}

// ExportData downloads everything Reet holds about the logged-in customer as a JSON file.
func (h *UserHandler) ExportData(c echo.Context, _ *EmptyRequest) ([]byte, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.users.Export(c.Request().Context(), uid)
}

// UpdateMe changes the user's name, email or marketing consent.
func (h *UserHandler) UpdateMe(c echo.Context, req *UpdateMeRequest) (*model.User, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.users.UpdateProfile(c.Request().Context(), uid, req.Name, req.Email, req.MarketingConsent)
}

// ListAddresses lists the user's saved addresses.
func (h *UserHandler) ListAddresses(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.Address], error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return listOf(h.users.ListAddresses(c.Request().Context(), uid))
}

// SaveAddress adds an address, or updates the one named in the path. State always comes from the
// pincode; city falls back to the district.
func (h *UserHandler) SaveAddress(c echo.Context, req *AddressRequest) (*model.Address, error) {
	uid, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	a := &model.Address{
		UserID: uid, Name: req.Name, Phone: req.Phone, Line1: req.Line1, Line2: req.Line2,
		Landmark: req.Landmark, Pincode: req.Pincode, City: req.City, Type: req.Type, IsDefault: req.IsDefault,
	}
	a.ID = req.ID
	return h.users.SaveAddress(c.Request().Context(), a)
}

// DeleteAddress deletes one of the user's addresses.
func (h *UserHandler) DeleteAddress(c echo.Context, req *IDRequest) error {
	uid, err := currentUserID(c)
	if err != nil {
		return err
	}
	return h.users.DeleteAddress(c.Request().Context(), uid, req.ID)
}

// GetPincode looks up a pincode: city, state, and whether delivery and COD are available.
func (h *UserHandler) GetPincode(c echo.Context, req *PincodeRequest) (*model.Pincode, error) {
	return h.pincodes.Get(c.Request().Context(), req.Pincode)
}

// ImportPincodeFlags updates delivery and COD flags from a CSV in the multipart field "file", with
// header pincode,serviceable,cod_allowed (true/false, yes/no or 1/0). Unknown pincodes are counted
// as not updated.
func (h *UserHandler) ImportPincodeFlags(c echo.Context) error {
	fh, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "Upload a CSV in the 'file' field")
	}
	f, err := fh.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	res, err := h.pincodes.ImportFlags(c.Request().Context(), f)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, res)
}

// ListStaff lists every staff account.
func (h *UserHandler) ListStaff(c echo.Context, _ *EmptyRequest) (*model.ListResponse[model.User], error) {
	return listOf(h.users.ListStaff(c.Request().Context()))
}

// SetRole changes a user's role. Their sessions are revoked so the new role applies at their next
// login.
func (h *UserHandler) SetRole(c echo.Context, req *SetRoleRequest) (*model.User, error) {
	actor, err := currentUserID(c)
	if err != nil {
		return nil, err
	}
	return h.users.SetRole(c.Request().Context(), actor, req.ID, req.Role)
}
