package service

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"time"

	"github.com/google/uuid"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/templates"
)

var printFuncs = template.FuncMap{
	"rupees": model.FormatRupees,
	"pct": func(bps int64) string {
		if bps%100 == 0 {
			return fmt.Sprintf("%d%%", bps/100)
		}
		return fmt.Sprintf("%.2f%%", float64(bps)/100)
	},
	"date": func(t time.Time) string { return t.In(ist).Format("02 Jan 2006") },
	"inc":  func(i int) int { return i + 1 },
}

var (
	printTmpl = template.Must(template.New("print.html").Funcs(printFuncs).ParseFS(templates.FS, "invoices/print.html"))
	// The credit note borrows the "address" block from print.html.
	creditNoteTmpl = template.Must(template.New("credit_note.html").Funcs(printFuncs).
			ParseFS(templates.FS, "invoices/credit_note.html", "invoices/print.html"))
)

type printDoc struct {
	*model.OrderDetail
	Store       model.StoreSettings
	Interstate  bool
	ShowInvoice bool
	ShowSlip    bool
}

func (s *OrderService) render(ctx context.Context, orders []*model.OrderDetail, invoice, slip bool) ([]byte, error) {
	st, err := s.settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	docs := make([]printDoc, len(orders))
	for i, d := range orders {
		docs[i] = printDoc{OrderDetail: d, Store: st.Store, Interstate: d.IGSTPaise > 0, ShowInvoice: invoice, ShowSlip: slip}
	}
	var b bytes.Buffer
	if err := printTmpl.Execute(&b, docs); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// InvoiceHTML is the customer's printable invoice, available once the order is packed.
func (s *OrderService) InvoiceHTML(ctx context.Context, userID, id uuid.UUID) ([]byte, error) {
	d, err := s.Get(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if d.PaymentMethod == model.PaymentExchange {
		return nil, errs.NewNotFoundError("A replacement order has no invoice of its own: the original order's invoice covers it", true, nil)
	}
	if d.Invoice == nil || d.Status == model.OrderCancelled {
		return nil, errs.NewNotFoundError("Your invoice will be ready once the order is packed", true, nil)
	}
	return s.render(ctx, []*model.OrderDetail{d}, true, false)
}

// PrintHTML is the warehouse batch: each order's invoice (once issued) and packing slip.
func (s *OrderService) PrintHTML(ctx context.Context, ids []uuid.UUID) ([]byte, error) {
	orders := make([]*model.OrderDetail, 0, len(ids))
	for _, id := range ids {
		d, err := s.detail(ctx, id)
		if err != nil {
			return nil, err
		}
		orders = append(orders, d)
	}
	return s.render(ctx, orders, true, true)
}
