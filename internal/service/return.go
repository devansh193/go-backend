package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// ReturnService handles returns and exchanges of delivered orders: request, approval, reverse
// pickup, quality check, then either a manual UPI refund with a GST credit note or a free
// replacement order.
type ReturnService struct {
	server   *server.Server
	repos    *repository.Repositories
	orders   *OrderService
	settings *SettingsService
}

func NewReturnService(s *server.Server, repos *repository.Repositories, orders *OrderService, settings *SettingsService) *ReturnService {
	return &ReturnService{server: s, repos: repos, orders: orders, settings: settings}
}

// returnTransitions lists the staff moves. qc_passed then ends in refunded (Refund) or, for an
// exchange, exchanged (booked automatically at qc_passed).
var returnTransitions = map[string][]string{
	model.ReturnRequested:       {model.ReturnApproved, model.ReturnRejected},
	model.ReturnApproved:        {model.ReturnPickupScheduled, model.ReturnReceived}, // received: the customer sent it back themselves
	model.ReturnPickupScheduled: {model.ReturnReceived},
	model.ReturnReceived:        {model.ReturnQCPassed, model.ReturnQCFailed},
}

func canMoveReturn(from, to string) bool { return slices.Contains(returnTransitions[from], to) }

// returnUntil is when the order's return window closes; nil when it has none (not delivered,
// a replacement order, or returns switched off in settings).
func returnUntil(o *model.Order, windowDays int) *time.Time {
	if o.Status != model.OrderDelivered || o.DeliveredAt == nil || o.PaymentMethod == model.PaymentExchange || windowDays <= 0 {
		return nil
	}
	t := o.DeliveredAt.AddDate(0, 0, windowDays)
	return &t
}

// returnShare is what qty pieces of an order line were paid for, when already pieces of it were
// returned before. Shares are cut as f(already+qty) - f(already), so returning a line in parts
// adds up to exactly the line.
func returnShare(it model.OrderItem, already, qty int) model.ReturnItem {
	part := func(v int64) int64 {
		return v*int64(already+qty)/int64(it.Qty) - v*int64(already)/int64(it.Qty)
	}
	ri := model.ReturnItem{OrderItemID: it.ID, Qty: qty, CGSTPaise: part(it.CGSTPaise), SGSTPaise: part(it.SGSTPaise),
		IGSTPaise: part(it.IGSTPaise), TotalPaise: part(it.TotalPaise)}
	ri.TaxableValuePaise = ri.TotalPaise - ri.CGSTPaise - ri.SGSTPaise - ri.IGSTPaise
	return ri
}

func creditNoteNumber(fy string, n int64) string {
	return fmt.Sprintf("CN/%s/%06d", fy, n)
}

type ReturnItemInput struct {
	OrderItemID       uuid.UUID
	Qty               int
	ExchangeVariantID *uuid.UUID // exchanges: the size or colour wanted instead
}

type ReturnRequestInput struct {
	UserID, OrderID uuid.UUID
	Type, Reason    string
	Comment         *string
	Photos          []string
	RefundUPIID     *string
	Items           []ReturnItemInput
}

