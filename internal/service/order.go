package service

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/lib/job"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// OrderNotice is what the customer is told when their order moves.
type OrderNotice struct {
	Phone       string
	Email       *string
	Name        *string
	OrderNumber string
	Status      string // customer wording, e.g. "out for delivery"
	TotalPaise  int64  // 0 hides the total (returns, exchange orders)
	TrackingURL *string
	Note        string // an extra line for the email, e.g. refund details
}

type OrderService struct {
	server   *server.Server
	repos    *repository.Repositories
	shop     *ShopService
	users    *UserService
	settings *SettingsService
	// Notify sends the customer an SMS and email. Defaults to background jobs; tests swap it.
	Notify func(ctx context.Context, n OrderNotice)
}

func NewOrderService(s *server.Server, repos *repository.Repositories, shop *ShopService, users *UserService, settings *SettingsService) *OrderService {
	o := &OrderService{server: s, repos: repos, shop: shop, users: users, settings: settings}
	o.Notify = o.enqueueNotice
	return o
}

type PlaceOrderInput struct {
	UserID             uuid.UUID
	AddressID          uuid.UUID
	CouponCode         string
	IdempotencyKey     string     // same key, same order: a retried or double-tapped request can't order twice
	ExpectedTotalPaise *int64     // the total the shopper saw; a different total means prices moved
	Items              []CartItem // nil = the saved cart
	Source             string
	PlacedBy           *uuid.UUID // staff member for phone/WhatsApp orders
}

// Place creates a COD order in one transaction: re-price, lock the coupon, take stock, save, empty the bag.
func (s *OrderService) Place(ctx context.Context, in PlaceOrderInput) (*model.OrderDetail, error) {
	if in.Source == "" {
		in.Source = "web"
	}
	var orderID uuid.UUID
	created := false
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		// Locking the customer serialises their checkouts, so the idempotency check below is race-free.
		user, err := s.repos.Users.WithTx(tx).Lock(ctx, in.UserID)
		if err != nil {
			return notFound(err, "Customer")
		}
		if user.IsBlocked {
			return errs.NewForbiddenError("This account can't place orders. Please contact customer care", true)
		}
		orders := s.repos.Orders.WithTx(tx)
		prev, err := orders.FindByIdempotencyKey(ctx, user.ID, in.IdempotencyKey)
		if err != nil {
			return err
		}
		if prev != nil {
			orderID = prev.ID
			return nil
		}

		co, err := s.shop.checkout(ctx, txRepos(s.repos, tx), user, in.AddressID, in.CouponCode, in.Items, true)
		if err != nil {
			return err
		}
		q := co.quote
		if !q.CanPlaceOrder {
			return checkoutBlocked(q)
		}
		if in.ExpectedTotalPaise != nil && *in.ExpectedTotalPaise != q.TotalPaise {
			return errs.NewConflictError("PRICE_CHANGED", "Your total changed to "+model.FormatRupees(q.TotalPaise)+". Please review your order")
		}

		// Take stock in variant id order so concurrent orders lock rows in the same order.
		lines := append([]QuoteLine(nil), q.Lines...)
		sort.Slice(lines, func(i, j int) bool { return lines[i].VariantID.String() < lines[j].VariantID.String() })
		var short []errs.FieldError
		for _, l := range lines {
			ok, err := orders.TakeStock(ctx, l.VariantID, l.Qty)
			if err != nil {
				return err
			}
			if !ok {
				short = append(short, errs.FieldError{Field: l.SKU, Error: l.Name + " (" + l.Size + ") just sold out"})
			}
		}
		if len(short) > 0 {
			return &errs.HTTPError{Code: "OUT_OF_STOCK", Message: "Some items just sold out. Please update your bag",
				Status: http.StatusConflict, Override: true, Errors: short}
		}

		number, err := orders.NextOrderNumber(ctx)
		if err != nil {
			return err
		}
		saved, err := orders.Insert(ctx, newOrder(number, user.ID, in, co), in.IdempotencyKey)
		if err != nil {
			return err
		}
		if err := orders.InsertItems(ctx, saved.ID, orderItems(q)); err != nil {
			return err
		}
		if err := orders.InsertEvent(ctx, saved.ID, nil, model.OrderPlaced, nil, in.PlacedBy); err != nil {
			return err
		}
		if co.coupon != nil && q.CouponDiscountPaise > 0 {
			if err := orders.InsertRedemption(ctx, co.coupon.ID, user.ID, saved.ID, q.CouponDiscountPaise); err != nil {
				return err
			}
		}
		if in.Items == nil {
			if err := s.repos.Cart.WithTx(tx).Clear(ctx, user.ID); err != nil {
				return err
			}
		}
		orderID, created = saved.ID, true
		return nil
	})
	if err != nil {
		return nil, err
	}
	d, err := s.detail(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if created {
		s.notify(ctx, &d.Order)
	}
	return customerView(d), nil
}

