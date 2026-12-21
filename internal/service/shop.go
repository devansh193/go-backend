package service

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// ---- settings ----

type SettingsService struct {
	repo *repository.SettingsRepository
}

// Get returns stored settings over the defaults.
// ponytail: one small query per call, no cache; cache it when quotes get hot.
func (s *SettingsService) Get(ctx context.Context) (model.Settings, error) {
	return loadSettings(ctx, s.repo)
}

// loadSettings is the stored settings over the defaults, read through repo (which may be bound to a transaction).
func loadSettings(ctx context.Context, repo *repository.SettingsRepository) (model.Settings, error) {
	st := model.DefaultSettings()
	raw, err := repo.All(ctx)
	if err != nil {
		return st, err
	}
	for key, target := range settingsSections(&st) {
		if v, ok := raw[key]; ok {
			if err := json.Unmarshal(v, target); err != nil {
				return st, err
			}
		}
	}
	return st, nil
}

func settingsSections(st *model.Settings) map[string]any {
	return map[string]any{"store": &st.Store, "fees": &st.Fees, "gst": &st.GST, "returns": &st.Returns}
}

var gstinRegex = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)

func (s *SettingsService) Save(ctx context.Context, actor uuid.UUID, st model.Settings) (model.Settings, error) {
	st.Store.GSTIN = strings.ToUpper(strings.TrimSpace(st.Store.GSTIN))
	switch {
	case st.Store.GSTIN != "" && !gstinRegex.MatchString(st.Store.GSTIN):
		return st, errs.BadRequest("GSTIN_INVALID", "GSTIN doesn't look right")
	case st.Store.GSTIN != "" && st.Store.GSTIN[:2] != st.Store.StateCode:
		return st, errs.BadRequest("STATE_MISMATCH", "State code must match the first two digits of the GSTIN")
	case st.GST.HighRateBps < st.GST.LowRateBps:
		return st, errs.BadRequest("GST_RATES", "The high GST rate can't be below the low rate")
	}
	sections := map[string]any{}
	for key, v := range settingsSections(&st) {
		sections[key] = v
	}
	if err := s.repo.Save(ctx, actor, sections); err != nil {
		return st, err
	}
	return s.Get(ctx)
}

func (s *SettingsService) StoreInfo(ctx context.Context) (*model.StoreInfo, error) {
	st, err := s.Get(ctx)
	if err != nil {
		return nil, err
	}
	c := st.Store
	return &model.StoreInfo{LegalName: c.LegalName, GSTIN: c.GSTIN, Address: c.Address,
		CustomerCarePhone: c.CustomerCarePhone, CustomerCareEmail: c.CustomerCareEmail,
		GrievanceOfficerName: c.GrievanceOfficerName, GrievanceOfficerEmail: c.GrievanceOfficerEmail,
		GrievanceOfficerPhone: c.GrievanceOfficerPhone, ReturnWindowDays: st.Returns.WindowDays,
		ConsentVersion: ConsentVersion}, nil
}

// ---- coupons (admin) ----

type CouponService struct{ repo *repository.CouponRepository }

func (s *CouponService) List(ctx context.Context) ([]model.Coupon, error) { return s.repo.List(ctx) }

func (s *CouponService) Save(ctx context.Context, c *model.Coupon) (*model.Coupon, error) {
	if c.Type == model.CouponPercent && c.Value > 90 {
		return nil, errs.BadRequest("COUPON_INVALID", "A percentage coupon can be at most 90%")
	}
	if c.EndsAt != nil && !c.EndsAt.After(c.StartsAt) {
		return nil, errs.BadRequest("COUPON_INVALID", "The end date must be after the start date")
	}
	saved, err := s.repo.Save(ctx, c)
	return saved, notFound(err, "Coupon")
}

// ---- cart, wishlist, checkout quote ----

const (
	maxCartLines     = 50
	maxWishlistItems = 200
)

type ShopService struct {
	server   *server.Server
	repos    *repository.Repositories
	settings *SettingsService
	catalog  *CatalogService
}

type CartItem struct {
	VariantID uuid.UUID
	Qty       int // 0 removes the line
}

func (s *ShopService) price(ctx context.Context, lines []model.CartLine) (*Quote, error) {
	st, err := s.settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	return Price(PricingInput{Lines: lines, Settings: st, Now: time.Now()}), nil
}

