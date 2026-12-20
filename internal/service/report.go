package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/google/uuid"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// ReportService builds the dashboard, reports, GST exports and the audit log view.
type ReportService struct {
	server *server.Server
	repos  *repository.Repositories
}

// DateRange is whole IST days from First to Last, inclusive.
type DateRange struct {
	First, Last string    // YYYY-MM-DD
	From, To    time.Time // instants: start of First, start of the day after Last
}

const day = 24 * time.Hour

// NewDateRange reads from/to (YYYY-MM-DD, IST). Empty from is the first of this month, empty to
// is today; at most 366 days.
func NewDateRange(from, to string, now time.Time) (DateRange, error) {
	now = now.In(ist)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, ist)
	first, last := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, ist), today
	var err error
	if from != "" {
		if first, err = time.ParseInLocation(time.DateOnly, from, ist); err != nil {
			return DateRange{}, errs.BadRequest("DATE_RANGE", "from must be a date like 2026-04-01")
		}
	}
	if to != "" {
		if last, err = time.ParseInLocation(time.DateOnly, to, ist); err != nil {
			return DateRange{}, errs.BadRequest("DATE_RANGE", "to must be a date like 2026-04-30")
		}
	}
	if last.Before(first) {
		return DateRange{}, errs.BadRequest("DATE_RANGE", "to must not be before from")
	}
	if last.Sub(first) > 365*day {
		return DateRange{}, errs.BadRequest("DATE_RANGE", "Pick at most a year")
	}
	return DateRange{First: first.Format(time.DateOnly), Last: last.Format(time.DateOnly),
		From: first, To: last.AddDate(0, 0, 1)}, nil
}

func pct(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return math.Round(float64(n)*1000/float64(d)) / 10
}

func period(days []model.SalesDay) model.SalesPeriod {
	var p model.SalesPeriod
	for _, d := range days {
		p.Orders += d.Orders
		p.GrossPaise += d.TotalPaise
	}
	if p.Orders > 0 {
		p.AvgOrderPaise = p.GrossPaise / int64(p.Orders)
	}
	return p
}

// Dashboard: sales for today, 7 and 30 days, the work waiting in each queue and the RTO rate.
func (s *ReportService) Dashboard(ctx context.Context, now time.Time) (*model.Dashboard, error) {
	r, _ := NewDateRange(now.In(ist).AddDate(0, 0, -29).Format(time.DateOnly), "", now)
	days, err := s.repos.Reports.SalesDays(ctx, r.From, r.To, r.First, r.Last)
	if err != nil {
		return nil, err
	}
	q, err := s.repos.Reports.Queues(ctx)
	if err != nil {
		return nil, err
	}
	rto, err := s.repos.Reports.RTO(ctx, now.Add(-30*day), now, "", 1)
	if err != nil {
		return nil, err
	}
	d := &model.Dashboard{Queues: *q, Daily: make([]model.DayPoint, len(days)), GeneratedAt: now,
		Today: period(days[len(days)-1:]), Last7Days: period(days[len(days)-7:]), Last30Days: period(days)}
	for i, x := range days {
		d.Daily[i] = model.DayPoint{Date: x.Date, Orders: x.Orders, GrossPaise: x.TotalPaise}
	}
	if len(rto) > 0 {
		d.RTORatePct = pct(rto[0].RTO, rto[0].Shipped)
	}
	return d, nil
}

func (s *ReportService) Sales(ctx context.Context, r DateRange) (*model.SalesReport, error) {
	days, err := s.repos.Reports.SalesDays(ctx, r.From, r.To, r.First, r.Last)
	if err != nil {
		return nil, err
	}
	rep := &model.SalesReport{From: r.First, To: r.Last, Days: days}
	t := &rep.Totals
	for _, d := range days {
		t.Orders += d.Orders
		t.Units += d.Units
		t.MRPPaise += d.MRPPaise
		t.ItemDiscountPaise += d.ItemDiscountPaise
		t.CouponDiscountPaise += d.CouponDiscountPaise
		t.FeesPaise += d.FeesPaise
		t.GSTPaise += d.GSTPaise
		t.TotalPaise += d.TotalPaise
		t.Cancelled += d.Cancelled
	}
	t.Date = "total"
	return rep, nil
}