// Request opens a return or exchange on a delivered order, inside the return window.
func (s *ReturnService) Request(ctx context.Context, in ReturnRequestInput) (*model.ReturnDetail, error) {
	if err := s.checkPhotos(in.Photos); err != nil {
		return nil, err
	}
	if in.Type == model.ReturnTypeReturn && blank(in.RefundUPIID) {
		return nil, errs.BadRequest("REFUND_UPI", "Enter the UPI ID your refund should go to")
	}
	st, err := s.settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	err = pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		orders, rets := s.repos.Orders.WithTx(tx), s.repos.Returns.WithTx(tx)
		// Locking the order serialises its returns, so the quantity check below is race-free.
		o, err := orders.Lock(ctx, in.OrderID)
		if err != nil || o.UserID != in.UserID {
			return notFound(orNoRows(err), "Order")
		}
		if err := returnClosed(o, returnUntil(o, st.Returns.WindowDays)); err != nil {
			return err
		}
		if open, err := rets.HasOpen(ctx, o.ID); err != nil || open {
			if err != nil {
				return err
			}
			return errs.NewConflictError("RETURN_OPEN", "You already have a return request for this order. We'll review it shortly")
		}
		items, err := orders.Items(ctx, o.ID)
		if err != nil {
			return err
		}
		returned, err := rets.ReturnedQty(ctx, o.ID)
		if err != nil {
			return err
		}
		lines, err := s.returnLines(ctx, tx, in, items, returned)
		if err != nil {
			return err
		}
		number, err := rets.NextNumber(ctx)
		if err != nil {
			return err
		}
		ret := &model.Return{ReturnNumber: number, OrderID: o.ID, UserID: o.UserID, Type: in.Type, Reason: in.Reason,
			Comment: in.Comment, Photos: in.Photos, RefundUPIID: in.RefundUPIID}
		if ret.Photos == nil {
			ret.Photos = []string{}
		}
		for _, l := range lines {
			ret.RefundAmountPaise += l.TotalPaise
		}
		if id, err = rets.Insert(ctx, ret); err != nil {
			return err
		}
		if err := rets.InsertItems(ctx, id, lines); err != nil {
			return err
		}
		return rets.InsertEvent(ctx, id, nil, model.ReturnRequested, nil, &in.UserID)
	})
	if err != nil {
		return nil, err
	}
	d, err := s.detail(ctx, id)
	if err != nil {
		return nil, err
	}
	s.notify(ctx, d)
	return customerReturn(d), nil
}

func returnClosed(o *model.Order, until *time.Time) error {
	switch {
	case o.PaymentMethod == model.PaymentExchange:
		return errs.NewConflictError("RETURN_CLOSED", "Exchanged items can't be returned or exchanged again")
	case o.Status != model.OrderDelivered:
		return errs.NewConflictError("RETURN_CLOSED", "Returns open once the order is delivered")
	case until == nil:
		return errs.NewConflictError("RETURN_CLOSED", "This order can't be returned")
	case time.Now().After(*until):
		return errs.NewConflictError("RETURN_CLOSED", "Returns for this order closed on "+until.In(ist).Format("02 Jan 2006"))
	}
	return nil
}