func checkoutBlocked(q *Quote) error {
	msg := q.CouponError
	var problems []errs.FieldError
	for _, p := range q.Problems {
		problems = append(problems, errs.FieldError{Field: "bag", Error: p})
		if msg == "" {
			msg = p
		}
	}
	if msg == "" {
		msg = "This order can't be placed"
	}
	return &errs.HTTPError{Code: "CHECKOUT_BLOCKED", Message: msg, Status: http.StatusConflict, Override: true, Errors: problems}
}

func newOrder(number string, userID uuid.UUID, in PlaceOrderInput, co *checkout) *model.Order {
	q, a := co.quote, co.address
	o := &model.Order{
		OrderNumber: number, UserID: userID, PaymentMethod: "cod", Source: in.Source, PlacedBy: in.PlacedBy,
		ShippingAddress: model.ShippingAddress{Name: a.Name, Phone: a.Phone, Line1: a.Line1, Line2: a.Line2,
			Landmark: a.Landmark, City: a.City, State: a.State, Pincode: a.Pincode},
		ShipStateCode: co.pincode.GSTStateCode, ItemCount: q.ItemCount, MRPTotalPaise: q.MRPTotalPaise,
		ItemDiscountPaise: q.ItemDiscountPaise, SubtotalPaise: q.SubtotalPaise, CouponDiscountPaise: q.CouponDiscountPaise,
		ShippingFeePaise: q.ShippingFeePaise, CODFeePaise: q.CODFeePaise, TaxableValuePaise: q.TaxableValuePaise,
		GSTPaise: q.GSTPaise, CGSTPaise: q.CGSTPaise, SGSTPaise: q.SGSTPaise, IGSTPaise: q.IGSTPaise,
		TotalPaise: q.TotalPaise, Charges: q.Charges,
	}
	if co.coupon != nil && q.CouponDiscountPaise > 0 {
		o.CouponID, o.CouponCode = &co.coupon.ID, &co.coupon.Code
	}
	return o
}

func orderItems(q *Quote) []model.OrderItem {
	items := make([]model.OrderItem, len(q.Lines))
	for i, l := range q.Lines {
		items[i] = model.OrderItem{VariantID: l.VariantID, ProductID: l.ProductID, Name: l.Name, SKU: l.SKU, Size: l.Size,
			Color: l.Color, ImageURL: l.ImageURL, HSNCode: l.HSNCode, IsReturnable: l.IsReturnable, Qty: l.Qty,
			MRPPaise: l.MRPPaise, UnitPricePaise: l.PricePaise, SubtotalPaise: l.SubtotalPaise,
			CouponDiscountPaise: l.CouponDiscountPaise, TaxableValuePaise: l.TaxableValuePaise, GSTRateBps: l.GSTRateBps,
			GSTPaise: l.GSTPaise, CGSTPaise: l.CGSTPaise, SGSTPaise: l.SGSTPaise, IGSTPaise: l.IGSTPaise, TotalPaise: l.TotalPaise}
	}
	return items
}

