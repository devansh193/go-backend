package service

import (
	"context"
	"time"

	"github.com/google/uuid"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// The E-Commerce Rules give a month to resolve a complaint; staff see it as overdue a few days early.
const grievanceOverdueDays = 25

type GrievanceService struct {
	server  *server.Server
	repos   *repository.Repositories
	notices *NoticeService
}

func withDue(g *model.Grievance) *model.Grievance {
	g.DueAt = g.CreatedAt.AddDate(0, 1, 0)
	g.Overdue = g.Status != model.GrievanceResolved && time.Since(g.CreatedAt) > grievanceOverdueDays*24*time.Hour
	return g
}

// Create files a complaint and acknowledges it to the customer by SMS and email straight away.
func (s *GrievanceService) Create(ctx context.Context, in *model.Grievance) (*model.GrievanceStatus, error) {
	g, err := s.repos.Grievances.Insert(ctx, in)
	if err != nil {
		return nil, err
	}
	withDue(g)
	s.notify(ctx, g, "received", "We've received your complaint "+g.Number+
		". Our grievance officer will look into it and reply by "+g.DueAt.In(ist).Format("2 January 2006")+".")
	return status(g), nil
}

func status(g *model.Grievance) *model.GrievanceStatus {
	return &model.GrievanceStatus{Number: g.Number, Status: g.Status, Resolution: g.Resolution,
		CreatedAt: g.CreatedAt, DueAt: g.DueAt, ResolvedAt: g.ResolvedAt}
}

// Track shows a complaint's progress to whoever has its number and the phone it was filed with.
func (s *GrievanceService) Track(ctx context.Context, number, phone string) (*model.GrievanceStatus, error) {
	g, err := s.repos.Grievances.ByNumber(ctx, number, phone)
	if err != nil {
		return nil, notFound(err, "Complaint")
	}
	return status(withDue(g)), nil
}

func (s *GrievanceService) AdminList(ctx context.Context, f repository.GrievanceFilter, overdue bool, page int) (*model.PaginatedResponse[model.Grievance], error) {
	if overdue {
		f.OverdueDays = grievanceOverdueDays
	}
	page, f.Limit, f.Offset = paginate(page, f.Limit, 50, 200)
	rows, err := s.repos.Grievances.List(ctx, f)
	if err != nil {
		return nil, err
	}
	total := 0
	for i := range rows {
		withDue(&rows[i])
		total = rows[i].Total
	}
	return pageOf(rows, page, f.Limit, total), nil
}

func (s *GrievanceService) AdminGet(ctx context.Context, id uuid.UUID) (*model.Grievance, error) {
	g, err := s.repos.Grievances.Get(ctx, id)
	if err != nil {
		return nil, notFound(err, "Complaint")
	}
	return withDue(g), nil
}

// Update moves a complaint and records the resolution; resolving it sends the resolution to the
// customer.
func (s *GrievanceService) Update(ctx context.Context, id uuid.UUID, st, resolution, notes *string) (*model.Grievance, error) {
	before, err := s.AdminGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if st != nil && *st == model.GrievanceResolved && blank(resolution) && blank(before.Resolution) {
		return nil, errs.BadRequest("RESOLUTION_REQUIRED", "Write the resolution the customer will receive")
	}
	g, err := s.repos.Grievances.Update(ctx, id, st, resolution, notes)
	if err != nil {
		return nil, notFound(err, "Complaint")
	}
	withDue(g)
	if g.Status == model.GrievanceResolved && before.Status != model.GrievanceResolved {
		s.notify(ctx, g, "resolved", "Your complaint "+g.Number+" is resolved. "+*g.Resolution)
	}
	return g, nil
}

func (s *GrievanceService) notify(ctx context.Context, g *model.Grievance, st, body string) {
	s.notices.Send(ctx, Message{Kind: "grievance", Phone: g.Phone, Email: g.Email, Name: &g.Name,
		SMSTemplate: s.server.Config.SMS.GrievanceTemplateID,
		SMSVars:     map[string]string{"ticket": g.Number, "status": st},
		Subject:     "Your Reet complaint " + g.Number + " is " + st, Body: body,
		Footer: "Keep this number to follow your complaint: " + g.Number})
}