// returnLines checks each requested line and prices it.
func (s *ReturnService) returnLines(ctx context.Context, tx pgx.Tx, in ReturnRequestInput, items []model.OrderItem,
	returned map[uuid.UUID]int) ([]model.ReturnItem, error) {
	byID := map[uuid.UUID]model.OrderItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	variants := map[uuid.UUID]model.CartLine{}
	var ids []uuid.UUID
	for _, r := range in.Items {
		if r.ExchangeVariantID != nil {
			ids = append(ids, *r.ExchangeVariantID)
		}
	}
	if len(ids) > 0 {
		vs, err := s.repos.Cart.WithTx(tx).LinesFor(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, v := range vs {
			variants[v.VariantID] = v
		}
	}

	var lines []model.ReturnItem
	var problems []errs.FieldError
	seen := map[uuid.UUID]bool{}
	for _, r := range in.Items {
		bad := func(msg string) {
			problems = append(problems, errs.FieldError{Field: r.OrderItemID.String(), Error: msg})
		}
		it, ok := byID[r.OrderItemID]
		left := it.Qty - returned[it.ID]
		switch {
		case !ok:
			bad("isn't in this order")
			continue
		case seen[it.ID]:
			bad(it.Name + " is listed twice")
			continue
		case !it.IsReturnable:
			bad(it.Name + " can't be returned")
			continue
		case left == 0:
			bad(it.Name + " is already being returned")
			continue
		case r.Qty > left:
			bad(fmt.Sprintf("Only %d of %s can be returned", left, it.Name))
			continue
		}
		seen[it.ID] = true
		line := returnShare(it, returned[it.ID], r.Qty)
		if in.Type == model.ReturnTypeExchange {
			var v model.CartLine
			if r.ExchangeVariantID != nil {
				v, ok = variants[*r.ExchangeVariantID]
			}
			switch {
			case r.ExchangeVariantID == nil:
				bad("Pick the size or colour you want instead of " + it.Name)
			case !ok || v.ProductID != it.ProductID || v.VariantID == it.VariantID:
				bad(it.Name + " can only be exchanged for another size or colour of the same product")
			case !v.Available || v.Stock < r.Qty:
				bad(v.Size + " / " + v.Color + " is sold out")
			}
			line.ExchangeVariantID = r.ExchangeVariantID
		} else if r.ExchangeVariantID != nil {
			bad("exchangeVariantId is only for exchanges")
		}
		lines = append(lines, line)
	}
	if len(problems) > 0 {
		return nil, &errs.HTTPError{Code: "RETURN_INVALID", Message: problems[0].Error, Status: http.StatusBadRequest,
			Override: true, Errors: problems}
	}
	return lines, nil
}

func (s *ReturnService) checkPhotos(urls []string) error {
	return checkUploads(s.server, "returns", urls)
}

// checkUploads accepts only images uploaded through POST /uploads/presign for that purpose.
func checkUploads(srv *server.Server, folder string, urls []string) error {
	base := strings.TrimRight(srv.Config.Storage.PublicBaseURL, "/")
	for _, u := range urls {
		if base == "" || !strings.HasPrefix(u, base+"/"+folder+"/") {
			return errs.BadRequest("PHOTO_URL", "Please upload the photos again")
		}
	}
	return nil
}

type ReturnTransitionInput struct {
	ID              uuid.UUID
	To              string
	Note            *string // staff only
	RejectionReason *string // shown to the customer; needed for rejected and qc_failed
	ReverseCourier  *string // needed for pickup_scheduled
	ReverseAWB      *string
	Actor           *uuid.UUID
}

// Transition moves a return along. qc_passed puts the pieces back in stock and, for an exchange,
// books the replacement order.
func (s *ReturnService) Transition(ctx context.Context, in ReturnTransitionInput) (*model.ReturnDetail, error) {
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		rets := s.repos.Returns.WithTx(tx)
		r, err := rets.Lock(ctx, in.ID)
		if err != nil {
			return notFound(err, "Return")
		}
		if !canMoveReturn(r.Status, in.To) {
			return errs.NewConflictError("INVALID_TRANSITION", "A return can't go from "+r.Status+" to "+in.To)
		}
		var upd repository.ReturnUpdate
		switch in.To {
		case model.ReturnPickupScheduled:
			if blank(in.ReverseCourier) || blank(in.ReverseAWB) {
				return errs.BadRequest("PICKUP_DETAILS", "Enter the courier name and AWB number of the pickup")
			}
			upd.ReverseCourier, upd.ReverseAWB = in.ReverseCourier, in.ReverseAWB
		case model.ReturnRejected, model.ReturnQCFailed:
			if blank(in.RejectionReason) {
				return errs.BadRequest("REJECTION_REASON", "Enter a reason for the customer")
			}
			upd.RejectionReason = in.RejectionReason
		}
		if err := rets.SetStatus(ctx, r.ID, in.To, upd); err != nil {
			return err
		}
		if err := rets.InsertEvent(ctx, r.ID, &r.Status, in.To, in.Note, in.Actor); err != nil {
			return err
		}
		if in.To != model.ReturnQCPassed {
			return nil
		}
		if err := rets.Restock(ctx, r.ID); err != nil {
			return err
		}
		// ponytail: restock and the exchange's stock take lock variants in two id-ordered passes, so a
		// checkout racing on both variants can deadlock; Postgres aborts one side and staff retry.
		if r.Type == model.ReturnTypeExchange {
			return s.exchange(ctx, tx, r, in.Actor)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.afterChange(ctx, in.ID)
}

var errSoldOut = errors.New("exchange variant sold out")

// exchange books the free replacement order. If a wanted size sold out since the request, nothing
// is booked and the return waits at qc_passed for a refund instead.
func (s *ReturnService) exchange(ctx context.Context, tx pgx.Tx, r *model.Return, actor *uuid.UUID) error {
	// A savepoint, so a sold-out size undoes only the stock taken here.
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		orders, rets := s.repos.Orders.WithTx(sp), s.repos.Returns.WithTx(sp)
		items, err := rets.Items(ctx, r.ID)
		if err != nil {
			return err
		}
		o, err := orders.Get(ctx, r.OrderID)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(items))
		for i, it := range items {
			ids[i] = *it.ExchangeVariantID
		}
		vs, err := s.repos.Cart.WithTx(sp).LinesFor(ctx, ids)
		if err != nil {
			return err
		}
		variants := map[uuid.UUID]model.CartLine{}
		for _, v := range vs {
			variants[v.VariantID] = v
		}
		// Same lock order as checkout: variant id.
		sort.Slice(items, func(i, j int) bool { return items[i].ExchangeVariantID.String() < items[j].ExchangeVariantID.String() })
		lines := make([]model.OrderItem, 0, len(items))
		count := 0
		for _, it := range items {
			v, ok := variants[*it.ExchangeVariantID]
			if !ok || !v.Available {
				return errSoldOut
			}
			took, err := orders.TakeStock(ctx, v.VariantID, it.Qty)
			if err != nil {
				return err
			}
			if !took {
				return errSoldOut
			}
			lines = append(lines, model.OrderItem{VariantID: v.VariantID, ProductID: v.ProductID, Name: v.Name, SKU: v.SKU,
				Size: v.Size, Color: v.Color, ImageURL: v.ImageURL, HSNCode: v.HSNCode, Qty: it.Qty, MRPPaise: v.MRPPaise})
			count += it.Qty
		}
		number, err := orders.NextOrderNumber(ctx)
		if err != nil {
			return err
		}
		saved, err := orders.Insert(ctx, &model.Order{OrderNumber: number, UserID: o.UserID,
			PaymentMethod: model.PaymentExchange, Source: o.Source, PlacedBy: actor, ShippingAddress: o.ShippingAddress,
			ShipStateCode: o.ShipStateCode, ItemCount: count, Charges: []model.Charge{}}, "exchange:"+r.ID.String())
		if err != nil {
			return err
		}
		if err := orders.InsertItems(ctx, saved.ID, lines); err != nil {
			return err
		}
		note := "Exchange for " + r.ReturnNumber
		placed := model.OrderPlaced
		if err := orders.InsertEvent(ctx, saved.ID, nil, placed, &note, actor); err != nil {
			return err
		}
		// Nothing to collect, so it skips the COD confirmation call.
		if _, err := orders.Transition(ctx, saved.ID, model.OrderConfirmed, nil, nil, nil, nil); err != nil {
			return err
		}
		if err := orders.InsertEvent(ctx, saved.ID, &placed, model.OrderConfirmed, &note, actor); err != nil {
			return err
		}
		if err := rets.SetStatus(ctx, r.ID, model.ReturnExchanged, repository.ReturnUpdate{ReplacementOrderID: &saved.ID}); err != nil {
			return err
		}
		passed, booked := model.ReturnQCPassed, "Replacement order "+number
		return rets.InsertEvent(ctx, r.ID, &passed, model.ReturnExchanged, &booked, actor)
	})
	if errors.Is(err, errSoldOut) {
		return nil
	}
	return err
}