type ManualOrderInput struct {
	Phone          string
	Name           string
	Address        model.Address // delivery address; UserID is filled in
	Items          []CartItem
	CouponCode     string
	Source         string // phone or whatsapp
	IdempotencyKey string
}

// PlaceManual books an order taken on the phone or WhatsApp. The customer account is found by
// phone or created, and the address is reused when it matches one on file.
func (s *OrderService) PlaceManual(ctx context.Context, staff uuid.UUID, in ManualOrderInput) (*model.OrderDetail, error) {
	user, err := s.repos.Users.FindByPhone(ctx, in.Phone)
	if errors.Is(err, pgx.ErrNoRows) {
		user, err = s.repos.Users.CreateCustomer(ctx, in.Phone, &in.Name)
	}
	if err != nil {
		return nil, err
	}
	if prev, err := s.repos.Orders.FindByIdempotencyKey(ctx, user.ID, in.IdempotencyKey); err != nil || prev != nil {
		if err != nil {
			return nil, err
		}
		return s.AdminGet(ctx, prev.ID)
	}

	addresses, err := s.users.ListAddresses(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	var addressID uuid.UUID
	for _, a := range addresses {
		if a.Pincode == in.Address.Pincode && strings.EqualFold(strings.TrimSpace(a.Line1), strings.TrimSpace(in.Address.Line1)) {
			addressID = a.ID
			break
		}
	}
	if addressID == uuid.Nil {
		in.Address.UserID = user.ID
		saved, err := s.users.SaveAddress(ctx, &in.Address)
		if err != nil {
			return nil, err
		}
		addressID = saved.ID
	}
	d, err := s.Place(ctx, PlaceOrderInput{UserID: user.ID, AddressID: addressID, CouponCode: in.CouponCode,
		IdempotencyKey: in.IdempotencyKey, Items: in.Items, Source: in.Source, PlacedBy: &staff})
	if err != nil {
		return nil, err
	}
	return s.AdminGet(ctx, d.ID)
}

type TransitionInput struct {
	OrderID      uuid.UUID
	To           string
	Note         *string
	CourierName  *string
	AWB          *string
	TrackingURL  *string
	CancelReason *string
	Actor        *uuid.UUID
	Customer     bool // the actor is the order's customer (cancel only)
}

// Transition moves an order along its lifecycle and applies the side effects: restock on
// cancel and on RTO received, invoice on packing, COD paid and sold counts on delivery, and
// the customer's RTO count on RTO.
func (s *OrderService) Transition(ctx context.Context, in TransitionInput) (*model.OrderDetail, error) {
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		orders := s.repos.Orders.WithTx(tx)
		o, err := orders.Lock(ctx, in.OrderID)
		if err != nil || (in.Customer && (in.Actor == nil || o.UserID != *in.Actor)) {
			return notFound(orNoRows(err), "Order")
		}
		if in.Customer && (in.To != model.OrderCancelled || !customerCanCancel(o.Status)) {
			return errs.NewConflictError("CANCEL_CLOSED", "This order has been packed and can no longer be cancelled")
		}
		if !canMove(o.Status, in.To) {
			return errs.NewConflictError("INVALID_TRANSITION", "An order can't go from "+o.Status+" to "+in.To)
		}
		switch in.To {
		case model.OrderShipped:
			if blank(in.CourierName) || blank(in.AWB) {
				return errs.BadRequest("SHIPPING_DETAILS", "Enter the courier name and AWB number to mark it shipped")
			}
		case model.OrderCancelled:
			if blank(in.CancelReason) {
				if !in.Customer {
					return errs.BadRequest("CANCEL_REASON", "Enter a reason for cancelling")
				}
				reason := "Cancelled by customer"
				in.CancelReason = &reason
			}
		}
		if _, err := orders.Transition(ctx, o.ID, in.To, in.CourierName, in.AWB, in.TrackingURL, in.CancelReason); err != nil {
			return err
		}
		switch in.To {
		case model.OrderCancelled:
			if err := orders.Restock(ctx, o.ID); err != nil {
				return err
			}
			err = orders.DeleteRedemption(ctx, o.ID)
		case model.OrderRTOReceived:
			err = orders.Restock(ctx, o.ID)
		case model.OrderDelivered:
			err = orders.AddSold(ctx, o.ID)
		case model.OrderRTO:
			err = orders.AddRTO(ctx, o.UserID)
		case model.OrderPacked:
			// The invoice goes in the box, so it is issued when packed rather than at pickup. An
			// exchange replacement is no new sale: the original order's invoice covers it.
			if o.PaymentMethod == model.PaymentExchange {
				break
			}
			fy := financialYear(time.Now())
			var n int64
			if n, err = orders.NextDocNumber(ctx, "invoice", fy); err == nil {
				err = orders.InsertInvoice(ctx, o.ID, invoiceNumber(fy, n), fy)
			}
		}
		if err != nil {
			return err
		}
		return orders.InsertEvent(ctx, o.ID, &o.Status, in.To, in.Note, in.Actor)
	})
	if err != nil {
		return nil, err
	}
	d, err := s.detail(ctx, in.OrderID)
	if err != nil {
		return nil, err
	}
	s.notify(ctx, &d.Order)
	if in.Customer {
		return customerView(d), nil
	}
	return s.withCustomer(ctx, d)
}