func (s *ReportService) Products(ctx context.Context, r DateRange) (*model.ProductReport, error) {
	rows, err := s.repos.Reports.ProductSales(ctx, r.From, r.To)
	for i := range rows {
		rows[i].ReturnRatePct = pct(rows[i].ReturnedUnits, rows[i].Units)
	}
	return &model.ProductReport{From: r.First, To: r.Last, Products: rows}, err
}

func (s *ReportService) Returns(ctx context.Context, r DateRange) (*model.ReturnReport, error) {
	t, err := s.repos.Reports.ReturnTotals(ctx, r.From, r.To)
	if err != nil {
		return nil, err
	}
	reasons, err := s.repos.Reports.ReturnReasons(ctx, r.From, r.To)
	return &model.ReturnReport{From: r.First, To: r.Last, Returns: t.Returns, Exchanges: t.Exchanges, Rejected: t.Rejected,
		UnitsReturned: t.UnitsReturned, UnitsSold: t.UnitsSold, ReturnRatePct: pct(t.UnitsReturned, t.UnitsSold),
		RefundedPaise: t.RefundedPaise, ByReason: reasons}, err
}

// RTO groups orders shipped in the range by courier and by pincode.
func (s *ReportService) RTO(ctx context.Context, r DateRange) (*model.RTOReport, error) {
	rep := &model.RTOReport{From: r.First, To: r.Last}
	total, err := s.repos.Reports.RTO(ctx, r.From, r.To, "", 1)
	if err != nil {
		return nil, err
	}
	if rep.ByCourier, err = s.repos.Reports.RTO(ctx, r.From, r.To, "courier", 100); err != nil {
		return nil, err
	}
	if rep.ByPincode, err = s.repos.Reports.RTO(ctx, r.From, r.To, "pincode", 50); err != nil {
		return nil, err
	}
	rep.Total = model.RTORow{Key: "all"}
	if len(total) > 0 {
		rep.Total = total[0]
	}
	for _, rows := range [][]model.RTORow{rep.ByCourier, rep.ByPincode} {
		for i := range rows {
			rows[i].RatePct = pct(rows[i].RTO, rows[i].Shipped)
		}
	}
	rep.Total.RatePct = pct(rep.Total.RTO, rep.Total.Shipped)
	return rep, nil
}

// ---- GST exports (CSV, amounts in rupees) ----

func rupees(p int64) string {
	sign := ""
	if p < 0 {
		sign, p = "-", -p
	}
	return fmt.Sprintf("%s%d.%02d", sign, p/100, p%100)
}

func rate(bps int) string { return strconv.FormatFloat(float64(bps)/100, 'f', -1, 64) }

func writeCSV(rows [][]string) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	if err := w.WriteAll(rows); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// SalesRegister lists every line of every invoice issued in the range, fees included. Invoices
// of orders cancelled after packing are listed with status cancelled.
func (s *ReportService) SalesRegister(ctx context.Context, r DateRange) ([]byte, error) {
	lines, err := s.repos.Reports.InvoiceLines(ctx, r.From, r.To)
	if err != nil {
		return nil, err
	}
	rows := [][]string{{"Invoice number", "Invoice date", "Order number", "Order status", "Customer", "Place of supply",
		"HSN", "Description", "Qty", "GST rate %", "Taxable value", "CGST", "SGST", "IGST", "Total"}}
	for _, l := range lines {
		rows = append(rows, []string{l.DocNumber, l.DocDate, l.OrderNumber, l.OrderStatus, l.Customer, placeOfSupply(l.StateCode),
			l.HSN, l.Description, strconv.Itoa(l.Qty), rate(l.RateBps), rupees(l.Taxable), rupees(l.CGST), rupees(l.SGST),
			rupees(l.IGST), rupees(l.Total)})
	}
	return writeCSV(rows)
}