type RefundInput struct {
	ID    uuid.UUID
	UTR   string  // UPI transaction reference of the payout
	UPIID *string // overrides the UPI ID the customer gave
	Actor *uuid.UUID
}

// Refund records the manual UPI payout of a passed return and issues its credit note. When every
// piece of the order has been refunded, the order is marked refunded.
func (s *ReturnService) Refund(ctx context.Context, in RefundInput) (*model.ReturnDetail, error) {
	err := pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		rets, orders := s.repos.Returns.WithTx(tx), s.repos.Orders.WithTx(tx)
		r, err := rets.Lock(ctx, in.ID)
		if err != nil {
			return notFound(err, "Return")
		}
		if r.Status != model.ReturnQCPassed {
			return errs.NewConflictError("REFUND_NOT_READY", "Refund once the returned items pass quality check")
		}
		upi := in.UPIID
		if blank(upi) {
			upi = r.RefundUPIID
		}
		if blank(upi) {
			return errs.BadRequest("REFUND_UPI", "Enter the customer's UPI ID")
		}
		fy := financialYear(time.Now())
		n, err := orders.NextDocNumber(ctx, "credit_note", fy)
		if err != nil {
			return err
		}
		if err := rets.InsertCreditNote(ctx, r.ID, creditNoteNumber(fy, n), fy); err != nil {
			return err
		}
		utr := strings.TrimSpace(in.UTR)
		if err := rets.SetStatus(ctx, r.ID, model.ReturnRefunded, repository.ReturnUpdate{RefundUTR: &utr, RefundUPIID: upi}); err != nil {
			return err
		}
		if err := rets.InsertEvent(ctx, r.ID, &r.Status, model.ReturnRefunded, nil, in.Actor); err != nil {
			return err
		}
		full, err := rets.FullyRefunded(ctx, r.OrderID)
		if err != nil || !full {
			return err
		}
		return orders.SetPaymentStatus(ctx, r.OrderID, "refunded")
	})
	if err != nil {
		return nil, err
	}
	return s.afterChange(ctx, in.ID)
}