// Cart is the saved bag priced without an address or coupon.
func (s *ShopService) Cart(ctx context.Context, userID uuid.UUID) (*Quote, error) {
	lines, err := s.repos.Cart.Lines(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.price(ctx, lines)
}

// Preview prices a guest's bag, kept on the device until login.
func (s *ShopService) Preview(ctx context.Context, items []CartItem) (*Quote, error) {
	lines, err := linesFor(ctx, s.repos.Cart, items)
	if err != nil {
		return nil, err
	}
	return s.price(ctx, lines)
}

// linesFor prices given variants and quantities instead of a saved cart. Unknown variants
// and zero quantities are dropped.
func linesFor(ctx context.Context, cart *repository.CartRepository, items []CartItem) ([]model.CartLine, error) {
	items = dedupeItems(items)
	ids := make([]uuid.UUID, len(items))
	for i, it := range items {
		ids[i] = it.VariantID
	}
	found, err := cart.LinesFor(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]model.CartLine, len(found))
	for _, l := range found {
		byID[l.VariantID] = l
	}
	lines := make([]model.CartLine, 0, len(items))
	for _, it := range items {
		if l, ok := byID[it.VariantID]; ok && it.Qty > 0 {
			l.Qty = it.Qty
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// UpdateCart sets quantities (0 removes). merge is for the guest bag after login: existing
// lines keep the larger quantity.
func (s *ShopService) UpdateCart(ctx context.Context, userID uuid.UUID, items []CartItem, merge bool) (*Quote, error) {
	var setIDs, removeIDs []uuid.UUID
	var qtys []int32
	for _, it := range dedupeItems(items) {
		if it.Qty == 0 {
			removeIDs = append(removeIDs, it.VariantID)
		} else {
			setIDs, qtys = append(setIDs, it.VariantID), append(qtys, int32(it.Qty))
		}
	}
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		cart := s.repos.Cart.WithTx(tx)
		if err := cart.Remove(ctx, userID, removeIDs); err != nil {
			return err
		}
		if len(setIDs) > 0 {
			if err := cart.Upsert(ctx, userID, setIDs, qtys, merge); err != nil {
				return err
			}
		}
		n, err := cart.Count(ctx, userID)
		if err == nil && n > maxCartLines {
			return errs.BadRequest("CART_FULL", "Your bag can hold up to 50 different items")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Cart(ctx, userID)
}

// dedupeItems keeps the last entry per variant, in first-seen order.
func dedupeItems(items []CartItem) []CartItem {
	pos := map[uuid.UUID]int{}
	var out []CartItem
	for _, it := range items {
		if i, ok := pos[it.VariantID]; ok {
			out[i] = it
			continue
		}
		pos[it.VariantID] = len(out)
		out = append(out, it)
	}
	return out
}

// checkoutRepos are the repositories a checkout reads; inside the order transaction they are
// bound to it so the bag, the coupon lock and the stock change see the same data. Every read
// must go through them: a pool query while the transaction holds a connection can deadlock
// once concurrent checkouts hold every connection in the pool.
type checkoutRepos struct {
	cart      *repository.CartRepository
	addresses *repository.AddressRepository
	coupons   *repository.CouponRepository
	catalog   *repository.CatalogRepository
	orders    *repository.OrderRepository
	settings  *repository.SettingsRepository
	pincodes  *repository.PincodeRepository
}

func (s *ShopService) poolRepos() checkoutRepos {
	r := s.repos
	return checkoutRepos{cart: r.Cart, addresses: r.Addresses, coupons: r.Coupons, catalog: r.Catalog, orders: r.Orders,
		settings: r.Settings, pincodes: r.Pincodes}
}

func txRepos(r *repository.Repositories, tx pgx.Tx) checkoutRepos {
	return checkoutRepos{cart: r.Cart.WithTx(tx), addresses: r.Addresses.WithTx(tx), coupons: r.Coupons.WithTx(tx),
		catalog: r.Catalog.WithTx(tx), orders: r.Orders.WithTx(tx), settings: r.Settings.WithTx(tx),
		pincodes: r.Pincodes.WithTx(tx)}
}

type checkout struct {
	quote   *Quote
	address *model.Address
	coupon  *model.Coupon
	pincode *model.Pincode
}

// checkout prices a bag for delivery to one of the user's addresses. items nil means the saved
// cart. lockCoupon holds the coupon row (order placement only).
func (s *ShopService) checkout(ctx context.Context, r checkoutRepos, user *model.User, addressID uuid.UUID,
	couponCode string, items []CartItem, lockCoupon bool) (*checkout, error) {
	in := PricingInput{Now: time.Now(), RTOCount: user.RTOCount}
	var err error
	if in.Settings, err = loadSettings(ctx, r.settings); err != nil {
		return nil, err
	}
	if items == nil {
		in.Lines, err = r.cart.Lines(ctx, user.ID)
	} else {
		in.Lines, err = linesFor(ctx, r.cart, items)
	}
	if err != nil {
		return nil, err
	}
	out := &checkout{}
	if out.address, err = r.addresses.Get(ctx, user.ID, addressID); err != nil {
		return nil, notFound(err, "Address")
	}
	in.Dest = &Destination{} // a pincode missing from the master can't be delivered to
	if out.pincode, err = r.pincodes.Get(ctx, out.address.Pincode); err == nil {
		in.Dest = &Destination{StateCode: out.pincode.GSTStateCode, Serviceable: out.pincode.Serviceable,
			CODAllowed: out.pincode.CODAllowed}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	hasOrders, err := r.orders.HasOrders(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	in.FirstOrder = !hasOrders

	code := strings.ToUpper(strings.TrimSpace(couponCode))
	if code != "" {
		get := r.coupons.GetByCode
		if lockCoupon {
			get = r.coupons.LockByCode
		}
		c, err := get(ctx, code)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			out.quote = Price(in)
			out.quote.CouponCode, out.quote.CouponError, out.quote.CanPlaceOrder = code, "This coupon code isn't valid", false
			return out, nil
		case err != nil:
			return nil, err
		}
		in.Coupon, out.coupon = c, c
		if in.CouponUserUses, err = r.coupons.UserUses(ctx, c.ID, user.ID); err != nil {
			return nil, err
		}
		if c.CategoryID != nil {
			ids, err := r.catalog.Subtree(ctx, *c.CategoryID)
			if err != nil {
				return nil, err
			}
			in.CouponCategories = make(map[uuid.UUID]bool, len(ids))
			for _, id := range ids {
				in.CouponCategories[id] = true
			}
		}
	}
	out.quote = Price(in)
	return out, nil
}

// Quote prices the saved bag for delivery to one of the user's addresses, with an optional coupon.
func (s *ShopService) Quote(ctx context.Context, userID, addressID uuid.UUID, couponCode string) (*Quote, error) {
	user, err := s.repos.Users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	c, err := s.checkout(ctx, s.poolRepos(), user, addressID, couponCode, nil, false)
	if err != nil {
		return nil, err
	}
	return c.quote, nil
}

func (s *ShopService) AvailableCoupons(ctx context.Context) ([]model.PublicCoupon, error) {
	cs, err := s.repos.Coupons.Listed(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.PublicCoupon, len(cs))
	for i, c := range cs {
		out[i] = model.PublicCoupon{Code: c.Code, Description: c.Description, Type: c.Type, Value: c.Value,
			MaxDiscountPaise: c.MaxDiscountPaise, MinCartPaise: c.MinCartPaise, EndsAt: c.EndsAt, FirstOrderOnly: c.FirstOrderOnly}
	}
	return out, nil
}

func (s *ShopService) Wishlist(ctx context.Context, userID uuid.UUID, page, limit int) (*model.PaginatedResponse[model.ProductCard], error) {
	return s.catalog.ListProducts(ctx, repository.ProductFilter{WishlistOf: &userID, Sort: "new"}, page, limit)
}

func (s *ShopService) AddToWishlist(ctx context.Context, userID, productID uuid.UUID) error {
	n, err := s.repos.Wishlist.Count(ctx, userID)
	if err != nil {
		return err
	}
	if n >= maxWishlistItems {
		return errs.BadRequest("WISHLIST_FULL", "Your wishlist can hold up to 200 items")
	}
	return s.repos.Wishlist.Add(ctx, userID, productID)
}

func (s *ShopService) RemoveFromWishlist(ctx context.Context, userID, productID uuid.UUID) error {
	return s.repos.Wishlist.Remove(ctx, userID, productID)
}