// CreditNoteRegister lists every returned line of credit notes issued in the range.
func (s *ReportService) CreditNoteRegister(ctx context.Context, r DateRange) ([]byte, error) {
	lines, err := s.repos.Reports.CreditNoteLines(ctx, r.From, r.To)
	if err != nil {
		return nil, err
	}
	rows := [][]string{{"Credit note number", "Credit note date", "Original invoice", "Invoice date", "Order number",
		"Return number", "Customer", "Place of supply", "HSN", "Description", "Qty", "GST rate %", "Taxable value",
		"CGST", "SGST", "IGST", "Total"}}
	for _, l := range lines {
		rows = append(rows, []string{l.DocNumber, l.DocDate, l.RefDoc, l.RefDate, l.OrderNumber, l.ReturnNumber, l.Customer,
			placeOfSupply(l.StateCode), l.HSN, l.Description, strconv.Itoa(l.Qty), rate(l.RateBps), rupees(l.Taxable),
			rupees(l.CGST), rupees(l.SGST), rupees(l.IGST), rupees(l.Total)})
	}
	return writeCSV(rows)
}

type gstSum struct {
	qty                              int
	taxable, cgst, sgst, igst, total int64
}

func (g *gstSum) add(l repository.GSTLine, sign int) {
	g.qty += sign * l.Qty
	s := int64(sign)
	g.taxable += s * l.Taxable
	g.cgst += s * l.CGST
	g.sgst += s * l.SGST
	g.igst += s * l.IGST
	g.total += s * l.Total
}

// netLines is invoice lines of orders not cancelled, minus credit-note lines, both by document
// date in the range: what GSTR-1 reports for the period.
func (s *ReportService) netLines(ctx context.Context, r DateRange, key func(repository.GSTLine) string) (map[string]*gstSum, []string, map[string]repository.GSTLine, error) {
	inv, err := s.repos.Reports.InvoiceLines(ctx, r.From, r.To)
	if err != nil {
		return nil, nil, nil, err
	}
	cns, err := s.repos.Reports.CreditNoteLines(ctx, r.From, r.To)
	if err != nil {
		return nil, nil, nil, err
	}
	sums, sample := map[string]*gstSum{}, map[string]repository.GSTLine{}
	var keys []string
	add := func(l repository.GSTLine, sign int) {
		k := key(l)
		if sums[k] == nil {
			sums[k], sample[k] = &gstSum{}, l
			keys = append(keys, k)
		}
		sums[k].add(l, sign)
	}
	for _, l := range inv {
		if l.OrderStatus != model.OrderCancelled {
			add(l, 1)
		}
	}
	for _, l := range cns {
		add(l, -1)
	}
	sort.Strings(keys)
	return sums, keys, sample, nil
}

// B2CS is GSTR-1 table 7 in the GST offline tool's b2cs layout: taxable value by place of supply
// and rate, net of credit notes. Every sale is to a consumer and a COD order stays far below the
// B2CL invoice limit, so all of it is B2CS.
func (s *ReportService) B2CS(ctx context.Context, r DateRange) ([]byte, error) {
	sums, keys, sample, err := s.netLines(ctx, r, func(l repository.GSTLine) string {
		return fmt.Sprintf("%s|%05d", l.StateCode, l.RateBps)
	})
	if err != nil {
		return nil, err
	}
	rows := [][]string{{"Type", "Place Of Supply", "Rate", "Applicable % of Tax Rate", "Taxable Value", "Cess Amount", "E-Commerce GSTIN"}}
	for _, k := range keys {
		l := sample[k]
		rows = append(rows, []string{"OE", placeOfSupply(l.StateCode), rate(l.RateBps), "", rupees(sums[k].taxable), "", ""})
	}
	return writeCSV(rows)
}

// HSNSummary is GSTR-1 table 12 (B2C) in the offline tool's hsn layout, net of credit notes.
func (s *ReportService) HSNSummary(ctx context.Context, r DateRange) ([]byte, error) {
	sums, keys, sample, err := s.netLines(ctx, r, func(l repository.GSTLine) string {
		return fmt.Sprintf("%s|%05d", l.HSN, l.RateBps)
	})
	if err != nil {
		return nil, err
	}
	rows := [][]string{{"HSN", "Description", "UQC", "Total Quantity", "Total Value", "Rate", "Taxable Value",
		"Integrated Tax Amount", "Central Tax Amount", "State/UT Tax Amount", "Cess Amount"}}
	for _, k := range keys {
		g, l := sums[k], sample[k]
		rows = append(rows, []string{l.HSN, "", "PCS-PIECES", strconv.Itoa(g.qty), rupees(g.total), rate(l.RateBps),
			rupees(g.taxable), rupees(g.igst), rupees(g.cgst), rupees(g.sgst), ""})
	}
	return writeCSV(rows)
}