func (s *ReturnService) afterChange(ctx context.Context, id uuid.UUID) (*model.ReturnDetail, error) {
	d, err := s.AdminGet(ctx, id)
	if err != nil {
		return nil, err
	}
	s.notify(ctx, d)
	return d, nil
}

func (s *ReturnService) detail(ctx context.Context, id uuid.UUID) (*model.ReturnDetail, error) {
	r, err := s.repos.Returns.Get(ctx, id)
	if err != nil {
		return nil, notFound(err, "Return")
	}
	d := &model.ReturnDetail{Return: *r}
	if d.Items, err = s.repos.Returns.Items(ctx, id); err != nil {
		return nil, err
	}
	if d.Events, err = s.repos.Returns.Events(ctx, id); err != nil {
		return nil, err
	}
	d.CreditNote, err = s.repos.Returns.CreditNote(ctx, id)
	return d, err
}

// customerReturn hides staff notes.
func customerReturn(d *model.ReturnDetail) *model.ReturnDetail {
	for i := range d.Events {
		d.Events[i].Note = nil
	}
	return d
}

// Get returns one of the customer's own returns.
func (s *ReturnService) Get(ctx context.Context, userID, id uuid.UUID) (*model.ReturnDetail, error) {
	d, err := s.detail(ctx, id)
	if err != nil {
		return nil, err
	}
	if d.UserID != userID {
		return nil, errs.NewNotFoundError("Return not found", true, nil)
	}
	return customerReturn(d), nil
}

func (s *ReturnService) AdminGet(ctx context.Context, id uuid.UUID) (*model.ReturnDetail, error) {
	d, err := s.detail(ctx, id)
	if err != nil {
		return nil, err
	}
	u, err := s.repos.Users.FindByID(ctx, d.UserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if u != nil {
		d.Customer = &model.CustomerBrief{ID: u.ID, Phone: u.Phone, Name: u.Name, RTOCount: u.RTOCount}
	}
	return d, nil
}

func (s *ReturnService) List(ctx context.Context, userID uuid.UUID, page, limit int) (*model.PaginatedResponse[model.ReturnRow], error) {
	page, limit, offset := paginate(page, limit, 20, 50)
	rows, err := s.repos.Returns.ListForUser(ctx, userID, limit, offset)
	return returnPage(rows, page, limit, err)
}

func (s *ReturnService) AdminList(ctx context.Context, f repository.AdminReturnFilter, page, limit int) (*model.PaginatedResponse[model.ReturnRow], error) {
	page, f.Limit, f.Offset = paginate(page, limit, 50, 200)
	rows, err := s.repos.Returns.AdminList(ctx, f)
	return returnPage(rows, page, f.Limit, err)
}

func returnPage(rows []model.ReturnRow, page, limit int, err error) (*model.PaginatedResponse[model.ReturnRow], error) {
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, limit, total), nil
}

// returnStatusText completes "Your Reet order RT100001 is …" (also the SMS, so each fits a
// 30-character DLT variable).
var returnStatusText = map[string]string{
	model.ReturnRequested:       "being reviewed for return",
	model.ReturnApproved:        "approved for return",
	model.ReturnRejected:        "not eligible for return",
	model.ReturnPickupScheduled: "scheduled for return pickup",
	model.ReturnReceived:        "back at our warehouse",
	model.ReturnQCPassed:        "approved for refund",
	model.ReturnQCFailed:        "rejected after quality check",
	model.ReturnRefunded:        "refunded",
	model.ReturnExchanged:       "exchanged",
}