func blank(s *string) bool { return s == nil || strings.TrimSpace(*s) == "" }

func orNoRows(err error) error {
	if err == nil {
		return pgx.ErrNoRows
	}
	return err
}

func (s *OrderService) detail(ctx context.Context, id uuid.UUID) (*model.OrderDetail, error) {
	o, err := s.repos.Orders.Get(ctx, id)
	if err != nil {
		return nil, notFound(err, "Order")
	}
	d := &model.OrderDetail{Order: *o, CanCancel: customerCanCancel(o.Status)}
	if d.Items, err = s.repos.Orders.Items(ctx, id); err != nil {
		return nil, err
	}
	if d.Events, err = s.repos.Orders.Events(ctx, id); err != nil {
		return nil, err
	}
	if d.Invoice, err = s.repos.Orders.Invoice(ctx, id); err != nil {
		return nil, err
	}
	return d, s.returnWindow(ctx, d)
}

// returnWindow fills returnUntil and each line's returnableQty while returns are open.
func (s *OrderService) returnWindow(ctx context.Context, d *model.OrderDetail) error {
	if d.Status != model.OrderDelivered {
		return nil
	}
	st, err := s.settings.Get(ctx)
	if err != nil {
		return err
	}
	until := returnUntil(&d.Order, st.Returns.WindowDays)
	if until == nil || time.Now().After(*until) {
		return nil
	}
	returned, err := s.repos.Returns.ReturnedQty(ctx, d.ID)
	if err != nil {
		return err
	}
	d.ReturnUntil = until
	for i, it := range d.Items {
		if it.IsReturnable {
			d.Items[i].ReturnableQty = it.Qty - returned[it.ID]
		}
	}
	return nil
}

// customerView hides staff-only notes.
func customerView(d *model.OrderDetail) *model.OrderDetail {
	d.AdminNotes = nil
	for i := range d.Events {
		d.Events[i].Note = nil
	}
	return d
}