// gstStates names GST state codes the way the GST portal's place-of-supply list does.
var gstStates = map[string]string{
	"01": "Jammu & Kashmir", "02": "Himachal Pradesh", "03": "Punjab", "04": "Chandigarh", "05": "Uttarakhand",
	"06": "Haryana", "07": "Delhi", "08": "Rajasthan", "09": "Uttar Pradesh", "10": "Bihar", "11": "Sikkim",
	"12": "Arunachal Pradesh", "13": "Nagaland", "14": "Manipur", "15": "Mizoram", "16": "Tripura", "17": "Meghalaya",
	"18": "Assam", "19": "West Bengal", "20": "Jharkhand", "21": "Odisha", "22": "Chhattisgarh", "23": "Madhya Pradesh",
	"24": "Gujarat", "26": "Dadra & Nagar Haveli & Daman & Diu", "27": "Maharashtra", "29": "Karnataka", "30": "Goa",
	"31": "Lakshadweep", "32": "Kerala", "33": "Tamil Nadu", "34": "Puducherry", "35": "Andaman & Nicobar Islands",
	"36": "Telangana", "37": "Andhra Pradesh", "38": "Ladakh", "97": "Other Territory",
}

func placeOfSupply(code string) string {
	if name, ok := gstStates[code]; ok {
		return code + "-" + name
	}
	return code
}

// ---- audit log ----

func (s *ReportService) AuditLog(ctx context.Context, f repository.AuditFilter, page int) (*model.PaginatedResponse[model.AuditEntry], error) {
	page, f.Limit, f.Offset = paginate(page, f.Limit, 50, 200)
	rows, err := s.repos.Reports.AuditLog(ctx, f)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, f.Limit, total), nil
}

// ---- customers ----

// MaskPhone keeps the last four digits: +91XXXXXX3210.
func MaskPhone(p string) string {
	if len(p) < 7 {
		return p
	}
	return p[:3] + "XXXXXX" + p[len(p)-4:]
}

func (s *ReportService) Customers(ctx context.Context, f repository.CustomerFilter, page int) (*model.PaginatedResponse[model.CustomerRow], error) {
	page, f.Limit, f.Offset = paginate(page, f.Limit, 50, 200)
	rows, err := s.repos.Reports.Customers(ctx, f)
	if err != nil {
		return nil, err
	}
	total := 0
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return pageOf(rows, page, f.Limit, total), nil
}

func (s *ReportService) Customer(ctx context.Context, id uuid.UUID) (*model.CustomerDetail, error) {
	c, err := s.repos.Reports.Customer(ctx, id)
	if err != nil {
		return nil, notFound(err, "Customer")
	}
	if c.Addresses, err = s.repos.Addresses.List(ctx, id); err != nil {
		return nil, err
	}
	c.RecentOrders, err = s.repos.Reports.CustomerOrders(ctx, id, 20)
	return c, err
}

// UpdateCustomer blocks or unblocks a customer and/or sets staff notes. Blocking also signs them
// out everywhere: a blocked customer can't log in or order.
func (s *ReportService) UpdateCustomer(ctx context.Context, id uuid.UUID, blocked *bool, notes *string) (*model.CustomerDetail, error) {
	if blocked == nil && notes == nil {
		return nil, errs.BadRequest("NOTHING_TO_CHANGE", "Send isBlocked, staffNotes or both")
	}
	if err := s.repos.Reports.UpdateCustomer(ctx, id, blocked, notes); err != nil {
		return nil, notFound(err, "Customer")
	}
	if blocked != nil && *blocked {
		if err := s.repos.Sessions.RevokeAllForUser(ctx, id); err != nil {
			return nil, err
		}
	}
	return s.Customer(ctx, id)
}