// notify tells the customer where their return is; failures are logged, never returned.
func (s *ReturnService) notify(ctx context.Context, d *model.ReturnDetail) {
	text, ok := returnStatusText[d.Status]
	if !ok {
		return
	}
	u, err := s.repos.Users.FindByID(ctx, d.UserID)
	if err != nil {
		s.server.Logger.Error().Err(err).Str("return", d.ReturnNumber).Msg("return notice: load customer")
		return
	}
	replacement := ""
	if d.ReplacementOrderID != nil {
		if o, err := s.repos.Orders.Get(ctx, *d.ReplacementOrderID); err == nil {
			replacement = o.OrderNumber
		}
	}
	s.orders.Notify(context.WithoutCancel(ctx), OrderNotice{Phone: u.Phone, Email: u.Email, Name: u.Name,
		OrderNumber: d.OrderNumber, Status: text, Note: returnNote(d, replacement)})
}

func returnNote(d *model.ReturnDetail, replacement string) string {
	amount := model.FormatRupees(d.RefundAmountPaise)
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	switch d.Status {
	case model.ReturnRequested:
		return "We've received request " + d.ReturnNumber + " and will review it shortly."
	case model.ReturnApproved:
		return "Request " + d.ReturnNumber + " is approved. We'll arrange a pickup and send you the details."
	case model.ReturnRejected, model.ReturnQCFailed:
		return "Reason: " + str(d.RejectionReason)
	case model.ReturnPickupScheduled:
		return "Pickup by " + str(d.ReverseCourier) + " (AWB " + str(d.ReverseAWB) + "). Please keep the items packed with their tags on."
	case model.ReturnReceived:
		return "We'll check the items and update you."
	case model.ReturnQCPassed:
		if d.Type == model.ReturnTypeExchange {
			if d.RefundUPIID == nil {
				return "The size you picked sold out, so we'll refund " + amount + " instead. Our team will call you for your UPI ID."
			}
			return "The size you picked sold out, so we'll refund " + amount + " to " + *d.RefundUPIID + " instead."
		}
		return "Your refund of " + amount + " to " + str(d.RefundUPIID) + " is on its way."
	case model.ReturnRefunded:
		return amount + " sent to " + str(d.RefundUPIID) + ". UPI reference (UTR): " + str(d.RefundUTR) + "."
	case model.ReturnExchanged:
		return "Your replacement, order " + replacement + ", will ship soon."
	}
	return ""
}

type creditNoteDoc struct {
	*model.ReturnDetail
	Order                                              *model.Order
	Invoice                                            *model.Invoice
	Store                                              model.StoreSettings
	Interstate                                         bool
	TaxableValuePaise, CGSTPaise, SGSTPaise, IGSTPaise int64
}

// CreditNoteHTML renders the GST credit note of a refunded return. userID limits it to the
// customer's own returns; nil is staff.
func (s *ReturnService) CreditNoteHTML(ctx context.Context, userID *uuid.UUID, id uuid.UUID) ([]byte, error) {
	d, err := s.detail(ctx, id)
	if err != nil {
		return nil, err
	}
	if userID != nil && d.UserID != *userID {
		return nil, errs.NewNotFoundError("Return not found", true, nil)
	}
	if d.CreditNote == nil {
		return nil, errs.NewNotFoundError("The credit note is issued once the refund is sent", true, nil)
	}
	o, err := s.repos.Orders.Get(ctx, d.OrderID)
	if err != nil {
		return nil, err
	}
	inv, err := s.repos.Orders.Invoice(ctx, d.OrderID)
	if err != nil {
		return nil, err
	}
	st, err := s.settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	doc := creditNoteDoc{ReturnDetail: d, Order: o, Invoice: inv, Store: st.Store, Interstate: o.IGSTPaise > 0}
	for _, it := range d.Items {
		doc.TaxableValuePaise += it.TaxableValuePaise
		doc.CGSTPaise += it.CGSTPaise
		doc.SGSTPaise += it.SGSTPaise
		doc.IGSTPaise += it.IGSTPaise
	}
	var b bytes.Buffer
	if err := creditNoteTmpl.ExecuteTemplate(&b, "credit_note.html", doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