func (s *OrderService) withCustomer(ctx context.Context, d *model.OrderDetail) (*model.OrderDetail, error) {
	u, err := s.repos.Users.FindByID(ctx, d.UserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if u != nil {
		d.Customer = &model.CustomerBrief{ID: u.ID, Phone: u.Phone, Name: u.Name, RTOCount: u.RTOCount}
	}
	return d, nil
}

// Get returns one of the customer's own orders.
func (s *OrderService) Get(ctx context.Context, userID, id uuid.UUID) (*model.OrderDetail, error) {
	d, err := s.detail(ctx, id)
	if err != nil {
		return nil, err
	}
	if d.UserID != userID {
		return nil, errs.NewNotFoundError("Order not found", true, nil)
	}
	return customerView(d), nil
}

func (s *OrderService) AdminGet(ctx context.Context, id uuid.UUID) (*model.OrderDetail, error) {
	d, err := s.detail(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.withCustomer(ctx, d)
}

func (s *OrderService) List(ctx context.Context, userID uuid.UUID, page, limit int) (*model.PaginatedResponse[model.OrderSummary], error) {
	page, limit, offset := paginate(page, limit, 20, 50)
	rows, err := s.repos.Orders.ListForUser(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, limit, total), nil
}

func (s *OrderService) AdminList(ctx context.Context, f repository.AdminOrderFilter, page, limit int) (*model.PaginatedResponse[model.AdminOrderRow], error) {
	page, f.Limit, f.Offset = paginate(page, limit, 50, 200)
	rows, err := s.repos.Orders.AdminList(ctx, f)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, f.Limit, total), nil
}

func (s *OrderService) SetNotes(ctx context.Context, id uuid.UUID, notes *string) (*model.OrderDetail, error) {
	if _, err := s.repos.Orders.SetNotes(ctx, id, notes); err != nil {
		return nil, notFound(err, "Order")
	}
	return s.AdminGet(ctx, id)
}

// notify tells the customer about statuses they care about; failures are logged, never returned.
func (s *OrderService) notify(ctx context.Context, o *model.Order) {
	text, ok := statusText[o.Status]
	if !ok {
		return
	}
	u, err := s.repos.Users.FindByID(ctx, o.UserID)
	if err != nil {
		s.server.Logger.Error().Err(err).Str("order", o.OrderNumber).Msg("order notice: load customer")
		return
	}
	s.Notify(context.WithoutCancel(ctx), OrderNotice{Phone: u.Phone, Email: u.Email, Name: u.Name,
		OrderNumber: o.OrderNumber, Status: text, TotalPaise: o.TotalPaise, TrackingURL: o.TrackingURL})
}

func (s *OrderService) enqueueNotice(ctx context.Context, n OrderNotice) {
	log := s.server.Logger.With().Str("order", n.OrderNumber).Str("status", n.Status).Logger()
	if s.server.Job == nil {
		log.Warn().Msg("order notice skipped: job service not running")
		return
	}
	if tmpl := s.server.Config.SMS.OrderStatusTemplateID; tmpl != "" {
		task, err := job.NewSMSTask(job.SMSPayload{Phone: n.Phone, TemplateID: tmpl,
			Vars: map[string]string{"order": n.OrderNumber, "status": n.Status}}, false)
		if err == nil {
			_, err = s.server.Job.Client.EnqueueContext(ctx, task)
		}
		if err != nil {
			log.Error().Err(err).Msg("enqueue order sms")
		}
	}
	if n.Email != nil && *n.Email != "" {
		p := job.OrderEmailPayload{To: *n.Email, OrderNumber: n.OrderNumber, Status: n.Status, Note: n.Note}
		if n.TotalPaise > 0 {
			p.Total = model.FormatRupees(n.TotalPaise)
		}
		if n.Name != nil {
			p.Name = *n.Name
		}
		if n.TrackingURL != nil {
			p.TrackingURL = *n.TrackingURL
		}
		task, err := job.NewOrderEmailTask(p)
		if err == nil {
			_, err = s.server.Job.Client.EnqueueContext(ctx, task)
		}
		if err != nil {
			log.Error().Err(err).Msg("enqueue order email")
		}
	}
}
